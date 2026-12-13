package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/mail"
	"strings"
	"time"
)

const (
	pbkdf2Iterations     = 210000
	sessionTTL           = 30 * 24 * time.Hour
	sessionMaxLifetime   = 90 * 24 * time.Hour
	emailCodeMaxAttempts = 5

	// DummyPasswordHash matches the real PBKDF2 cost so unknown usernames take
	// the same verification time as existing accounts.
	DummyPasswordHash = "pbkdf2_sha256$210000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

// pbkdf2Sem bounds concurrent PBKDF2 verifications to prevent CPU starvation DoS.
var pbkdf2Sem = make(chan struct{}, 8)

type UserAccount struct {
	ID             int64  `json:"id"`
	Username       string `json:"username"`
	DisplayName    string `json:"display_name"`
	Email          string `json:"email"`
	EmailVerified  bool   `json:"email_verified"`
	PasswordHash   string `json:"-"`
	EncSalt        string `json:"-"`
	PreferencesEnc string `json:"-"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

type UserSession struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Username   string `json:"username"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
	ExpiresAt  int64  `json:"expires_at"`
	LastUsedAt int64  `json:"last_used_at"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) migrateAuth() error {
	const authSchema = `
CREATE TABLE IF NOT EXISTS users (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    username        TEXT NOT NULL UNIQUE,
    display_name    TEXT NOT NULL DEFAULT '',
    password_hash   TEXT NOT NULL,
    enc_salt        TEXT NOT NULL,
    preferences_enc TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS user_sessions (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL UNIQUE,
    device_name  TEXT NOT NULL DEFAULT '',
    platform     TEXT NOT NULL DEFAULT '',
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON user_sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_exp ON user_sessions(expires_at);

CREATE TABLE IF NOT EXISTS email_verification_codes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email      TEXT NOT NULL,
    purpose    TEXT NOT NULL,
    code_hash  TEXT NOT NULL,
    attempts   INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_email_codes_lookup ON email_verification_codes(user_id, purpose, created_at);
`
	if _, err := s.writeDB.Exec(authSchema); err != nil {
		return err
	}
	if err := s.ensureColumn("users", "email", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("users", "email_verified", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err := s.writeDB.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_unique ON users(email) WHERE email != ''`)
	return err
}

func (s *Store) ensureColumn(table, column, definition string) error {
	rows, err := s.writeDB.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	exists := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && strings.EqualFold(name, column) {
			exists = true
		}
	}
	_ = rows.Close()
	if exists {
		return nil
	}
	_, err = s.writeDB.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, definition))
	return err
}

// NormalizeEmail validates and lowercases an email address.
func NormalizeEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("请输入邮箱地址")
	}
	if len(trimmed) > 120 || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("邮箱格式不正确")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || !strings.EqualFold(addr.Address, trimmed) {
		return "", fmt.Errorf("邮箱格式不正确")
	}
	local, domain, ok := strings.Cut(strings.ToLower(addr.Address), "@")
	if !ok || local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", fmt.Errorf("邮箱格式不正确")
	}
	return local + "@" + domain, nil
}

// MaskEmail obscures the middle of the local part for safe UI hints.
func MaskEmail(email string) string {
	local, domain, ok := strings.Cut(strings.TrimSpace(email), "@")
	if !ok || local == "" || domain == "" {
		return ""
	}
	runes := []rune(local)
	switch {
	case len(runes) <= 1:
		return "*@" + domain
	case len(runes) == 2:
		return string(runes[0]) + "*@" + domain
	default:
		return string(runes[:2]) + "***@" + domain
	}
}

// HashPassword hashes a plaintext password with PBKDF2-HMAC-SHA256 (210,000 iterations + 16-byte random salt).
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

// VerifyPassword performs a constant-time PBKDF2-HMAC-SHA256 verification under the concurrency cap.
func VerifyPassword(password, encoded string) bool {
	pbkdf2Sem <- struct{}{}
	defer func() { <-pbkdf2Sem }()
	return verifyPasswordRaw(password, encoded)
}

// VerifyPasswordContext performs bounded PBKDF2 verification while respecting request cancellation.
func VerifyPasswordContext(ctx context.Context, password, encoded string) bool {
	select {
	case pbkdf2Sem <- struct{}{}:
		defer func() { <-pbkdf2Sem }()
	case <-ctx.Done():
		return false
	}
	return verifyPasswordRaw(password, encoded)
}

