package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPasswordAndEncryptedPrefsAndSessions(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	// 1. User creation + PBKDF2 password verification
	u, err := st.CreateUser(ctx, "Alice", "Alice Chen", "Str0ngPass!2026")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	loaded, err := st.GetUserByUsername(ctx, "alice")
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if !VerifyPassword("Str0ngPass!2026", loaded.PasswordHash) {
		t.Fatalf("expected valid password to verify")
	}
	if VerifyPassword("WrongPassword!", loaded.PasswordHash) {
		t.Fatalf("expected invalid password to fail")
	}

	// 2. AES-256-GCM encrypted user preferences bound to account
	master, err := st.EnsureAuthMasterSecret(ctx, "test-master-secret-key")
	if err != nil {
		t.Fatalf("master secret: %v", err)
	}
	origJSON := `{"theme_mode":"dark","min_push_score":8,"high_fps_motion":true,"quiet_hours_range":"00:30-07:30"}`
	enc, err := EncryptUserPrefs(master, loaded.EncSalt, origJSON)
	if err != nil {
		t.Fatalf("encrypt prefs: %v", err)
	}
	if enc == origJSON || len(enc) < 20 {
		t.Fatalf("expected encrypted ciphertext, got %q", enc)
	}
	if err := st.UpdateUserPreferencesEnc(ctx, u.ID, enc); err != nil {
		t.Fatalf("save encrypted prefs: %v", err)
	}
	reloaded, _ := st.GetUserByID(ctx, u.ID)
	dec, err := DecryptUserPrefs(master, reloaded.EncSalt, reloaded.PreferencesEnc)
	if err != nil || dec != origJSON {
		t.Fatalf("decrypt mismatch: got %q err=%v", dec, err)
	}

	// 3. Session creation, validation, and revocation
	tok, _, err := st.CreateSession(ctx, u.ID, "Windows 11", "windows")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess, err := st.ValidateSessionToken(ctx, tok)
	if err != nil || sess.Username != "alice" {
		t.Fatalf("validate session failed: %v", err)
	}
	if err := st.RevokeSessionToken(ctx, tok); err != nil {
		t.Fatalf("revoke session: %v", err)
	}
	if _, err := st.ValidateSessionToken(ctx, tok); err == nil {
		t.Fatalf("expected revoked token to fail validation")
	}
}

func TestSessionRollingRenewalSyncAndReadOnlySafe(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "auth_renewal.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	ctx := context.Background()
	u, err := st.CreateUser(ctx, "bob", "Bob", "Str0ngPass!2026")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tok, _, err := st.CreateSession(ctx, u.ID, "Desktop", "windows")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Age last_used_at beyond 24h so ValidateSessionToken triggers rolling renewal.
	staleTS := time.Now().Unix() - 90000
	if _, err := st.writeDB.ExecContext(ctx, `UPDATE user_sessions SET last_used_at = ?, expires_at = ? WHERE user_id = ?`, staleTS, staleTS+100000, u.ID); err != nil {
		t.Fatalf("backdate session: %v", err)
	}

	sess, err := st.ValidateSessionToken(ctx, tok)
	if err != nil {
		t.Fatalf("validate stale session: %v", err)
	}
	if sess.LastUsedAt <= staleTS {
		t.Fatalf("expected synchronous rolling renewal to update LastUsedAt, got %d <= %d", sess.LastUsedAt, staleTS)
	}

	// Confirm the DB row was persisted before ValidateSessionToken returned.
	var persistedLastUsed int64
	if err := st.readDB.QueryRowContext(ctx, `SELECT last_used_at FROM user_sessions WHERE id = ?`, sess.ID).Scan(&persistedLastUsed); err != nil {
		t.Fatalf("query renewed session: %v", err)
	}
	if persistedLastUsed <= staleTS {
		t.Fatalf("expected persisted last_used_at > %d, got %d", staleTS, persistedLastUsed)
	}

	// Backdate again and test OpenReadOnly does not panic when renewal threshold is crossed.
	if _, err := st.writeDB.ExecContext(ctx, `UPDATE user_sessions SET last_used_at = ? WHERE id = ?`, staleTS, sess.ID); err != nil {
		t.Fatalf("backdate session again: %v", err)
	}
	_ = st.Close()

	ro, err := OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open read-only store: %v", err)
	}
	defer ro.Close()
	if _, err := ro.ValidateSessionToken(ctx, tok); err != nil {
		t.Fatalf("read-only session validation failed: %v", err)
	}
}
