package ha

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"intel-hub/internal/config"
)

// DeltaChunkSize defines the fixed 64KB rolling block size used for SQLite page-aligned delta sync.
const DeltaChunkSize = 64 * 1024

// DeltaStats summarizes byte and chunk savings for an incremental snapshot transfer.
type DeltaStats struct {
	TotalBytes    int64 `json:"total_bytes"`
	TotalChunks   int   `json:"total_chunks"`
	ChangedChunks int   `json:"changed_chunks"`
	TransferBytes int64 `json:"transfer_bytes"`
	ElapsedMS     int64 `json:"elapsed_ms"`
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// CreateOnlineSnapshot produces a consistent standalone copy of srcDB while writers remain active.
// Uses sqlite3 `.backup` first to keep SQLite B-tree page offsets aligned for ~95%+ delta reuse.
func CreateOnlineSnapshot(ctx context.Context, srcDB, dstSnapshot string) error {
	_ = os.Remove(dstSnapshot)
	if err := os.MkdirAll(filepath.Dir(dstSnapshot), 0o755); err != nil {
		return err
	}
	if _, err := exec.LookPath("sqlite3"); err == nil {
		quoted := "'" + strings.ReplaceAll(dstSnapshot, "'", "''") + "'"
		cmd := exec.CommandContext(ctx, "sqlite3", srcDB, ".timeout 5000", ".backup "+quoted)
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Run(); err == nil {
			if verifyErr := VerifySQLiteIntegrity(ctx, dstSnapshot); verifyErr == nil {
				return nil
			}
			_ = os.Remove(dstSnapshot)
		}
	}
	return CheckpointSnapshot(ctx, srcDB, dstSnapshot)
}

// ReceiveDeltaStream sends existing 64KB chunk SHA-256 digests, reconstructs the new snapshot into a staging
// file, verifies exact byte length, full SHA-256, and SQLite PRAGMA quick_check before atomic swap.
func ReceiveDeltaStream(ctx context.Context, destPath string, in io.Reader, out io.Writer) (DeltaStats, error) {
	started := time.Now()
	if strings.TrimSpace(destPath) == "" {
		return DeltaStats{}, fmt.Errorf("destination db path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return DeltaStats{}, err
	}

	var oldFile *os.File
	var oldChunkCount uint64
	if f, err := os.Open(destPath); err == nil {
		oldFile = f
		defer oldFile.Close()
		if info, statErr := f.Stat(); statErr == nil && info.Size() > 0 {
			oldChunkCount = uint64((info.Size() + DeltaChunkSize - 1) / DeltaChunkSize)
		}
	}

	bw := bufio.NewWriterSize(out, 32*1024)
	if err := binary.Write(bw, binary.LittleEndian, oldChunkCount); err != nil {
		return DeltaStats{}, fmt.Errorf("write chunk count: %w", err)
	}
	if oldFile != nil && oldChunkCount > 0 {
		buf := make([]byte, DeltaChunkSize)
		for idx := uint64(0); idx < oldChunkCount; idx++ {
			n, err := io.ReadFull(oldFile, buf)
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return DeltaStats{}, fmt.Errorf("read existing chunk %d: %w", idx, err)
			}
			if n == 0 {
				var zero [32]byte
				if _, wErr := bw.Write(zero[:]); wErr != nil {
					return DeltaStats{}, wErr
				}
				continue
			}
			sum := sha256.Sum256(buf[:n])
			if _, wErr := bw.Write(sum[:]); wErr != nil {
				return DeltaStats{}, fmt.Errorf("write chunk digest %d: %w", idx, wErr)
			}
		}
	}
	if err := bw.Flush(); err != nil {
		return DeltaStats{}, fmt.Errorf("flush chunk digests: %w", err)
	}

	gz, err := gzip.NewReader(in)
	if err != nil {
		return DeltaStats{}, fmt.Errorf("open delta gzip stream: %w", err)
	}
	defer gz.Close()

	var totalSize uint64
	if err := binary.Read(gz, binary.LittleEndian, &totalSize); err != nil {
		return DeltaStats{}, fmt.Errorf("read total size: %w", err)
	}
	var expectedFull [32]byte
	if _, err := io.ReadFull(gz, expectedFull[:]); err != nil {
		return DeltaStats{}, fmt.Errorf("read full digest: %w", err)
	}
	var changedCount uint32
	if err := binary.Read(gz, binary.LittleEndian, &changedCount); err != nil {
		return DeltaStats{}, fmt.Errorf("read changed count: %w", err)
	}

	totalChunks := int((totalSize + DeltaChunkSize - 1) / DeltaChunkSize)
	changed := make(map[uint32][]byte, changedCount)
	for i := uint32(0); i < changedCount; i++ {
		var idx, length uint32
		if err := binary.Read(gz, binary.LittleEndian, &idx); err != nil {
			return DeltaStats{}, fmt.Errorf("read changed chunk idx: %w", err)
		}
		if err := binary.Read(gz, binary.LittleEndian, &length); err != nil {
			return DeltaStats{}, fmt.Errorf("read changed chunk len: %w", err)
		}
		if length > DeltaChunkSize {
			return DeltaStats{}, fmt.Errorf("invalid chunk %d length %d", idx, length)
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(gz, data); err != nil {
			return DeltaStats{}, fmt.Errorf("read changed chunk %d payload: %w", idx, err)
		}
		changed[idx] = data
	}

	staging := fmt.Sprintf("%s.incoming.%d", destPath, time.Now().UnixNano())
	defer func() {
		_ = os.Remove(staging)
		_ = os.Remove(staging + "-wal")
		_ = os.Remove(staging + "-shm")
	}()
	stFile, err := os.OpenFile(staging, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return DeltaStats{}, fmt.Errorf("create staging db: %w", err)
	}

	fullHasher := sha256.New()
	var written uint64
	copyBuf := make([]byte, DeltaChunkSize)

	for idx := 0; idx < totalChunks; idx++ {
		var chunk []byte
		if data, ok := changed[uint32(idx)]; ok {
			chunk = data
		} else {
			if oldFile == nil {
				_ = stFile.Close()
				return DeltaStats{}, fmt.Errorf("missing existing base chunk %d", idx)
			}
			want := DeltaChunkSize
			rem := totalSize - written
			if rem < uint64(want) {
				want = int(rem)
			}
			n, rErr := oldFile.ReadAt(copyBuf[:want], int64(idx)*DeltaChunkSize)
			if rErr != nil && rErr != io.EOF {
				_ = stFile.Close()
				return DeltaStats{}, fmt.Errorf("read base chunk %d: %w", idx, rErr)
			}
			if n != want {
				_ = stFile.Close()
				return DeltaStats{}, fmt.Errorf("short base chunk %d: got %d want %d", idx, n, want)
			}
			chunk = copyBuf[:n]
		}
		if _, wErr := stFile.Write(chunk); wErr != nil {
			_ = stFile.Close()
			return DeltaStats{}, fmt.Errorf("write staging chunk %d: %w", idx, wErr)
		}
		_, _ = fullHasher.Write(chunk)
		written += uint64(len(chunk))
	}

	syncErr := stFile.Sync()
	closeErr := stFile.Close()
	if syncErr != nil {
		return DeltaStats{}, syncErr
	}
	if closeErr != nil {
		return DeltaStats{}, closeErr
	}
	if written != totalSize {
		return DeltaStats{}, fmt.Errorf("reconstructed size mismatch: got %d want %d", written, totalSize)
	}
	if !bytes.Equal(fullHasher.Sum(nil), expectedFull[:]) {
		return DeltaStats{}, fmt.Errorf("reconstructed full sha256 mismatch")
	}
	if oldFile != nil {
		_ = oldFile.Close()
	}

	if err := VerifySQLiteIntegrity(ctx, staging); err != nil {
		return DeltaStats{}, fmt.Errorf("staging integrity check failed: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(destPath + suffix)
	}
	if err := os.Rename(staging, destPath); err != nil {
		return DeltaStats{}, fmt.Errorf("atomic rename into %s: %w", destPath, err)
	}

	return DeltaStats{
		TotalBytes:    int64(totalSize),
		TotalChunks:   totalChunks,
		ChangedChunks: int(changedCount),
		ElapsedMS:     time.Since(started).Milliseconds(),
	}, nil
}

// SendDeltaStream reads receiver chunk SHA-256 digests and emits a gzipped stream containing only changed 64KB blocks.
func SendDeltaStream(ctx context.Context, snapshotPath string, in io.Reader, out io.Writer) (DeltaStats, error) {
	started := time.Now()
	var oldChunkCount uint64
	if err := binary.Read(in, binary.LittleEndian, &oldChunkCount); err != nil {
		return DeltaStats{}, fmt.Errorf("read receiver chunk count: %w", err)
	}
	if oldChunkCount > 1<<20 {
		return DeltaStats{}, fmt.Errorf("unreasonable receiver chunk count %d", oldChunkCount)
	}

	oldHashes := make([][32]byte, oldChunkCount)
	for i := uint64(0); i < oldChunkCount; i++ {
		if _, err := io.ReadFull(in, oldHashes[i][:]); err != nil {
			return DeltaStats{}, fmt.Errorf("read receiver hash %d: %w", i, err)
		}
	}

	f, err := os.Open(snapshotPath)
	if err != nil {
		return DeltaStats{}, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return DeltaStats{}, err
	}
	totalSize := uint64(info.Size())

	type deltaBlock struct {
		idx  uint32
		data []byte
	}
	var changed []deltaBlock
	fullHasher := sha256.New()
	buf := make([]byte, DeltaChunkSize)
	totalChunks := 0

	for idx := uint32(0); ; idx++ {
		if ctx.Err() != nil {
			return DeltaStats{}, ctx.Err()
		}
		n, rErr := io.ReadFull(f, buf)
		if rErr == io.EOF {
			break
		}
		if rErr != nil && rErr != io.ErrUnexpectedEOF {
			return DeltaStats{}, rErr
		}
		totalChunks++
		chunk := buf[:n]
		_, _ = fullHasher.Write(chunk)

		sum := sha256.Sum256(chunk)
		if uint64(idx) >= oldChunkCount || !bytes.Equal(oldHashes[idx][:], sum[:]) {
			cp := make([]byte, n)
			copy(cp, chunk)
			changed = append(changed, deltaBlock{idx: idx, data: cp})
		}
		if rErr == io.ErrUnexpectedEOF {
			break
		}
	}

	var fullSum [32]byte
	copy(fullSum[:], fullHasher.Sum(nil))

	cw := &countingWriter{w: out}
	gz, err := gzip.NewWriterLevel(cw, gzip.BestSpeed)
	if err != nil {
		return DeltaStats{}, err
	}
	if err := binary.Write(gz, binary.LittleEndian, totalSize); err != nil {
		return DeltaStats{}, err
	}
	if _, err := gz.Write(fullSum[:]); err != nil {
		return DeltaStats{}, err
	}
	if err := binary.Write(gz, binary.LittleEndian, uint32(len(changed))); err != nil {
		return DeltaStats{}, err
	}
	for _, b := range changed {
		if err := binary.Write(gz, binary.LittleEndian, b.idx); err != nil {
			return DeltaStats{}, err
		}
		if err := binary.Write(gz, binary.LittleEndian, uint32(len(b.data))); err != nil {
			return DeltaStats{}, err
		}
		if _, err := gz.Write(b.data); err != nil {
			return DeltaStats{}, err
		}
	}
	if err := gz.Close(); err != nil {
		return DeltaStats{}, err
	}

	return DeltaStats{
		TotalBytes:    int64(totalSize),
		TotalChunks:   totalChunks,
		ChangedChunks: len(changed),
		TransferBytes: cw.n,
		ElapsedMS:     time.Since(started).Milliseconds(),
	}, nil
}

// SyncSnapshotOverSSH takes an online SQLite snapshot and pushes only changed 64KB blocks over SSH to standby.
func SyncSnapshotOverSSH(ctx context.Context, cfg config.HAConfig, srcDB string) (DeltaStats, error) {
	host := strings.TrimSpace(cfg.SyncRemoteHost)
	if host == "" {
		return DeltaStats{}, fmt.Errorf("ha.sync_remote_host is empty")
	}
	user := strings.TrimSpace(cfg.SyncRemoteUser)
	target := host
	if user != "" {
		target = user + "@" + host
	}
	port := cfg.SyncRemotePort
	if port <= 0 {
		port = 22
	}
	remoteBin := strings.TrimSpace(cfg.SyncRemoteBin)
	if remoteBin == "" {
		remoteBin = "~/.local/bin/intel-hub"
	}
	remoteOut := strings.TrimSpace(cfg.SyncRemoteOut)
	if remoteOut == "" {
		remoteOut = "~/backups/intel-hub/intel_hub_live.db"
	}

	tmpSnap := filepath.Join(os.TempDir(), fmt.Sprintf("intel_hub_sync_%d.db", time.Now().UnixNano()))
	defer os.Remove(tmpSnap)
	if err := CreateOnlineSnapshot(ctx, srcDB, tmpSnap); err != nil {
		return DeltaStats{}, fmt.Errorf("create online snapshot: %w", err)
	}

	remoteCmd := fmt.Sprintf("%s ha-sync-recv --out %s", shellSingleQuote(remoteBin), shellSingleQuote(remoteOut))
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new",
		"-p", strconv.Itoa(port),
		target,
		remoteCmd,
	}
	cmd := exec.CommandContext(ctx, "ssh", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return DeltaStats{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return DeltaStats{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return DeltaStats{}, fmt.Errorf("start ssh delta receiver: %w", err)
	}

	stats, sendErr := SendDeltaStream(ctx, tmpSnap, stdout, stdin)
	_ = stdin.Close()
	waitErr := cmd.Wait()
	if sendErr != nil {
		return DeltaStats{}, fmt.Errorf("send delta stream: %w (stderr=%s)", sendErr, strings.TrimSpace(stderr.String()))
	}
	if waitErr != nil {
		return DeltaStats{}, fmt.Errorf("remote receiver failed: %w (%s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	return stats, nil
}