func verifyPasswordRaw(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	var iters int
	if _, err := fmt.Sscanf(parts[1], "%d", &iters); err != nil || iters < 10000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	actual, err := pbkdf2.Key(sha256.New, password, salt, iters, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// EncryptUserPrefs encrypts a JSON preferences string using AES-256-GCM with an HKDF-derived per-user key.
func EncryptUserPrefs(masterSecret, userSaltB64, plaintextJSON string) (string, error) {
	if strings.TrimSpace(plaintextJSON) == "" {
		return "", nil
	}
	key, err := deriveUserAESKey(masterSecret, userSaltB64)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, nonce, []byte(plaintextJSON), []byte("informationHub-prefs-v1"))
	return "v1:" + base64.RawStdEncoding.EncodeToString(nonce) + ":" + base64.RawStdEncoding.EncodeToString(ciphertext), nil
}

// DecryptUserPrefs decrypts an AES-256-GCM preferences blob back into JSON.
func DecryptUserPrefs(masterSecret, userSaltB64, encoded string) (string, error) {
	if strings.TrimSpace(encoded) == "" {
		return "{}", nil
	}
	parts := strings.Split(encoded, ":")
	if len(parts) != 3 || parts[0] != "v1" {
		return "", fmt.Errorf("invalid encrypted prefs format")
	}
	nonce, err := base64.RawStdEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	ciphertext, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return "", err
	}
	key, err := deriveUserAESKey(masterSecret, userSaltB64)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte("informationHub-prefs-v1"))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func deriveUserAESKey(masterSecret, userSaltB64 string) ([]byte, error) {
	salt, err := base64.RawStdEncoding.DecodeString(userSaltB64)
	if err != nil || len(salt) == 0 {
		salt = []byte(userSaltB64)
	}
	return hkdf.Key(sha256.New, []byte(masterSecret), salt, "informationHub-user-prefs-v1", 32)
}

func hashSessionToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func generateRandomSaltB64(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(b), nil
}

