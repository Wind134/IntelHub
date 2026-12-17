package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"intel-hub/internal/model"
)

var (
	shanghaiLoc = time.FixedZone("Asia/Shanghai", 8*3600)
	memDBSeq    atomic.Uint64
)

const sqliteConnPragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-8000)"

func buildSQLiteDSN(dbPath string, memID uint64, writePool bool) string {
	params := sqliteConnPragmas
	if writePool {
		params += "&_txlock=immediate"
	}
	if dbPath == ":memory:" {
		return fmt.Sprintf("file:intel_hub_mem_%d?mode=memory&cache=shared&%s", memID, params)
	}
	if strings.HasPrefix(dbPath, "file:") {
		sep := "?"
		if strings.Contains(dbPath, "?") {
			sep = "&"
		}
		return dbPath + sep + params
	}
	slash := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(filepath.ToSlash(dbPath))
	return "file:" + slash + "?" + params
}

// Store manages WAL-mode SQLite persistence with separated write/read pools.
type Store struct {
	dbPath  string
	writeDB *sql.DB
	readDB  *sql.DB
	writeMu sync.Mutex
}

// Open initializes the SQLite database in WAL mode and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}

	var memID uint64
	if dbPath == ":memory:" {
		memID = memDBSeq.Add(1)
	}

	writeDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath, memID, true))
	if err != nil {
		return nil, fmt.Errorf("open write sqlite: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	readDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath, memID, false))
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open read sqlite: %w", err)
	}
	readDB.SetMaxOpenConns(4)
	readDB.SetMaxIdleConns(4)

	s := &Store{
		dbPath:  dbPath,
		writeDB: writeDB,
		readDB:  readDB,
	}

	if err := s.applyPragmas(writeDB); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.applyPragmas(readDB); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.migrate(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	var errs []error
	if s.readDB != nil {
		if err := s.readDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if s.writeDB != nil {
		if err := s.writeDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Store) ReadDB() *sql.DB  { return s.readDB }
func (s *Store) WriteDB() *sql.DB { return s.writeDB }
func (s *Store) LockWrite()       { s.writeMu.Lock() }
func (s *Store) UnlockWrite()     { s.writeMu.Unlock() }

// IsReadOnly reports whether the store was opened in standby read-only mode.
func (s *Store) IsReadOnly() bool { return s == nil || s.writeDB == nil }

// OpenReadOnly opens an existing SQLite database without write connections or DDL migrations.
func OpenReadOnly(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("db_path is empty")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if _, err := os.Stat(dbPath); err != nil {
			return nil, fmt.Errorf("stat read-only db %s: %w", dbPath, err)
		}
	}
	slash := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(filepath.ToSlash(dbPath))
	dsn := dbPath
	if !strings.HasPrefix(dbPath, "file:") && dbPath != ":memory:" {
		dsn = "file:" + slash
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	rdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open read-only sqlite: %w", err)
	}
	rdb.SetMaxOpenConns(4)
	rdb.SetMaxIdleConns(2)
	if err := rdb.Ping(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("ping read-only sqlite: %w", err)
	}
	return &Store{dbPath: dbPath, readDB: rdb}, nil
}

// LatestEventTimestamp returns the newest intel_events timestamp (seconds) or 0 when empty.
func (s *Store) LatestEventTimestamp(ctx context.Context) (int64, error) {
	if s == nil || s.readDB == nil {
		return 0, fmt.Errorf("store not open")
	}
	var ts sql.NullInt64
	if err := s.readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(COALESCE(NULLIF(published_at, 0), created_at)), 0) FROM intel_events`).Scan(&ts); err != nil {
		return 0, err
	}
	return ts.Int64, nil
}

func (s *Store) applyPragmas(db *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA temp_store = MEMORY;",
		"PRAGMA cache_size = -8000;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("exec %s: %w", p, err)
		}
	}
	return nil
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS dedup_fingerprints (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    source_uid    TEXT NOT NULL UNIQUE,
    url_hash      TEXT NOT NULL,
    simhash       INTEGER NOT NULL,
    band0         INTEGER NOT NULL,
    band1         INTEGER NOT NULL,
    band2         INTEGER NOT NULL,
    band3         INTEGER NOT NULL,
    title_preview TEXT NOT NULL DEFAULT '',
    first_seen_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_dedup_url ON dedup_fingerprints(url_hash);
CREATE INDEX IF NOT EXISTS idx_dedup_band0 ON dedup_fingerprints(band0, first_seen_at);
CREATE INDEX IF NOT EXISTS idx_dedup_band1 ON dedup_fingerprints(band1, first_seen_at);
CREATE INDEX IF NOT EXISTS idx_dedup_band2 ON dedup_fingerprints(band2, first_seen_at);
CREATE INDEX IF NOT EXISTS idx_dedup_band3 ON dedup_fingerprints(band3, first_seen_at);
CREATE INDEX IF NOT EXISTS idx_dedup_seen ON dedup_fingerprints(first_seen_at);

CREATE TABLE IF NOT EXISTS intel_events (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    event_code          TEXT NOT NULL UNIQUE,
    source_name         TEXT NOT NULL,
    category            TEXT NOT NULL,
    raw_title           TEXT NOT NULL,
    zh_title            TEXT NOT NULL,
    summary             TEXT NOT NULL,
    impact_analysis     TEXT NOT NULL DEFAULT '',
    canonical_url       TEXT NOT NULL,
    entities_json       TEXT NOT NULL DEFAULT '[]',
    follow_ups_json     TEXT NOT NULL DEFAULT '[]',
    quote_snapshot_json TEXT NOT NULL DEFAULT '{}',
    score               INTEGER NOT NULL,
    tier                TEXT NOT NULL,
    is_bookmarked       INTEGER NOT NULL DEFAULT 0,
    user_note           TEXT NOT NULL DEFAULT '',
    push_status         TEXT NOT NULL,
    verification_status TEXT NOT NULL DEFAULT 'none',
    verification_note   TEXT NOT NULL DEFAULT '',
    feishu_message_id   TEXT NOT NULL DEFAULT '',
    search_tokens       TEXT NOT NULL DEFAULT '',
    published_at        INTEGER NOT NULL,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_created ON intel_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_published ON intel_events(published_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_cat_score_time ON intel_events(category, score DESC, published_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_bookmarked ON intel_events(is_bookmarked, published_at DESC) WHERE is_bookmarked = 1;

CREATE TABLE IF NOT EXISTS event_entities (
    entity_norm  TEXT NOT NULL,
    event_id     INTEGER NOT NULL REFERENCES intel_events(id) ON DELETE CASCADE,
    published_at INTEGER NOT NULL,
    score        INTEGER NOT NULL,
    PRIMARY KEY (entity_norm, event_id)
);
CREATE INDEX IF NOT EXISTS idx_entity_timeline ON event_entities(entity_norm, published_at DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS intel_events_fts USING fts5(
    event_code, zh_title, raw_title, summary, impact_analysis, entities_json, search_tokens,
    content='intel_events', content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);

CREATE TRIGGER IF NOT EXISTS intel_events_ai AFTER INSERT ON intel_events BEGIN
    INSERT INTO intel_events_fts(rowid, event_code, zh_title, raw_title, summary, impact_analysis, entities_json, search_tokens)
    VALUES (new.id, new.event_code, new.zh_title, new.raw_title, new.summary, new.impact_analysis, new.entities_json, new.search_tokens);
END;

CREATE TRIGGER IF NOT EXISTS intel_events_ad AFTER DELETE ON intel_events BEGIN
    INSERT INTO intel_events_fts(intel_events_fts, rowid, event_code, zh_title, raw_title, summary, impact_analysis, entities_json, search_tokens)
    VALUES('delete', old.id, old.event_code, old.zh_title, old.raw_title, old.summary, old.impact_analysis, old.entities_json, old.search_tokens);
END;

CREATE TRIGGER IF NOT EXISTS intel_events_au AFTER UPDATE ON intel_events BEGIN
    INSERT INTO intel_events_fts(intel_events_fts, rowid, event_code, zh_title, raw_title, summary, impact_analysis, entities_json, search_tokens)
    VALUES('delete', old.id, old.event_code, old.zh_title, old.raw_title, old.summary, old.impact_analysis, old.entities_json, old.search_tokens);
    INSERT INTO intel_events_fts(rowid, event_code, zh_title, raw_title, summary, impact_analysis, entities_json, search_tokens)
    VALUES (new.id, new.event_code, new.zh_title, new.raw_title, new.summary, new.impact_analysis, new.entities_json, new.search_tokens);
END;

CREATE TABLE IF NOT EXISTS digest_queue (
    event_id     INTEGER PRIMARY KEY REFERENCES intel_events(id) ON DELETE CASCADE,
    category     TEXT NOT NULL,
    bullet_point TEXT NOT NULL,
    digested_at  INTEGER DEFAULT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_digest_pending ON digest_queue(digested_at, category, created_at);

CREATE TABLE IF NOT EXISTS daily_digests (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    digest_date TEXT NOT NULL UNIQUE,
    title       TEXT NOT NULL,
    content_md  TEXT NOT NULL,
    event_count INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS event_threads (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id   INTEGER NOT NULL REFERENCES intel_events(id) ON DELETE CASCADE,
    role       TEXT NOT NULL,
    content_md TEXT NOT NULL,
    model_used TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_threads_event ON event_threads(event_id, created_at ASC);

CREATE TABLE IF NOT EXISTS client_devices (
    device_id       TEXT PRIMARY KEY,
    device_name     TEXT NOT NULL,
    platform        TEXT NOT NULL,
    fcm_token       TEXT NOT NULL DEFAULT '',
    min_push_score  INTEGER NOT NULL DEFAULT 8,
    categories_json TEXT NOT NULL DEFAULT '["finance","ai","bigtech","world"]',
    quiet_hours     TEXT NOT NULL DEFAULT '',
    last_seen_at    INTEGER NOT NULL,
    created_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS cooldown_locks (
    entity_key    TEXT PRIMARY KEY,
    last_event_id INTEGER NOT NULL,
    last_score    INTEGER NOT NULL DEFAULT 8,
    hit_count     INTEGER NOT NULL DEFAULT 1,
    expires_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS source_states (
    source_name       TEXT PRIMARY KEY,
    source_type       TEXT NOT NULL,
    cursor_value      TEXT NOT NULL DEFAULT '',
    etag              TEXT NOT NULL DEFAULT '',
    last_modified     TEXT NOT NULL DEFAULT '',
    last_success_at   INTEGER NOT NULL DEFAULT 0,
    last_error_at     INTEGER NOT NULL DEFAULT 0,
    last_error_msg    TEXT NOT NULL DEFAULT '',
    consecutive_fails INTEGER NOT NULL DEFAULT 0,
    alerted_offline   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS api_budget_ledger (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    month_key     TEXT NOT NULL,
    provider      TEXT NOT NULL,
    request_count INTEGER NOT NULL DEFAULT 0,
    units_used    INTEGER NOT NULL DEFAULT 0,
    estimated_usd REAL NOT NULL DEFAULT 0.0,
    updated_at    INTEGER NOT NULL,
    UNIQUE(month_key, provider)
);

CREATE TABLE IF NOT EXISTS llm_usage_daily (
    usage_date        TEXT NOT NULL,
    provider          TEXT NOT NULL,
    model             TEXT NOT NULL,
    scene             TEXT NOT NULL,
    request_count     INTEGER NOT NULL DEFAULT 0,
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens      INTEGER NOT NULL DEFAULT 0,
    estimated_count   INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL,
    PRIMARY KEY (usage_date, provider, model, scene)
);
CREATE INDEX IF NOT EXISTS idx_llm_usage_date ON llm_usage_daily(usage_date DESC);

CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS event_embeddings (
    event_id   INTEGER PRIMARY KEY REFERENCES intel_events(id) ON DELETE CASCADE,
    model      TEXT NOT NULL,
    dims       INTEGER NOT NULL,
    vector     BLOB NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_event_emb_created ON event_embeddings(created_at DESC);

CREATE TABLE IF NOT EXISTS event_articles (
    event_id      INTEGER PRIMARY KEY REFERENCES intel_events(id) ON DELETE CASCADE,
    event_code    TEXT NOT NULL DEFAULT '',
    canonical_url TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'ok',
    title         TEXT NOT NULL DEFAULT '',
    byline        TEXT NOT NULL DEFAULT '',
    site_name     TEXT NOT NULL DEFAULT '',
    lead_image    TEXT NOT NULL DEFAULT '',
    language      TEXT NOT NULL DEFAULT 'zh',
    content_md    TEXT NOT NULL DEFAULT '',
    translated_md TEXT NOT NULL DEFAULT '',
    images_json   TEXT NOT NULL DEFAULT '[]',
    char_count    INTEGER NOT NULL DEFAULT 0,
    error_msg     TEXT NOT NULL DEFAULT '',
    fetched_at    INTEGER NOT NULL,
    translated_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_event_articles_fetched ON event_articles(fetched_at DESC);

CREATE TABLE IF NOT EXISTS user_stock_watchlist (
    market     TEXT NOT NULL,
    symbol     TEXT NOT NULL,
    name       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    PRIMARY KEY (market, symbol)
);
`
	if _, err := s.writeDB.Exec(schema); err != nil {
		return err
	}
	// Safe additive column migration for existing databases
	_, _ = s.writeDB.Exec(`ALTER TABLE intel_events ADD COLUMN feishu_message_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.writeDB.Exec(`ALTER TABLE intel_events ADD COLUMN follow_ups_json TEXT NOT NULL DEFAULT '[]'`)
	return s.migrateAuth()
}

func simhashBands(h uint64) (int64, int64, int64, int64) {
	return int64((h >> 48) & 0xFFFF),
		int64((h >> 32) & 0xFFFF),
		int64((h >> 16) & 0xFFFF),
		int64(h & 0xFFFF)
}

// CheckAndRecordFingerprint checks exact source_uid, canonical url_hash, and 64-bit SimHash
// Hamming distance <= maxHamming within the last 48h. Returns (isDup, reason, err).
func (s *Store) CheckAndRecordFingerprint(ctx context.Context, sourceUID, urlHash string, simhash uint64, titlePreview string, maxHamming int) (bool, string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	now := time.Now().Unix()
	var seenAt int64
	if err := s.writeDB.QueryRowContext(ctx, `SELECT first_seen_at FROM dedup_fingerprints WHERE source_uid = ? LIMIT 1`, sourceUID).Scan(&seenAt); err == nil {
		if now-seenAt > 86400 {
			_, _ = s.writeDB.ExecContext(ctx, `UPDATE dedup_fingerprints SET first_seen_at = ? WHERE source_uid = ?`, now, sourceUID)
		}
		return true, "source_uid", nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, "", err
	}

	if urlHash != "" {
		var id int64
		if err := s.writeDB.QueryRowContext(ctx, `SELECT id, first_seen_at FROM dedup_fingerprints WHERE url_hash = ? LIMIT 1`, urlHash).Scan(&id, &seenAt); err == nil {
			if now-seenAt > 86400 {
				_, _ = s.writeDB.ExecContext(ctx, `UPDATE dedup_fingerprints SET first_seen_at = ? WHERE id = ?`, now, id)
			}
			return true, "url_hash", nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return false, "", err
		}
	}

	b0, b1, b2, b3 := simhashBands(simhash)
	if simhash != 0 && maxHamming >= 0 {
		cutoff := time.Now().Add(-48 * time.Hour).Unix()
		rows, err := s.writeDB.QueryContext(ctx, `
			SELECT simhash FROM dedup_fingerprints
			WHERE first_seen_at >= ? AND (band0 = ? OR band1 = ? OR band2 = ? OR band3 = ?)
			LIMIT 200
		`, cutoff, b0, b1, b2, b3)
		if err != nil {
			return false, "", err
		}
		var dupSim bool
		for rows.Next() {
			var existing int64
			if err := rows.Scan(&existing); err == nil {
				if bits.OnesCount64(simhash^uint64(existing)) <= maxHamming {
					dupSim = true
					break
				}
			}
		}
		_ = rows.Close()
		if dupSim {
			return true, "simhash", nil
		}
	}

	titlePreview = limitRunes(titlePreview, 120)
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT OR IGNORE INTO dedup_fingerprints
		(source_uid, url_hash, simhash, band0, band1, band2, band3, title_preview, first_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sourceUID, urlHash, int64(simhash), b0, b1, b2, b3, titlePreview, now)
	return false, "", err
}

// RecordFingerprintOnly inserts a watermark fingerprint without SimHash comparison (used for migration/baseline).
func (s *Store) RecordFingerprintOnly(ctx context.Context, sourceUID, urlHash string, simhash uint64, titlePreview string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	b0, b1, b2, b3 := simhashBands(simhash)
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT OR IGNORE INTO dedup_fingerprints
		(source_uid, url_hash, simhash, band0, band1, band2, band3, title_preview, first_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sourceUID, urlHash, int64(simhash), b0, b1, b2, b3, limitRunes(titlePreview, 120), time.Now().Unix())
	return err
}

// PruneOldFingerprints deletes dedup fingerprints older than retentionDays (intel_events is never deleted).
func (s *Store) PruneOldFingerprints(ctx context.Context, retentionDays int) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	res, err := s.writeDB.ExecContext(ctx, `DELETE FROM dedup_fingerprints WHERE first_seen_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// InsertEvent persists a scored intelligence event permanently, indexes entities + CJK FTS5, and queues P2 for digest.
func (s *Store) InsertEvent(ctx context.Context, ev *model.IntelEvent) (*model.IntelEvent, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	now := time.Now()
	nowUnix := now.Unix()
	if ev.PublishedAt == 0 {
		ev.PublishedAt = nowUnix
	}
	ev.CreatedAt = nowUnix
	ev.UpdatedAt = nowUnix
	if ev.Tier == "" {
		ev.Tier = model.TierFromScore(ev.Score)
	}
	if ev.VerificationStatus == "" {
		ev.VerificationStatus = "none"
	}
	if ev.QuoteSnapshot == "" {
		ev.QuoteSnapshot = "{}"
	}
	entitiesJSON, _ := json.Marshal(ev.Entities)
	if len(ev.Entities) == 0 {
		entitiesJSON = []byte("[]")
	}
	followUpsJSON, _ := json.Marshal(ev.FollowUps)
	if len(ev.FollowUps) == 0 {
		followUpsJSON = []byte("[]")
	}

	searchTokens := BuildCJKSearchTokens(ev.EventCode, ev.ZhTitle, ev.RawTitle, ev.Summary, ev.ImpactAnalysis, strings.Join(ev.Entities, " "))

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Placeholder unique code before we know autoincrement ID, then finalize EVT-YYYYMMDD-NNNN.
	tempCode := fmt.Sprintf("TMP-%d", now.UnixNano())
	if ev.EventCode != "" {
		tempCode = ev.EventCode
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO intel_events (
			event_code, source_name, category, raw_title, zh_title, summary, impact_analysis,
			canonical_url, entities_json, follow_ups_json, quote_snapshot_json, score, tier, is_bookmarked, user_note,
			push_status, verification_status, verification_note, search_tokens, published_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, tempCode, ev.SourceName, ev.Category, ev.RawTitle, ev.ZhTitle, ev.Summary, ev.ImpactAnalysis,
		ev.CanonicalURL, string(entitiesJSON), string(followUpsJSON), ev.QuoteSnapshot, ev.Score, ev.Tier, boolToInt(ev.IsBookmarked), ev.UserNote,
		ev.PushStatus, ev.VerificationStatus, ev.VerificationNote, searchTokens, ev.PublishedAt, ev.CreatedAt, ev.UpdatedAt)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	ev.ID = id

	if ev.EventCode == "" {
		dateStr := now.In(shanghaiLoc).Format("20060102")
		ev.EventCode = fmt.Sprintf("EVT-%s-%04d", dateStr, id)
		updatedTokens := BuildCJKSearchTokens(ev.EventCode, ev.ZhTitle, ev.RawTitle, ev.Summary, ev.ImpactAnalysis, strings.Join(ev.Entities, " "))
		if _, err := tx.ExecContext(ctx, `UPDATE intel_events SET event_code = ?, search_tokens = ? WHERE id = ?`, ev.EventCode, updatedTokens, id); err != nil {
			return nil, err
		}
	}

	for _, ent := range ev.Entities {
		norm := strings.ToUpper(strings.TrimSpace(ent))
		if norm == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO event_entities (entity_norm, event_id, published_at, score)
			VALUES (?, ?, ?, ?)
		`, norm, id, ev.PublishedAt, ev.Score); err != nil {
			return nil, err
		}
	}

	if ev.Score >= 5 && ev.Score <= 7 && ev.PushStatus != "archived" {
		bullet := ev.ZhTitle
		if ev.ImpactAnalysis != "" {
			bullet = ev.ZhTitle + " — " + ev.ImpactAnalysis
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO digest_queue (event_id, category, bullet_point, created_at)
			VALUES (?, ?, ?, ?)
		`, id, ev.Category, bullet, nowUnix); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

// UpdateEventPushStatus updates push_status on a persisted event (e.g. cooled_down).
func (s *Store) UpdateEventPushStatus(ctx context.Context, eventID int64, pushStatus string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE intel_events SET push_status = ?, updated_at = ? WHERE id = ?
	`, pushStatus, time.Now().Unix(), eventID)
	return err
}

// UpdateEventVerification updates the multi-source fact-check status on an event.
func (s *Store) UpdateEventVerification(ctx context.Context, eventID int64, status, note string) (*model.IntelEvent, error) {
	s.writeMu.Lock()
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE intel_events
		SET verification_status = ?, verification_note = ?, updated_at = ?
		WHERE id = ?
	`, status, note, time.Now().Unix(), eventID)
	s.writeMu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.GetEventByID(ctx, eventID)
}

// ListRecentEventsForDedup fetches events created within window for post-scoring cross-source corroboration.
func (s *Store) ListRecentEventsForDedup(ctx context.Context, window time.Duration, limit int) ([]model.IntelEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	cutoff := time.Now().Add(-window).Unix()
	rows, err := s.readDB.QueryContext(ctx, selectEventCols+` FROM intel_events e WHERE e.created_at >= ? ORDER BY e.created_at DESC LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.IntelEvent
	for rows.Next() {
		ev, err := scanEvent(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, *ev)
	}
	return list, rows.Err()
}

// EventEmbeddingRow represents a stored vector record for an event.
type EventEmbeddingRow struct {
	EventID   int64
	Model     string
	Dims      int
	Vector    []byte
	CreatedAt int64
}

// UpsertEventEmbedding stores or replaces the vector embedding for an event.
func (s *Store) UpsertEventEmbedding(ctx context.Context, eventID int64, modelName string, dims int, vecBlob []byte, createdAt int64) error {
	if eventID <= 0 || modelName == "" || dims <= 0 || len(vecBlob) == 0 {
		return nil
	}
	if createdAt <= 0 {
		createdAt = time.Now().Unix()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO event_embeddings (event_id, model, dims, vector, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(event_id) DO UPDATE SET
			model = excluded.model,
			dims = excluded.dims,
			vector = excluded.vector,
			created_at = excluded.created_at
	`, eventID, modelName, dims, vecBlob, createdAt)
	return err
}

// ListRecentEmbeddings loads recent embeddings strictly matching (model, dims) for in-memory cosine search.
func (s *Store) ListRecentEmbeddings(ctx context.Context, window time.Duration, limit int, modelName string, dims int) ([]EventEmbeddingRow, error) {
	if limit <= 0 || limit > 2000 {
		limit = 1000
	}
	cutoff := time.Now().Add(-window).Unix()
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT event_id, model, dims, vector, created_at
		FROM event_embeddings
		WHERE created_at >= ? AND model = ? AND dims = ?
		ORDER BY created_at DESC
		LIMIT ?
	`, cutoff, modelName, dims, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventEmbeddingRow
	for rows.Next() {
		var r EventEmbeddingRow
		if err := rows.Scan(&r.EventID, &r.Model, &r.Dims, &r.Vector, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListEventsMissingEmbeddings returns recent events (sinceTS) that lack an embedding for (modelName, dims).
func (s *Store) ListEventsMissingEmbeddings(ctx context.Context, sinceTS int64, modelName string, dims int, limit int) ([]model.IntelEvent, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.readDB.QueryContext(ctx, selectEventCols+`
		FROM intel_events e
		LEFT JOIN event_embeddings emb ON emb.event_id = e.id AND emb.model = ? AND emb.dims = ?
		WHERE e.created_at >= ? AND e.score >= 5 AND emb.event_id IS NULL
		ORDER BY e.created_at DESC
		LIMIT ?
	`, modelName, dims, sinceTS, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.IntelEvent
	for rows.Next() {
		ev, err := scanEvent(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

// PruneOldEmbeddings deletes vector blobs older than retentionDays (events themselves stay archived).
func (s *Store) PruneOldEmbeddings(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	res, err := s.writeDB.ExecContext(ctx, `DELETE FROM event_embeddings WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SearchCandidateEventsByFTS recalls recent events within cutoffTS via relaxed OR BM25 search.
func (s *Store) SearchCandidateEventsByFTS(ctx context.Context, queryText string, cutoffTS int64, limit int) ([]model.IntelEvent, error) {
	ftsQ := BuildFTSRecallQuery(queryText, 24)
	if ftsQ == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := s.readDB.QueryContext(ctx, selectEventCols+`
		FROM intel_events_fts
		JOIN intel_events e ON e.id = intel_events_fts.rowid
		WHERE intel_events_fts MATCH ? AND e.created_at >= ?
		ORDER BY bm25(intel_events_fts, 12.0, 10.0, 6.0, 2.0, 5.0, 8.0, 4.0) ASC, e.created_at DESC
		LIMIT ?
	`, ftsQ, cutoffTS, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.IntelEvent
	for rows.Next() {
		ev, err := scanEvent(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

// ListRecentEventsByEntities recalls recent events sharing any normalized entity within cutoffTS.
func (s *Store) ListRecentEventsByEntities(ctx context.Context, entities []string, cutoffTS int64, limit int) ([]model.IntelEvent, error) {
	if len(entities) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 15
	}
	placeholders := make([]string, 0, len(entities))
	args := make([]any, 0, len(entities)+2)
	for _, ent := range entities {
		norm := strings.ToUpper(strings.TrimSpace(ent))
		if norm == "" {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, norm)
	}
	if len(placeholders) == 0 {
		return nil, nil
	}
	args = append(args, cutoffTS, limit)
	q := selectEventCols + `
		FROM intel_events e
		WHERE e.created_at >= ? AND EXISTS (
			SELECT 1 FROM event_entities ee
			WHERE ee.event_id = e.id AND ee.entity_norm IN (` + strings.Join(placeholders, ",") + `)
		)
		ORDER BY e.created_at DESC
		LIMIT ?`
	// Reorder args to match (cutoffTS, entities..., limit)
	ordered := make([]any, 0, len(args))
	ordered = append(ordered, cutoffTS)
	ordered = append(ordered, args[:len(placeholders)]...)
	ordered = append(ordered, limit)
	rows, err := s.readDB.QueryContext(ctx, q, ordered...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.IntelEvent
	for rows.Next() {
		ev, err := scanEvent(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

// GetEventsByIDs fetches events by a slice of IDs and returns a map keyed by event ID.
func (s *Store) GetEventsByIDs(ctx context.Context, ids []int64) (map[int64]model.IntelEvent, error) {
	out := make(map[int64]model.IntelEvent, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(placeholders) == 0 {
		return out, nil
	}
	rows, err := s.readDB.QueryContext(ctx, selectEventCols+` FROM intel_events e WHERE e.id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		ev, err := scanEvent(rows, false)
		if err != nil {
			return nil, err
		}
		out[ev.ID] = *ev
	}
	return out, rows.Err()
}

// EventMergeUpdate describes an atomic corroboration, progress update, or score promotion applied to an existing event.
type EventMergeUpdate struct {
	VerificationStatus string
	VerificationNote   string
	PromoteScore       int
	PromotePushStatus  string
	AddEntities        []string
}

// MergeEventUpdate atomically updates verification notes, optional score/tier promotion, and extra entities on an existing event.
func (s *Store) MergeEventUpdate(ctx context.Context, eventID int64, upd EventMergeUpdate) (*model.IntelEvent, error) {
	s.writeMu.Lock()
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		s.writeMu.Unlock()
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var curScore int
	var curTier, curPush, curVerStatus, curVerNote, curEntJSON, eventCode, zhTitle, rawTitle, summary, impact string
	var publishedAt int64
	if err := tx.QueryRowContext(ctx, `
		SELECT event_code, zh_title, raw_title, summary, impact_analysis, entities_json,
		       score, tier, push_status, verification_status, verification_note, published_at
		FROM intel_events WHERE id = ?
	`, eventID).Scan(&eventCode, &zhTitle, &rawTitle, &summary, &impact, &curEntJSON,
		&curScore, &curTier, &curPush, &curVerStatus, &curVerNote, &publishedAt); err != nil {
		s.writeMu.Unlock()
		return nil, err
	}

	newScore := curScore
	newTier := curTier
	if upd.PromoteScore > curScore {
		newScore = upd.PromoteScore
		newTier = model.TierFromScore(newScore)
	}
	newPush := curPush
	if upd.PromotePushStatus != "" {
		newPush = upd.PromotePushStatus
	}
	newVerStatus := curVerStatus
	if upd.VerificationStatus != "" {
		newVerStatus = upd.VerificationStatus
	}
	newVerNote := curVerNote
	if upd.VerificationNote != "" {
		newVerNote = upd.VerificationNote
	}

	var curEntities []string
	_ = json.Unmarshal([]byte(curEntJSON), &curEntities)
	entSeen := make(map[string]struct{}, len(curEntities)+len(upd.AddEntities))
	for _, e := range curEntities {
		if norm := strings.ToUpper(strings.TrimSpace(e)); norm != "" {
			entSeen[norm] = struct{}{}
		}
	}
	var added []string
	for _, e := range upd.AddEntities {
		norm := strings.ToUpper(strings.TrimSpace(e))
		if norm == "" {
			continue
		}
		if _, ok := entSeen[norm]; ok {
			continue
		}
		entSeen[norm] = struct{}{}
		curEntities = append(curEntities, norm)
		added = append(added, norm)
	}
	entJSONBytes, _ := json.Marshal(curEntities)
	if len(curEntities) == 0 {
		entJSONBytes = []byte("[]")
	}

	nowUnix := time.Now().Unix()
	searchTokens := BuildCJKSearchTokens(eventCode, zhTitle, rawTitle, summary, impact, strings.Join(curEntities, " "))
	if _, err := tx.ExecContext(ctx, `
		UPDATE intel_events
		SET score = ?, tier = ?, push_status = ?, verification_status = ?, verification_note = ?,
		    entities_json = ?, search_tokens = ?, updated_at = ?
		WHERE id = ?
	`, newScore, newTier, newPush, newVerStatus, newVerNote, string(entJSONBytes), searchTokens, nowUnix, eventID); err != nil {
		s.writeMu.Unlock()
		return nil, err
	}

	for _, norm := range added {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO event_entities (entity_norm, event_id, published_at, score)
			VALUES (?, ?, ?, ?)
		`, norm, eventID, publishedAt, newScore); err != nil {
			s.writeMu.Unlock()
			return nil, err
		}
	}
	if newScore != curScore {
		_, _ = tx.ExecContext(ctx, `UPDATE event_entities SET score = ? WHERE event_id = ?`, newScore, eventID)
	}
	// If promoted from P2 (<8) to P1 (>=8), remove pending digest_queue entry so it won't double-appear in P2 queue.
	if curScore < 8 && newScore >= 8 {
		_, _ = tx.ExecContext(ctx, `DELETE FROM digest_queue WHERE event_id = ? AND digested_at IS NULL`, eventID)
	}

	if err := tx.Commit(); err != nil {
		s.writeMu.Unlock()
		return nil, err
	}
	s.writeMu.Unlock()
	return s.GetEventByID(ctx, eventID)
}

// PurgeLowScoreEvents permanently deletes stored events with score < minScore (cascading entities/FTS/digest).
func (s *Store) PurgeLowScoreEvents(ctx context.Context, minScore int) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.writeDB.ExecContext(ctx, `DELETE FROM intel_events WHERE score < ?`, minScore)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetFeishuMessageID records the Feishu message_id returned when sending the original P1 alert card.
func (s *Store) SetFeishuMessageID(ctx context.Context, eventID int64, messageID string) error {
	if messageID == "" {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE intel_events SET feishu_message_id = ?, updated_at = ? WHERE id = ?
	`, messageID, time.Now().Unix(), eventID)
	return err
}

// SetBookmark updates bookmark status and user note for a historical event.
func (s *Store) SetBookmark(ctx context.Context, eventCode string, bookmarked bool, userNote *string) (*model.IntelEvent, error) {
	s.writeMu.Lock()
	var err error
	if userNote != nil {
		_, err = s.writeDB.ExecContext(ctx, `
			UPDATE intel_events SET is_bookmarked = ?, user_note = ?, updated_at = ? WHERE event_code = ?
		`, boolToInt(bookmarked), *userNote, time.Now().Unix(), eventCode)
	} else {
		_, err = s.writeDB.ExecContext(ctx, `
			UPDATE intel_events SET is_bookmarked = ?, updated_at = ? WHERE event_code = ?
		`, boolToInt(bookmarked), time.Now().Unix(), eventCode)
	}
	s.writeMu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.GetEventByCode(ctx, eventCode)
}

func (s *Store) GetEventByID(ctx context.Context, id int64) (*model.IntelEvent, error) {
	row := s.readDB.QueryRowContext(ctx, selectEventCols+` FROM intel_events e WHERE e.id = ?`, id)
	return scanEvent(row, false)
}

func (s *Store) GetEventByCode(ctx context.Context, code string) (*model.IntelEvent, error) {
	row := s.readDB.QueryRowContext(ctx, selectEventCols+` FROM intel_events e WHERE e.event_code = ?`, code)
	return scanEvent(row, false)
}

const selectEventCols = `
SELECT e.id, e.event_code, e.source_name, e.category, e.raw_title, e.zh_title, e.summary,
       e.impact_analysis, e.canonical_url, e.entities_json, e.follow_ups_json, e.quote_snapshot_json,
       e.score, e.tier, e.is_bookmarked, e.user_note, e.push_status,
       e.verification_status, e.verification_note, e.feishu_message_id, e.published_at, e.created_at, e.updated_at`

// ListEvents performs cursor-based or multi-faceted historical queries across the full archive.
func (s *Store) ListEvents(ctx context.Context, f model.EventFilter) ([]model.IntelEvent, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}

	useFTS := strings.TrimSpace(f.Query) != ""
	var sb strings.Builder
	var args []any

	if useFTS {
		ftsQuery := BuildFTSQuery(f.Query)
		if ftsQuery == "" {
			useFTS = false
		} else {
			sb.WriteString(selectEventCols)
			sb.WriteString(`, snippet(intel_events_fts, 1, '<mark>', '</mark>', '...', 24) AS snip `)
			sb.WriteString(`FROM intel_events_fts JOIN intel_events e ON e.id = intel_events_fts.rowid WHERE intel_events_fts MATCH ?`)
			args = append(args, ftsQuery)
		}
	}
	if !useFTS {
		sb.WriteString(selectEventCols)
		sb.WriteString(` FROM intel_events e WHERE 1=1`)
	}

	if len(f.Categories) > 0 {
		placeholders := make([]string, len(f.Categories))
		for i, c := range f.Categories {
			placeholders[i] = "?"
			args = append(args, c)
		}
		sb.WriteString(` AND e.category IN (` + strings.Join(placeholders, ",") + `)`)
	}
	if f.MinScore > 0 {
		sb.WriteString(` AND e.score >= ?`)
		args = append(args, f.MinScore)
	}
	if f.MaxScore > 0 {
		sb.WriteString(` AND e.score <= ?`)
		args = append(args, f.MaxScore)
	}
	if f.FromTS > 0 {
		sb.WriteString(` AND e.published_at >= ?`)
		args = append(args, f.FromTS)
	}
	if f.ToTS > 0 {
		sb.WriteString(` AND e.published_at <= ?`)
		args = append(args, f.ToTS)
	}
	if f.Source != "" {
		sb.WriteString(` AND e.source_name = ?`)
		args = append(args, f.Source)
	}
	if f.BookmarkedOnly {
		sb.WriteString(` AND e.is_bookmarked = 1`)
	}
	if f.VerifiedOnly {
		sb.WriteString(` AND e.verification_status = 'confirmed'`)
	}
	if f.PrimaryOnly {
		sb.WriteString(` AND (e.source_name LIKE '一手%' OR e.source_name IN ('openai-status','anthropic-status','cloudflare-status','github-status','cisa-kev','usgs-m6','finnhub_ws','finnhub'))`)
	}
	if f.Entity != "" {
		sb.WriteString(` AND EXISTS (SELECT 1 FROM event_entities ee WHERE ee.event_id = e.id AND ee.entity_norm = ?)`)
		args = append(args, strings.ToUpper(strings.TrimSpace(f.Entity)))
	}
	if f.BeforeID > 0 {
		sb.WriteString(` AND e.id < ?`)
		args = append(args, f.BeforeID)
	}
	if f.AfterID > 0 {
		sb.WriteString(` AND e.id > ?`)
		args = append(args, f.AfterID)
	}

	switch f.Sort {
	case "time_asc":
		sb.WriteString(` ORDER BY e.published_at ASC, e.id ASC`)
	case "score_desc":
		sb.WriteString(` ORDER BY e.score DESC, e.published_at DESC`)
	case "relevance":
		if useFTS {
			sb.WriteString(` ORDER BY bm25(intel_events_fts, 12.0, 10.0, 6.0, 2.0, 5.0, 8.0, 4.0) ASC, e.published_at DESC`)
		} else {
			sb.WriteString(` ORDER BY e.published_at DESC, e.id DESC`)
		}
	default:
		if f.AfterID > 0 {
			sb.WriteString(` ORDER BY e.id ASC`)
		} else {
			sb.WriteString(` ORDER BY e.published_at DESC, e.id DESC`)
		}
	}

	sb.WriteString(` LIMIT ?`)
	args = append(args, limit)

	rows, err := s.readDB.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []model.IntelEvent
	for rows.Next() {
		ev, err := scanEvent(rows, useFTS)
		if err != nil {
			return nil, err
		}
		events = append(events, *ev)
	}
	return events, rows.Err()
}

// GetEntityTimeline returns the full historical event timeline for a single normalized entity.
func (s *Store) GetEntityTimeline(ctx context.Context, entity string, fromTS, toTS int64, limit int) ([]model.IntelEvent, error) {
	return s.ListEvents(ctx, model.EventFilter{
		Entity: entity,
		FromTS: fromTS,
		ToTS:   toTS,
		Sort:   "time_desc",
		Limit:  limit,
	})
}

// CheckAndSetCooldown enforces per-entity P1 alert cooldown (default 30 minutes).
// Returns (cooledDown, err). A new event with score >= last_score+1 breaks cooldown.
func (s *Store) CheckAndSetCooldown(ctx context.Context, entityKey string, eventID int64, score int, ttl time.Duration) (bool, error) {
	if entityKey == "" {
		return false, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	now := time.Now().Unix()
	var lastScore int
	var expiresAt int64
	err := s.writeDB.QueryRowContext(ctx, `SELECT last_score, expires_at FROM cooldown_locks WHERE entity_key = ?`, entityKey).Scan(&lastScore, &expiresAt)
	if err == nil && expiresAt > now && score < lastScore+1 {
		_, _ = s.writeDB.ExecContext(ctx, `UPDATE cooldown_locks SET hit_count = hit_count + 1 WHERE entity_key = ?`, entityKey)
		return true, nil
	}

	_, err = s.writeDB.ExecContext(ctx, `
		INSERT INTO cooldown_locks (entity_key, last_event_id, last_score, hit_count, expires_at)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT(entity_key) DO UPDATE SET
			last_event_id = excluded.last_event_id,
			last_score = excluded.last_score,
			hit_count = 1,
			expires_at = excluded.expires_at
	`, entityKey, eventID, score, now+int64(ttl.Seconds()))
	return false, err
}

// PendingDigestItems returns un-digested 5-7 score items for the daily 21:00 briefing.
func (s *Store) PendingDigestItems(ctx context.Context) ([]model.DigestItem, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT d.event_id, e.event_code, d.category, e.zh_title, d.bullet_point, e.canonical_url, e.score, e.published_at, d.created_at
		FROM digest_queue d
		JOIN intel_events e ON e.id = d.event_id
		WHERE d.digested_at IS NULL
		ORDER BY d.category ASC, e.score DESC, e.published_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []model.DigestItem
	for rows.Next() {
		var it model.DigestItem
		if err := rows.Scan(&it.EventID, &it.EventCode, &it.Category, &it.ZhTitle, &it.BulletPoint, &it.URL, &it.Score, &it.PublishedAt, &it.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// AckDigestItems marks pending digest items created up to untilTS as digested.
func (s *Store) AckDigestItems(ctx context.Context, untilTS int64) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if untilTS == 0 {
		untilTS = time.Now().Unix()
	}
	res, err := s.writeDB.ExecContext(ctx, `
		UPDATE digest_queue SET digested_at = ? WHERE digested_at IS NULL AND created_at <= ?
	`, time.Now().Unix(), untilTS)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AckDigestEventIDs marks exact pending digest items by event_id as digested.
func (s *Store) AckDigestEventIDs(ctx context.Context, eventIDs []int64) (int64, error) {
	if len(eventIDs) == 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	placeholders := make([]string, len(eventIDs))
	args := make([]any, 0, len(eventIDs)+1)
	args = append(args, time.Now().Unix())
	for i, id := range eventIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	q := fmt.Sprintf(`UPDATE digest_queue SET digested_at = ? WHERE digested_at IS NULL AND event_id IN (%s)`, strings.Join(placeholders, ","))
	res, err := s.writeDB.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SaveDailyDigest stores a generated daily executive digest markdown.
func (s *Store) SaveDailyDigest(ctx context.Context, d model.DailyDigest) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if d.DigestDate == "" {
		d.DigestDate = time.Now().In(shanghaiLoc).Format("2006-01-02")
	}
	if d.CreatedAt == 0 {
		d.CreatedAt = time.Now().Unix()
	}
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO daily_digests (digest_date, title, content_md, event_count, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(digest_date) DO UPDATE SET
			title = excluded.title,
			content_md = excluded.content_md,
			event_count = excluded.event_count,
			created_at = excluded.created_at
	`, d.DigestDate, d.Title, d.ContentMD, d.EventCount, d.CreatedAt)
	return err
}

// ListDigests lists archived daily digests, optionally filtered by month ("YYYY-MM").
func (s *Store) ListDigests(ctx context.Context, month string, limit int) ([]model.DailyDigest, error) {
	if limit <= 0 || limit > 120 {
		limit = 31
	}
	var rows *sql.Rows
	var err error
	if month != "" {
		rows, err = s.readDB.QueryContext(ctx, `
			SELECT id, digest_date, title, content_md, event_count, created_at
			FROM daily_digests WHERE digest_date LIKE ? ORDER BY digest_date DESC LIMIT ?
		`, month+"%", limit)
	} else {
		rows, err = s.readDB.QueryContext(ctx, `
			SELECT id, digest_date, title, content_md, event_count, created_at
			FROM daily_digests ORDER BY digest_date DESC LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []model.DailyDigest
	for rows.Next() {
		var d model.DailyDigest
		if err := rows.Scan(&d.ID, &d.DigestDate, &d.Title, &d.ContentMD, &d.EventCount, &d.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// AppendThreadMessage saves a user or assistant message in an event's AI conversation history.
func (s *Store) AppendThreadMessage(ctx context.Context, eventID int64, role, contentMD, modelUsed string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO event_threads (event_id, role, content_md, model_used, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, eventID, role, contentMD, modelUsed, time.Now().Unix())
	return err
}

// GetEventThreads returns the full AI follow-up conversation for an event.
func (s *Store) GetEventThreads(ctx context.Context, eventID int64) ([]model.EventThread, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, event_id, role, content_md, model_used, created_at
		FROM event_threads WHERE event_id = ? ORDER BY id ASC
	`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.EventThread
	for rows.Next() {
		var m model.EventThread
		if err := rows.Scan(&m.ID, &m.EventID, &m.Role, &m.ContentMD, &m.ModelUsed, &m.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// UpsertDevice registers or updates a Windows/Android client device and its push preferences.
func (s *Store) UpsertDevice(ctx context.Context, d model.ClientDevice) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	now := time.Now().Unix()
	if d.MinPushScore <= 0 {
		d.MinPushScore = 8
	}
	if len(d.Categories) == 0 {
		d.Categories = []string{"finance", "ai", "bigtech", "world"}
	}
	catsJSON, _ := json.Marshal(d.Categories)
	if tok := strings.TrimSpace(d.FCMToken); tok != "" {
		_, _ = s.writeDB.ExecContext(ctx, `UPDATE client_devices SET fcm_token = '' WHERE fcm_token = ? AND device_id != ?`, tok, d.DeviceID)
	}
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO client_devices (device_id, device_name, platform, fcm_token, min_push_score, categories_json, quiet_hours, last_seen_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			device_name = excluded.device_name,
			platform = excluded.platform,
			fcm_token = CASE WHEN excluded.fcm_token != '' THEN excluded.fcm_token ELSE client_devices.fcm_token END,
			min_push_score = excluded.min_push_score,
			categories_json = excluded.categories_json,
			quiet_hours = excluded.quiet_hours,
			last_seen_at = excluded.last_seen_at
	`, d.DeviceID, d.DeviceName, d.Platform, d.FCMToken, d.MinPushScore, string(catsJSON), d.QuietHours, now, now)
	return err
}

// ClearDeviceFCMToken clears an unregistered FCM token only if it still matches staleToken.
func (s *Store) ClearDeviceFCMToken(ctx context.Context, deviceID, staleToken string) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.writeDB.ExecContext(ctx, `
		UPDATE client_devices SET fcm_token = '' WHERE device_id = ? AND fcm_token = ?
	`, deviceID, staleToken)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListFCMDevices returns registered Android devices with non-empty FCM tokens.
func (s *Store) ListFCMDevices(ctx context.Context) ([]model.ClientDevice, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT device_id, device_name, platform, fcm_token, min_push_score, categories_json, quiet_hours, last_seen_at, created_at
		FROM client_devices WHERE fcm_token != ''
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.ClientDevice
	for rows.Next() {
		var d model.ClientDevice
		var catsRaw string
		if err := rows.Scan(&d.DeviceID, &d.DeviceName, &d.Platform, &d.FCMToken, &d.MinPushScore, &catsRaw, &d.QuietHours, &d.LastSeenAt, &d.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(catsRaw), &d.Categories)
		list = append(list, d)
	}
	return list, rows.Err()
}

// ListStockWatchlist returns user-customized stock symbols across US/HK/CN firsthand feeds.
func (s *Store) ListStockWatchlist(ctx context.Context) ([]model.StockWatchItem, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT market, symbol, name, created_at
		FROM user_stock_watchlist
		ORDER BY created_at DESC, market ASC, symbol ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.StockWatchItem
	for rows.Next() {
		var it model.StockWatchItem
		if err := rows.Scan(&it.Market, &it.Symbol, &it.Name, &it.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, it)
	}
	return list, rows.Err()
}

// UpsertStockWatchItem adds or updates a custom watched stock symbol.
func (s *Store) UpsertStockWatchItem(ctx context.Context, item model.StockWatchItem) (model.StockWatchItem, error) {
	m, sym := model.NormalizeStockSymbol(item.Market, item.Symbol)
	if sym == "" {
		return model.StockWatchItem{}, fmt.Errorf("symbol is required")
	}
	name := strings.TrimSpace(item.Name)
	now := time.Now().Unix()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO user_stock_watchlist (market, symbol, name, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(market, symbol) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE user_stock_watchlist.name END
	`, m, sym, name, now)
	if err != nil {
		return model.StockWatchItem{}, err
	}
	return model.StockWatchItem{
		Market:    m,
		Symbol:    sym,
		Name:      name,
		CreatedAt: now,
	}, nil
}

// DeleteStockWatchItem removes a watched stock symbol.
func (s *Store) DeleteStockWatchItem(ctx context.Context, market, symbol string) error {
	m, sym := model.NormalizeStockSymbol(market, symbol)
	if sym == "" {
		return fmt.Errorf("symbol is required")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `DELETE FROM user_stock_watchlist WHERE market = ? AND symbol = ?`, m, sym)
	return err
}

// GetSourceState retrieves cursor and ETag state for a collector source.
func (s *Store) GetSourceState(ctx context.Context, name string) (*model.SourceState, error) {
	var st model.SourceState
	var alerted int
	err := s.readDB.QueryRowContext(ctx, `
		SELECT source_name, source_type, cursor_value, etag, last_modified, last_success_at, last_error_at, last_error_msg, consecutive_fails, alerted_offline
		FROM source_states WHERE source_name = ?
	`, name).Scan(&st.SourceName, &st.SourceType, &st.CursorValue, &st.ETag, &st.LastModified, &st.LastSuccessAt, &st.LastErrorAt, &st.LastErrorMsg, &st.ConsecutiveFails, &alerted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.AlertedOffline = alerted != 0
	return &st, nil
}

// UpsertSourceSuccess marks a collector fetch as healthy and saves its cursor/ETag.
func (s *Store) UpsertSourceSuccess(ctx context.Context, name, sourceType, cursor, etag, lastMod string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO source_states (source_name, source_type, cursor_value, etag, last_modified, last_success_at, consecutive_fails, alerted_offline)
		VALUES (?, ?, ?, ?, ?, ?, 0, 0)
		ON CONFLICT(source_name) DO UPDATE SET
			source_type = excluded.source_type,
			cursor_value = CASE WHEN excluded.cursor_value != '' THEN excluded.cursor_value ELSE source_states.cursor_value END,
			etag = CASE WHEN excluded.etag != '' THEN excluded.etag ELSE source_states.etag END,
			last_modified = CASE WHEN excluded.last_modified != '' THEN excluded.last_modified ELSE source_states.last_modified END,
			last_success_at = excluded.last_success_at,
			consecutive_fails = 0,
			alerted_offline = 0
	`, name, sourceType, cursor, etag, lastMod, time.Now().Unix())
	return err
}

// UpsertSourceError records a collector fetch failure without advancing its cursor.
func (s *Store) UpsertSourceError(ctx context.Context, name, sourceType, errMsg string) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	now := time.Now().Unix()
	errMsg = limitRunes(errMsg, 300)
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO source_states (source_name, source_type, last_error_at, last_error_msg, consecutive_fails)
		VALUES (?, ?, ?, ?, 1)
		ON CONFLICT(source_name) DO UPDATE SET
			last_error_at = excluded.last_error_at,
			last_error_msg = excluded.last_error_msg,
			consecutive_fails = source_states.consecutive_fails + 1
	`, name, sourceType, now, errMsg)
	if err != nil {
		return 0, err
	}
	var fails int
	_ = s.writeDB.QueryRowContext(ctx, `SELECT consecutive_fails FROM source_states WHERE source_name = ?`, name).Scan(&fails)
	return fails, nil
}

// ListSourceStates lists health rows for all configured sources.
func (s *Store) ListSourceStates(ctx context.Context) ([]model.SourceState, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT source_name, source_type, cursor_value, etag, last_modified, last_success_at, last_error_at, last_error_msg, consecutive_fails, alerted_offline
		FROM source_states ORDER BY source_name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.SourceState
	for rows.Next() {
		var st model.SourceState
		var alerted int
		if err := rows.Scan(&st.SourceName, &st.SourceType, &st.CursorValue, &st.ETag, &st.LastModified, &st.LastSuccessAt, &st.LastErrorAt, &st.LastErrorMsg, &st.ConsecutiveFails, &alerted); err != nil {
			return nil, err
		}
		st.AlertedOffline = alerted != 0
		list = append(list, st)
	}
	return list, rows.Err()
}

// CurrentMonthKey returns YYYY-MM in UTC+8.
func CurrentMonthKey() string {
	return time.Now().In(shanghaiLoc).Format("2006-01")
}

// RecordAPIBudget increments request count, units, and estimated USD spend for the current month.
func (s *Store) RecordAPIBudget(ctx context.Context, provider string, reqs, units int64, usd float64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	month := CurrentMonthKey()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO api_budget_ledger (month_key, provider, request_count, units_used, estimated_usd, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(month_key, provider) DO UPDATE SET
			request_count = api_budget_ledger.request_count + excluded.request_count,
			units_used = api_budget_ledger.units_used + excluded.units_used,
			estimated_usd = api_budget_ledger.estimated_usd + excluded.estimated_usd,
			updated_at = excluded.updated_at
	`, month, provider, reqs, units, usd, time.Now().Unix())
	return err
}

// GetMonthlyBudget returns current month spend breakdown and whether the hard cap is tripped.
func (s *Store) GetMonthlyBudget(ctx context.Context, monthlyCap float64) (model.BudgetSummary, error) {
	month := CurrentMonthKey()
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT month_key, provider, request_count, units_used, estimated_usd, updated_at
		FROM api_budget_ledger WHERE month_key = ? ORDER BY estimated_usd DESC
	`, month)
	if err != nil {
		return model.BudgetSummary{}, err
	}
	defer rows.Close()

	summary := model.BudgetSummary{
		MonthKey:      month,
		MonthlyCapUSD: monthlyCap,
	}
	for rows.Next() {
		var r model.BudgetRecord
		if err := rows.Scan(&r.MonthKey, &r.Provider, &r.RequestCount, &r.UnitsUsed, &r.EstimatedUSD, &r.UpdatedAt); err != nil {
			return summary, err
		}
		summary.TotalUSD += r.EstimatedUSD
		summary.Providers = append(summary.Providers, r)
	}
	summary.Tripped = monthlyCap > 0 && summary.TotalUSD >= monthlyCap
	return summary, rows.Err()
}

// GetSystemOverview builds the dashboard stats payload.
func (s *Store) GetSystemOverview(ctx context.Context, monthlyCap float64, activeWS int) (model.SystemOverview, error) {
	var ov model.SystemOverview
	ov.ActiveWSClients = activeWS
	ov.ServerTime = time.Now().Unix()

	_ = s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_events`).Scan(&ov.TotalEvents)
	_ = s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_events WHERE score >= 8 AND created_at >= ?`, time.Now().Add(-24*time.Hour).Unix()).Scan(&ov.P1Events24h)
	_ = s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_events WHERE is_bookmarked = 1`).Scan(&ov.BookmarkedEvents)
	_ = s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM daily_digests`).Scan(&ov.TotalDigests)
	_ = s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM client_devices`).Scan(&ov.RegisteredDevices)

	if s.dbPath != ":memory:" {
		if fi, err := os.Stat(s.dbPath); err == nil {
			ov.DBSizeBytes = fi.Size()
		}
	}
	ov.Sources, _ = s.ListSourceStates(ctx)
	ov.Budget, _ = s.GetMonthlyBudget(ctx, monthlyCap)
	if usage, err := s.GetLLMUsageSummary(ctx); err == nil {
		ov.LLMUsage = &usage
	}
	return ov, nil
}

// RecordLLMUsage upserts daily LLM token consumption by provider, model, and scene.
func (s *Store) RecordLLMUsage(ctx context.Context, rec model.LLMUsageRecord) error {
	if rec.TotalTokens <= 0 {
		rec.TotalTokens = rec.PromptTokens + rec.CompletionTokens
	}
	if rec.TotalTokens <= 0 && rec.PromptTokens <= 0 && rec.CompletionTokens <= 0 {
		return nil
	}
	provider := strings.TrimSpace(rec.Provider)
	if provider == "" {
		provider = "unknown"
	}
	mdl := strings.TrimSpace(rec.Model)
	if mdl == "" {
		mdl = "unknown"
	}
	scene := strings.TrimSpace(rec.Scene)
	if scene == "" {
		scene = "other"
	}
	day := time.Now().In(shanghaiLoc).Format("2006-01-02")
	est := int64(0)
	if rec.Estimated {
		est = 1
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO llm_usage_daily (
			usage_date, provider, model, scene,
			request_count, prompt_tokens, completion_tokens, total_tokens, estimated_count, updated_at
		) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
		ON CONFLICT(usage_date, provider, model, scene) DO UPDATE SET
			request_count = llm_usage_daily.request_count + 1,
			prompt_tokens = llm_usage_daily.prompt_tokens + excluded.prompt_tokens,
			completion_tokens = llm_usage_daily.completion_tokens + excluded.completion_tokens,
			total_tokens = llm_usage_daily.total_tokens + excluded.total_tokens,
			estimated_count = llm_usage_daily.estimated_count + excluded.estimated_count,
			updated_at = excluded.updated_at
	`, day, provider, mdl, scene, rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens, est, time.Now().Unix())
	return err
}

// GetLLMUsageSummary aggregates today, current month, 7-day trend, and scene/model breakdowns.
func (s *Store) GetLLMUsageSummary(ctx context.Context) (model.LLMUsageSummary, error) {
	nowBJ := time.Now().In(shanghaiLoc)
	today := nowBJ.Format("2006-01-02")
	monthPrefix := nowBJ.Format("2006-01") + "-%"
	start7d := nowBJ.AddDate(0, 0, -6).Format("2006-01-02")

	sum := model.LLMUsageSummary{
		Today:   model.LLMUsageBucket{Key: today, Label: "今日"},
		Month:   model.LLMUsageBucket{Key: nowBJ.Format("2006-01"), Label: "本月"},
		Daily7d: make([]model.LLMUsageBucket, 0, 7),
		ByScene: []model.LLMUsageBucket{},
		ByModel: []model.LLMUsageBucket{},
	}

	_ = s.readDB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(request_count),0), COALESCE(SUM(prompt_tokens),0),
		       COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(estimated_count),0)
		FROM llm_usage_daily WHERE usage_date = ?
	`, today).Scan(
		&sum.Today.RequestCount, &sum.Today.PromptTokens,
		&sum.Today.CompletionTokens, &sum.Today.TotalTokens, &sum.Today.EstimatedCount,
	)

	_ = s.readDB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(request_count),0), COALESCE(SUM(prompt_tokens),0),
		       COALESCE(SUM(completion_tokens),0), COALESCE(SUM(total_tokens),0),
		       COALESCE(SUM(estimated_count),0)
		FROM llm_usage_daily WHERE usage_date LIKE ?
	`, monthPrefix).Scan(
		&sum.Month.RequestCount, &sum.Month.PromptTokens,
		&sum.Month.CompletionTokens, &sum.Month.TotalTokens, &sum.Month.EstimatedCount,
	)

	dayMap := make(map[string]model.LLMUsageBucket, 7)
	if rows, err := s.readDB.QueryContext(ctx, `
		SELECT usage_date, SUM(request_count), SUM(prompt_tokens), SUM(completion_tokens), SUM(total_tokens), SUM(estimated_count)
		FROM llm_usage_daily
		WHERE usage_date >= ?
		GROUP BY usage_date
		ORDER BY usage_date ASC
	`, start7d); err == nil {
		defer rows.Close()
		for rows.Next() {
			var b model.LLMUsageBucket
			if rows.Scan(&b.Key, &b.RequestCount, &b.PromptTokens, &b.CompletionTokens, &b.TotalTokens, &b.EstimatedCount) == nil {
				dayMap[b.Key] = b
			}
		}
	}
	for i := 6; i >= 0; i-- {
		d := nowBJ.AddDate(0, 0, -i)
		k := d.Format("2006-01-02")
		if b, ok := dayMap[k]; ok {
			b.Label = d.Format("01-02")
			sum.Daily7d = append(sum.Daily7d, b)
		} else {
			sum.Daily7d = append(sum.Daily7d, model.LLMUsageBucket{Key: k, Label: d.Format("01-02")})
		}
	}

	if rows, err := s.readDB.QueryContext(ctx, `
		SELECT scene, SUM(request_count), SUM(prompt_tokens), SUM(completion_tokens), SUM(total_tokens), SUM(estimated_count)
		FROM llm_usage_daily
		WHERE usage_date LIKE ?
		GROUP BY scene
		ORDER BY SUM(total_tokens) DESC
	`, monthPrefix); err == nil {
		defer rows.Close()
		for rows.Next() {
			var b model.LLMUsageBucket
			if rows.Scan(&b.Key, &b.RequestCount, &b.PromptTokens, &b.CompletionTokens, &b.TotalTokens, &b.EstimatedCount) == nil {
				b.Label = llmSceneLabel(b.Key)
				sum.ByScene = append(sum.ByScene, b)
			}
		}
	}

	if rows, err := s.readDB.QueryContext(ctx, `
		SELECT model, SUM(request_count), SUM(prompt_tokens), SUM(completion_tokens), SUM(total_tokens), SUM(estimated_count)
		FROM llm_usage_daily
		WHERE usage_date LIKE ?
		GROUP BY model
		ORDER BY SUM(total_tokens) DESC
		LIMIT 10
	`, monthPrefix); err == nil {
		defer rows.Close()
		for rows.Next() {
			var b model.LLMUsageBucket
			if rows.Scan(&b.Key, &b.RequestCount, &b.PromptTokens, &b.CompletionTokens, &b.TotalTokens, &b.EstimatedCount) == nil {
				b.Label = b.Key
				sum.ByModel = append(sum.ByModel, b)
			}
		}
	}

	return sum, nil
}

func llmSceneLabel(scene string) string {
	switch scene {
	case "scoring":
		return "情报自动评分"
	case "ask_event":
		return "AI 深度追问"
	case "ask_history":
		return "历史库研判"
	case "daily_digest":
		return "每日内参生成"
	case "embedding":
		return "语义向量去重"
	case "dedup_judge":
		return "去重灰区裁判"
	default:
		return scene
	}
}

// GetSetting retrieves a JSON or string runtime setting by key.
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.readDB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

// SetSetting persists a runtime setting by key.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO app_settings (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			updated_at = excluded.updated_at
	`, key, value, time.Now().Unix())
	return err
}

// BackupToFile creates a consistent hot snapshot using SQLite VACUUM INTO via a .tmp file and atomic rename.
func (s *Store) BackupToFile(ctx context.Context, destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	tmpPath := destPath + ".tmp"
	_ = os.Remove(tmpPath)

	s.writeMu.Lock()
	escaped := strings.ReplaceAll(tmpPath, "'", "''")
	_, err := s.writeDB.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped))
	s.writeMu.Unlock()
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func limitRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEvent(r rowScanner, hasSnippet bool) (*model.IntelEvent, error) {
	var ev model.IntelEvent
	var entitiesRaw string
	var followUpsRaw string
	var bookmarked int
	var err error
	if hasSnippet {
		err = r.Scan(
			&ev.ID, &ev.EventCode, &ev.SourceName, &ev.Category, &ev.RawTitle, &ev.ZhTitle, &ev.Summary,
			&ev.ImpactAnalysis, &ev.CanonicalURL, &entitiesRaw, &followUpsRaw, &ev.QuoteSnapshot,
			&ev.Score, &ev.Tier, &bookmarked, &ev.UserNote, &ev.PushStatus,
			&ev.VerificationStatus, &ev.VerificationNote, &ev.FeishuMessageID, &ev.PublishedAt, &ev.CreatedAt, &ev.UpdatedAt, &ev.Snippet,
		)
	} else {
		err = r.Scan(
			&ev.ID, &ev.EventCode, &ev.SourceName, &ev.Category, &ev.RawTitle, &ev.ZhTitle, &ev.Summary,
			&ev.ImpactAnalysis, &ev.CanonicalURL, &entitiesRaw, &followUpsRaw, &ev.QuoteSnapshot,
			&ev.Score, &ev.Tier, &bookmarked, &ev.UserNote, &ev.PushStatus,
			&ev.VerificationStatus, &ev.VerificationNote, &ev.FeishuMessageID, &ev.PublishedAt, &ev.CreatedAt, &ev.UpdatedAt,
		)
	}
	if err != nil {
		return nil, err
	}
	ev.IsBookmarked = bookmarked != 0
	_ = json.Unmarshal([]byte(entitiesRaw), &ev.Entities)
	if ev.Entities == nil {
		ev.Entities = []string{}
	}
	_ = json.Unmarshal([]byte(followUpsRaw), &ev.FollowUps)
	return &ev, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
