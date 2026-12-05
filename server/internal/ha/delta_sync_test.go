package ha

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func runDeltaRoundTrip(ctx context.Context, srcSnap, destDB string) (sendStats, recvStats DeltaStats, err error) {
	c2sR, c2sW := io.Pipe() // sender -> receiver
	s2cR, s2cW := io.Pipe() // receiver -> sender

	var wg sync.WaitGroup
	var sErr, rErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer c2sW.Close()
		sendStats, sErr = SendDeltaStream(ctx, srcSnap, s2cR, c2sW)
	}()
	go func() {
		defer wg.Done()
		defer s2cW.Close()
		recvStats, rErr = ReceiveDeltaStream(ctx, destDB, c2sR, s2cW)
	}()
	wg.Wait()
	if rErr != nil {
		return sendStats, recvStats, rErr
	}
	return sendStats, recvStats, sErr
}

func TestBlockDeltaSyncInitialAndIncremental(t *testing.T) {
	dir := t.TempDir()
	srcDB := filepath.Join(dir, "src.db")
	snap1 := filepath.Join(dir, "snap1.db")
	snap2 := filepath.Join(dir, "snap2.db")
	destDB := filepath.Join(dir, "standby", "intel_hub_live.db")

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(srcDB)+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, body TEXT);`); err != nil {
		t.Fatal(err)
	}
	// Seed > 512KB of data (~8+ 64KB chunks) so incremental update clearly skips unchanged blocks.
	tx, _ := db.Begin()
	stmt, _ := tx.Prepare(`INSERT INTO items(body) VALUES (?)`)
	payload := string(make([]byte, 2000))
	for i := 0; i < 400; i++ {
		if _, err := stmt.Exec(payload); err != nil {
			t.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := CreateOnlineSnapshot(ctx, srcDB, snap1); err != nil {
		t.Fatalf("CreateOnlineSnapshot 1: %v", err)
	}
	s1, r1, err := runDeltaRoundTrip(ctx, snap1, destDB)
	if err != nil {
		t.Fatalf("initial delta sync failed: %v", err)
	}
	if s1.TotalChunks < 5 || s1.ChangedChunks != s1.TotalChunks || r1.TotalBytes != s1.TotalBytes {
		t.Fatalf("expected full initial transfer, send=%+v recv=%+v", s1, r1)
	}
	if err := VerifySQLiteIntegrity(ctx, destDB); err != nil {
		t.Fatalf("dest integrity check 1: %v", err)
	}

	// Append 1 new row -> majority of 64KB chunks must remain unchanged.
	if _, err := db.Exec(`INSERT INTO items(body) VALUES ('delta-row')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	if err := CreateOnlineSnapshot(ctx, srcDB, snap2); err != nil {
		t.Fatalf("CreateOnlineSnapshot 2: %v", err)
	}
	s2, _, err := runDeltaRoundTrip(ctx, snap2, destDB)
	if err != nil {
		t.Fatalf("incremental delta sync failed: %v", err)
	}
	if s2.ChangedChunks >= s2.TotalChunks {
		t.Fatalf("expected incremental delta transfer (< %d chunks), got %d", s2.TotalChunks, s2.ChangedChunks)
	}

	outDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(destDB)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer outDB.Close()
	var cnt int
	if err := outDB.QueryRow(`SELECT COUNT(*) FROM items WHERE body='delta-row'`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("expected delta-row in destDB, cnt=%d err=%v", cnt, err)
	}
}

func TestBlockDeltaRejectsCorruptBaseAndPreservesPrevious(t *testing.T) {
	dir := t.TempDir()
	destDB := filepath.Join(dir, "live.db")
	origDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(destDB))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := origDB.Exec(`CREATE TABLE keep (id INTEGER PRIMARY KEY); INSERT INTO keep VALUES (99);`); err != nil {
		t.Fatal(err)
	}
	_ = origDB.Close()

	origBytes, _ := os.ReadFile(destDB)

	// Pass an invalid SQLite snapshot file -> ReceiveDeltaStream must abort without clobbering destDB.
	badSnap := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(badSnap, []byte("not-a-valid-sqlite-database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runDeltaRoundTrip(context.Background(), badSnap, destDB); err == nil {
		t.Fatalf("expected error on invalid sqlite snapshot")
	}

	afterBytes, _ := os.ReadFile(destDB)
	if string(afterBytes) != string(origBytes) {
		t.Fatalf("existing destDB was modified on failed delta restore")
	}
}

func TestRestorerWithoutLitestreamDirUsesSnapshotDirectly(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	_ = os.MkdirAll(backupDir, 0o755)
	snap := filepath.Join(backupDir, "intel_hub_live.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(snap))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE ok_tbl (id INTEGER PRIMARY KEY);`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	target := filepath.Join(dir, "standby.db")
	res, err := NewLitestreamRestorer("", "", target, backupDir).RestoreStandbyDB(context.Background())
	if err != nil || res.Source != snap {
		t.Fatalf("expected direct snapshot restore from %q, got res=%+v err=%v", snap, res, err)
	}
	if err := VerifySQLiteIntegrity(context.Background(), target); err != nil {
		t.Fatalf("target integrity check failed: %v", err)
	}
}