// EnsureAuthMasterSecret returns a persistent 32-byte server encryption key (derived from configured secret or generated once).
func (s *Store) EnsureAuthMasterSecret(ctx context.Context, configured string) (string, error) {
	if strings.TrimSpace(configured) != "" {
		return strings.TrimSpace(configured), nil
	}
	saved, err := s.GetSetting(ctx, "auth_master_secret")
	if err != nil {
		return "", err
	}
	if saved != "" {
		return saved, nil
	}
	gen, err := generateRandomSaltB64(32)
	if err != nil {
		return "", err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.writeDB.ExecContext(ctx, `
		INSERT OR IGNORE INTO app_settings (key, value, updated_at)
		VALUES ('auth_master_secret', ?, ?)
	`, gen, time.Now().Unix()); err != nil {
		return "", err
	}
	var actual string
	if err := s.writeDB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = 'auth_master_secret'`).Scan(&actual); err != nil {
		return "", err
	}
	return actual, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// ErrInitialSetupComplete indicates keyless registration was attempted after an account already exists.
var ErrInitialSetupComplete = errors.New("未配置 INTEL_API_TOKEN，已有账号时禁止无密钥注册")

func (s *Store) CreateUser(ctx context.Context, username, displayName, password string) (*UserAccount, error) {
	return s.createUserWithEmail(ctx, username, displayName, "", password, false)
}

func (s *Store) CreateUserWithEmail(ctx context.Context, username, displayName, email, password string) (*UserAccount, error) {
	return s.createUserWithEmail(ctx, username, displayName, email, password, false)
}

// CreateInitialUserWithEmail atomically creates the first user only when the users table is empty.
func (s *Store) CreateInitialUserWithEmail(ctx context.Context, username, displayName, email, password string) (*UserAccount, error) {
	return s.createUserWithEmail(ctx, username, displayName, email, password, true)
}

func (s *Store) createUserWithEmail(ctx context.Context, username, displayName, email, password string, requireEmpty bool) (*UserAccount, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if len(username) < 2 || len(username) > 40 {
		return nil, fmt.Errorf("用户名长度需在 2~40 个字符之间")
	}
	if strings.Contains(username, "@") {
		return nil, fmt.Errorf("用户名不能包含 @ 符号")
	}
	normEmail := ""
	if strings.TrimSpace(email) != "" {
		var err error
		normEmail, err = NormalizeEmail(email)
		if err != nil {
			return nil, err
		}
	}
	if len(password) < 8 {
		return nil, fmt.Errorf("密码长度不能少于 8 位")
	}
	if len(password) > 128 {
		return nil, fmt.Errorf("密码长度不能超过 128 位")
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = username
	}
	pwHash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	encSalt, err := generateRandomSaltB64(16)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()

	s.writeMu.Lock()
	var res sql.Result
	if requireEmpty {
		var tx *sql.Tx
		tx, err = s.writeDB.BeginTx(ctx, nil)
		if err == nil {
			var n int
			if qerr := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); qerr != nil {
				_ = tx.Rollback()
				err = qerr
			} else if n > 0 {
				_ = tx.Rollback()
				err = ErrInitialSetupComplete
			} else {
				res, err = tx.ExecContext(ctx, `
					INSERT INTO users (username, display_name, email, email_verified, password_hash, enc_salt, preferences_enc, created_at, updated_at)
					VALUES (?, ?, ?, 0, ?, ?, '', ?, ?)
				`, username, strings.TrimSpace(displayName), normEmail, pwHash, encSalt, now, now)
				if err != nil {
					_ = tx.Rollback()
				} else {
					err = tx.Commit()
				}
			}
		}
	} else {
		res, err = s.writeDB.ExecContext(ctx, `
			INSERT INTO users (username, display_name, email, email_verified, password_hash, enc_salt, preferences_enc, created_at, updated_at)
			VALUES (?, ?, ?, 0, ?, ?, '', ?, ?)
		`, username, strings.TrimSpace(displayName), normEmail, pwHash, encSalt, now, now)
	}
	s.writeMu.Unlock()
	if err != nil {
		if errors.Is(err, ErrInitialSetupComplete) {
			return nil, err
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "unique") {
			if strings.Contains(lower, "email") {
				return nil, fmt.Errorf("该邮箱已被其他账号绑定")
			}
			return nil, fmt.Errorf("用户名已存在")
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &UserAccount{
		ID:          id,
		Username:    username,
		DisplayName: strings.TrimSpace(displayName),
		Email:       normEmail,
		EncSalt:     encSalt,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

func scanUserAccount(row *sql.Row) (*UserAccount, error) {
	var u UserAccount
	var verified int
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &verified, &u.PasswordHash, &u.EncSalt, &u.PreferencesEnc, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.EmailVerified = verified != 0
	return &u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*UserAccount, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	return scanUserAccount(s.readDB.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, email_verified, password_hash, enc_salt, preferences_enc, created_at, updated_at
		FROM users WHERE username = ?
	`, username))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*UserAccount, error) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		return nil, sql.ErrNoRows
	}
	return scanUserAccount(s.readDB.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, email_verified, password_hash, enc_salt, preferences_enc, created_at, updated_at
		FROM users WHERE email = ?
	`, norm))
}

// GetUserByLogin resolves an account by either username or bound email address.
func (s *Store) GetUserByLogin(ctx context.Context, identifier string) (*UserAccount, error) {
	trimmed := strings.TrimSpace(identifier)
	if strings.Contains(trimmed, "@") {
		return s.GetUserByEmail(ctx, trimmed)
	}
	return s.GetUserByUsername(ctx, trimmed)
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*UserAccount, error) {
	return scanUserAccount(s.readDB.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, email_verified, password_hash, enc_salt, preferences_enc, created_at, updated_at
		FROM users WHERE id = ?
	`, id))
}

func (s *Store) UpdateUserEmail(ctx context.Context, userID int64, email string, verified bool) (string, error) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		return "", err
	}
	vInt := 0
	if verified {
		vInt = 1
	}
	s.writeMu.Lock()
	_, err = s.writeDB.ExecContext(ctx, `
		UPDATE users SET email = ?, email_verified = ?, updated_at = ? WHERE id = ?
	`, norm, vInt, time.Now().Unix(), userID)
	s.writeMu.Unlock()
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return "", fmt.Errorf("该邮箱已被其他账号绑定")
		}
		return "", err
	}
	return norm, nil
}

