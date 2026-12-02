package ha

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// LitestreamRestorer restores a verified SQLite database from Litestream replica or backup snapshots.
type LitestreamRestorer struct {
	LitestreamBin string
	ReplicaDir    string
	TargetDB      string
	BackupDir     string
}

// NewLitestreamRestorer constructs a DBRestorer with Litestream primary recovery and snapshot fallback.
func NewLitestreamRestorer(bin, replicaDir, targetDB, backupDir string) *LitestreamRestorer {
	if strings.TrimSpace(bin) == "" {
		bin = "litestream"
	}
	return &LitestreamRestorer{
		LitestreamBin: bin,
		ReplicaDir:    strings.TrimSpace(replicaDir),
		TargetDB:      strings.TrimSpace(targetDB),
		BackupDir:     strings.TrimSpace(backupDir),
	}
}

// RestoreStandbyDB restores into a staging file, verifies integrity, and swaps cleanly into TargetDB.
func (r *LitestreamRestorer) RestoreStandbyDB(ctx context.Context) (RestoreResult, error) {
	if r.TargetDB == "" {
		return RestoreResult{}, fmt.Errorf("standby target db path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(r.TargetDB), 0o755); err != nil {
		return RestoreResult{}, fmt.Errorf("create db parent dir: %w", err)
	}

	var errs []string
	if r.ReplicaDir != "" {
		res, err := r.restoreFromLitestream(ctx)
		if err == nil {
			return res, nil
		}
		errs = append(errs, "litestream: "+err.Error())
	} else {
		errs = append(errs, "litestream: replica dir not configured")
	}

	if r.BackupDir != "" {
		res, err := r.restoreFromNewestBackup(ctx)
		if err == nil {
			return res, nil
		}
		errs = append(errs, "backup: "+err.Error())
	} else {
		errs = append(errs, "backup: standby_backup_dir not configured")
	}

	return RestoreResult{}, fmt.Errorf("all restore sources failed (%s)", strings.Join(errs, "; "))
}

func (r *LitestreamRestorer) restoreFromLitestream(ctx context.Context) (RestoreResult, error) {
	staging := fmt.Sprintf("%s.restoring.%d", r.TargetDB, time.Now().UnixNano())
	defer os.Remove(staging)

	replicaURL := r.ReplicaDir
	if !strings.Contains(replicaURL, "://") {
		abs, err := filepath.Abs(replicaURL)
		if err != nil {
			return RestoreResult{}, err
		}
		replicaURL = "file://" + filepath.ToSlash(abs)
	}

	cmd := exec.CommandContext(ctx, r.LitestreamBin, "restore", "-if-replica-exists", "-o", staging, replicaURL)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return RestoreResult{}, fmt.Errorf("exec restore: %w (%s)", err, strings.TrimSpace(out.String()))
	}
	if _, err := os.Stat(staging); err != nil {
		return RestoreResult{}, fmt.Errorf("replica produced no output file (%s)", strings.TrimSpace(out.String()))
	}
	if err := VerifySQLiteIntegrity(ctx, staging); err != nil {
		return RestoreResult{}, fmt.Errorf("integrity check failed: %w", err)
	}
	if err := swapSQLiteFile(staging, r.TargetDB); err != nil {
		return RestoreResult{}, err
	}
	return RestoreResult{TargetDB: r.TargetDB, Source: "litestream"}, nil
}

func (r *LitestreamRestorer) restoreFromNewestBackup(ctx context.Context) (RestoreResult, error) {
	entries, err := os.ReadDir(r.BackupDir)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("read backup dir %s: %w", r.BackupDir, err)
	}
	type candidate struct {
		path  string
		mtime time.Time
	}
	var cands []candidate
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".db") && !strings.HasSuffix(lower, ".sqlite") {
			continue
		}
		info, err := ent.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		cands = append(cands, candidate{
			path:  filepath.Join(r.BackupDir, name),
			mtime: info.ModTime(),
		})
	}
	if len(cands) == 0 {
		return RestoreResult{}, fmt.Errorf("no snapshot files found in %s", r.BackupDir)
	}
	sort.Slice(cands, func(i, j int) bool {
		return cands[i].mtime.After(cands[j].mtime)
	})

	for _, c := range cands {
		staging := fmt.Sprintf("%s.restoring.%d", r.TargetDB, time.Now().UnixNano())
		if err := copyFile(c.path, staging); err != nil {
			_ = os.Remove(staging)
			continue
		}
		if err := VerifySQLiteIntegrity(ctx, staging); err != nil {
			_ = os.Remove(staging)
			continue
		}
		if err := swapSQLiteFile(staging, r.TargetDB); err != nil {
			_ = os.Remove(staging)
			return RestoreResult{}, err
		}
		return RestoreResult{TargetDB: r.TargetDB, Source: c.path}, nil
	}
	return RestoreResult{}, fmt.Errorf("no valid snapshot passed integrity check in %s", r.BackupDir)
}

// VerifySQLiteIntegrity opens dbPath read-only and verifies non-empty schema plus PRAGMA quick_check.
func VerifySQLiteIntegrity(ctx context.Context, dbPath string) error {
	info, err := os.Stat(dbPath)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("sqlite file is empty")
	}
	dsn := "file:" + filepath.ToSlash(dbPath) + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	var tableCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table'`).Scan(&tableCount); err != nil {
		return fmt.Errorf("query sqlite_master: %w", err)
	}
	if tableCount == 0 {
		return fmt.Errorf("sqlite database contains zero tables")
	}

	var status string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&status); err != nil {
		return fmt.Errorf("pragma quick_check: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(status), "ok") {
		return fmt.Errorf("quick_check returned %q", status)
	}
	return nil
}

// CheckpointSnapshot produces an atomic standalone snapshot via VACUUM INTO for safe failback transfer.
func CheckpointSnapshot(ctx context.Context, srcDB, dstSnapshot string) error {
	_ = os.Remove(dstSnapshot)
	if err := os.MkdirAll(filepath.Dir(dstSnapshot), 0o755); err != nil {
		return err
	}
	dsn := "file:" + filepath.ToSlash(srcDB) + "?_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	quoted := "'" + strings.ReplaceAll(filepath.ToSlash(dstSnapshot), "'", "''") + "'"
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+quoted); err != nil {
		return fmt.Errorf("vacuum into snapshot: %w", err)
	}
	return VerifySQLiteIntegrity(ctx, dstSnapshot)
}

func swapSQLiteFile(staging, target string) error {
	// Remove stale WAL/SHM files before swapping so SQLite never replays old WAL frames over a restored image.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(target + suffix); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale %s%s: %w", target, suffix, err)
		}
	}
	if _, err := os.Stat(target); err == nil {
		prev := target + ".pre_ha"
		_ = os.Remove(prev)
		if err := os.Rename(target, prev); err != nil {
			return fmt.Errorf("backup previous target: %w", err)
		}
	}
	if err := os.Rename(staging, target); err != nil {
		return fmt.Errorf("swap staging into %s: %w", target, err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}