func (s *Store) UpdateUserPreferencesEnc(ctx context.Context, userID int64, prefsEnc string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE users SET preferences_enc = ?, updated_at = ? WHERE id = ?
	`, prefsEnc, time.Now().Unix(), userID)
	return err
}

func (s *Store) UpdateUserPassword(ctx context.Context, userID int64, newPassword string) error {
	if len(newPassword) < 8 {
		return fmt.Errorf("新密码长度不能少于 8 位")
	}
	if len(newPassword) > 128 {
		return fmt.Errorf("新密码长度不能超过 128 位")
	}
	pwHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.writeDB.ExecContext(ctx, `
		UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?
	`, pwHash, time.Now().Unix(), userID)
	return err
}

// CreateSession issues a cryptographically random 256-bit bearer token and persists only its SHA-256 hash.
func (s *Store) CreateSession(ctx context.Context, userID int64, deviceName, platform string) (string, int64, error) {
	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", 0, err
	}
	rawToken := "ihs_" + base64.RawURLEncoding.EncodeToString(rawBytes)
	tokHash := hashSessionToken(rawToken)
	now := time.Now().Unix()
	exp := time.Now().Add(sessionTTL).Unix()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.writeDB.ExecContext(ctx, `DELETE FROM user_sessions WHERE expires_at < ? OR created_at < ?`, now, now-int64(sessionMaxLifetime.Seconds()))
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO user_sessions (user_id, token_hash, device_name, platform, expires_at, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, userID, tokHash, strings.TrimSpace(deviceName), strings.TrimSpace(platform), exp, now, now)
	if err != nil {
		return "", 0, err
	}
	return rawToken, exp, nil
}

// ValidateSessionToken verifies a bearer token and returns the associated user session if active.
func (s *Store) ValidateSessionToken(ctx context.Context, rawToken string) (*UserSession, error) {
	if !strings.HasPrefix(rawToken, "ihs_") {
		return nil, sql.ErrNoRows
	}
	tokHash := hashSessionToken(rawToken)
	now := time.Now().Unix()
	var sess UserSession
	err := s.readDB.QueryRowContext(ctx, `
		SELECT s.id, s.user_id, u.username, s.device_name, s.platform, s.expires_at, s.last_used_at, s.created_at
		FROM user_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?
	`, tokHash, now).Scan(&sess.ID, &sess.UserID, &sess.Username, &sess.DeviceName, &sess.Platform, &sess.ExpiresAt, &sess.LastUsedAt, &sess.CreatedAt)
	if err != nil {
		return nil, err
	}
	// Enforce absolute max lifetime (90d from creation) alongside 30d rolling expiry.
	absExp := sess.CreatedAt + int64(sessionMaxLifetime.Seconds())
	if sess.CreatedAt > 0 && now >= absExp {
		if !s.IsReadOnly() {
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			s.writeMu.Lock()
			_, _ = s.writeDB.ExecContext(rctx, `DELETE FROM user_sessions WHERE id = ?`, sess.ID)
			s.writeMu.Unlock()
			cancel()
		}
		return nil, sql.ErrNoRows
	}
	// Rolling session renewal if more than 24h since last refresh, capped at absolute lifetime.
	if !s.IsReadOnly() && now-sess.LastUsedAt > 86400 {
		newExp := time.Now().Add(sessionTTL).Unix()
		if sess.CreatedAt > 0 && newExp > absExp {
			newExp = absExp
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		s.writeMu.Lock()
		_, uerr := s.writeDB.ExecContext(rctx, `UPDATE user_sessions SET last_used_at = ?, expires_at = ? WHERE id = ?`, now, newExp, sess.ID)
		s.writeMu.Unlock()
		cancel()
		if uerr != nil {
			log.Printf("[auth] session renewal failed id=%d: %v", sess.ID, uerr)
		} else {
			sess.LastUsedAt = now
			sess.ExpiresAt = newExp
		}
	}
	return &sess, nil
}

func (s *Store) RevokeSessionToken(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `DELETE FROM user_sessions WHERE token_hash = ?`, hashSessionToken(rawToken))
	return err
}

func (s *Store) RevokeOtherSessions(ctx context.Context, userID int64, keepRawToken string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if keepRawToken != "" {
		_, err := s.writeDB.ExecContext(ctx, `DELETE FROM user_sessions WHERE user_id = ? AND token_hash != ?`, userID, hashSessionToken(keepRawToken))
		return err
	}
	_, err := s.writeDB.ExecContext(ctx, `DELETE FROM user_sessions WHERE user_id = ?`, userID)
	return err
}

// ErrAuthUnauthorized marks failed credential checks.
var ErrAuthUnauthorized = errors.New("unauthorized")

// ErrCodeCooldown indicates a verification code was sent too recently.
var ErrCodeCooldown = errors.New("verification code cooldown")

// ErrCodeInvalid indicates a missing, expired, exhausted, or mismatched verification code.
var ErrCodeInvalid = errors.New("verification code invalid")

func hashVerificationCode(secret, purpose, email, code string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("email-code-v2\x00"))
	mac.Write([]byte(purpose))
	mac.Write([]byte("\x00"))
	mac.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	mac.Write([]byte("\x00"))
	mac.Write([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

func generateSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// CreateVerificationCode generates a 6-digit single-use verification code, stores only its HMAC-SHA256 digest,
// enforces per-purpose cooldown, and invalidates previous unused codes for the same user & purpose.
func (s *Store) CreateVerificationCode(ctx context.Context, userID int64, email, purpose, hmacSecret string, ttl, cooldown time.Duration) (string, time.Duration, error) {
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		return "", 0, err
	}
	secret := strings.TrimSpace(hmacSecret)
	if secret == "" {
		secret, err = s.EnsureAuthMasterSecret(ctx, "")
		if err != nil {
			return "", 0, err
		}
	}
	now := time.Now().Unix()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if cooldown > 0 {
		var lastCreated int64
		err := s.writeDB.QueryRowContext(ctx, `
			SELECT created_at FROM email_verification_codes
			WHERE user_id = ? AND purpose = ?
			ORDER BY id DESC LIMIT 1
		`, userID, purpose).Scan(&lastCreated)
		if err == nil && lastCreated > 0 {
			elapsed := time.Duration(now-lastCreated) * time.Second
			if elapsed < cooldown {
				return "", cooldown - elapsed, ErrCodeCooldown
			}
		}
	}

	code, err := generateSixDigitCode()
	if err != nil {
		return "", 0, err
	}
	codeHash := hashVerificationCode(secret, purpose, normEmail, code)
	exp := time.Now().Add(ttl).Unix()

	_, _ = s.writeDB.ExecContext(ctx, `DELETE FROM email_verification_codes WHERE expires_at < ? OR used_at > 0`, now-86400)
	_, _ = s.writeDB.ExecContext(ctx, `
		UPDATE email_verification_codes SET used_at = ?
		WHERE user_id = ? AND purpose = ? AND used_at = 0
	`, now, userID, purpose)

	if _, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO email_verification_codes (user_id, email, purpose, code_hash, attempts, expires_at, used_at, created_at)
		VALUES (?, ?, ?, ?, 0, ?, 0, ?)
	`, userID, normEmail, purpose, codeHash, exp, now); err != nil {
		return "", 0, err
	}
	return code, 0, nil
}

// InvalidateVerificationCodes marks active codes for (userID, purpose) as used (e.g. if email send failed).
func (s *Store) InvalidateVerificationCodes(ctx context.Context, userID int64, purpose string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.writeDB.ExecContext(ctx, `
		DELETE FROM email_verification_codes
		WHERE user_id = ? AND purpose = ? AND used_at = 0
	`, userID, purpose)
}

// VerifyAndConsumeCode checks the latest unused code for (userID, purpose, email) and consumes it on match.
func (s *Store) VerifyAndConsumeCode(ctx context.Context, userID int64, email, purpose, code, hmacSecret string) error {
	normEmail, err := NormalizeEmail(email)
	if err != nil {
		return ErrCodeInvalid
	}
	cleanCode := strings.TrimSpace(code)
	if len(cleanCode) != 6 {
		return ErrCodeInvalid
	}
	secret := strings.TrimSpace(hmacSecret)
	if secret == "" {
		secret, err = s.EnsureAuthMasterSecret(ctx, "")
		if err != nil {
			return ErrCodeInvalid
		}
	}
	now := time.Now().Unix()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	var id int64
	var storedEmail, storedHash string
	var attempts int
	var expiresAt int64
	err = s.writeDB.QueryRowContext(ctx, `
		SELECT id, email, code_hash, attempts, expires_at
		FROM email_verification_codes
		WHERE user_id = ? AND purpose = ? AND used_at = 0
		ORDER BY id DESC LIMIT 1
	`, userID, purpose).Scan(&id, &storedEmail, &storedHash, &attempts, &expiresAt)
	if err != nil {
		return ErrCodeInvalid
	}
	if expiresAt <= now || attempts >= emailCodeMaxAttempts || !strings.EqualFold(storedEmail, normEmail) {
		return ErrCodeInvalid
	}

	gotHash := hashVerificationCode(secret, purpose, normEmail, cleanCode)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(storedHash)) != 1 {
		nextAttempts := attempts + 1
		if nextAttempts >= emailCodeMaxAttempts {
			_, _ = s.writeDB.ExecContext(ctx, `UPDATE email_verification_codes SET attempts = ?, used_at = ? WHERE id = ?`, nextAttempts, now, id)
		} else {
			_, _ = s.writeDB.ExecContext(ctx, `UPDATE email_verification_codes SET attempts = ? WHERE id = ?`, nextAttempts, id)
		}
		return ErrCodeInvalid
	}

	_, err = s.writeDB.ExecContext(ctx, `UPDATE email_verification_codes SET used_at = ? WHERE id = ?`, now, id)
	return err
}
