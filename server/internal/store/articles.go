package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"intel-hub/internal/model"
)

// GetEventArticle loads a cached full-text article for the given event ID, returning (nil, nil) if absent.
func (s *Store) GetEventArticle(ctx context.Context, eventID int64) (*model.EventArticle, error) {
	if s == nil || s.readDB == nil || eventID <= 0 {
		return nil, nil
	}
	var (
		art        model.EventArticle
		imagesJSON string
	)
	err := s.readDB.QueryRowContext(ctx, `
		SELECT event_id, event_code, canonical_url, status, title, byline, site_name,
		       lead_image, language, content_md, translated_md, images_json, char_count,
		       error_msg, fetched_at, translated_at
		FROM event_articles
		WHERE event_id = ? LIMIT 1
	`, eventID).Scan(
		&art.EventID, &art.EventCode, &art.CanonicalURL, &art.Status, &art.Title,
		&art.Byline, &art.SiteName, &art.LeadImage, &art.Language, &art.ContentMD,
		&art.TranslatedMD, &imagesJSON, &art.CharCount, &art.ErrorMsg,
		&art.FetchedAt, &art.TranslatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(imagesJSON), &art.Images)
	art.Cached = true
	return &art, nil
}

// UpsertEventArticle persists an extracted article into the cache table. No-op on read-only standbys.
func (s *Store) UpsertEventArticle(ctx context.Context, art *model.EventArticle) error {
	if s == nil || s.writeDB == nil || art == nil || art.EventID <= 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	imgs := art.Images
	if imgs == nil {
		imgs = []string{}
	}
	imagesRaw, _ := json.Marshal(imgs)
	if art.FetchedAt == 0 {
		art.FetchedAt = time.Now().Unix()
	}

	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO event_articles (
			event_id, event_code, canonical_url, status, title, byline, site_name,
			lead_image, language, content_md, translated_md, images_json, char_count,
			error_msg, fetched_at, translated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(event_id) DO UPDATE SET
			event_code = excluded.event_code,
			canonical_url = excluded.canonical_url,
			status = excluded.status,
			title = excluded.title,
			byline = excluded.byline,
			site_name = excluded.site_name,
			lead_image = excluded.lead_image,
			language = excluded.language,
			content_md = excluded.content_md,
			translated_md = CASE WHEN excluded.translated_md != '' THEN excluded.translated_md ELSE event_articles.translated_md END,
			images_json = excluded.images_json,
			char_count = excluded.char_count,
			error_msg = excluded.error_msg,
			fetched_at = excluded.fetched_at,
			translated_at = CASE WHEN excluded.translated_at > 0 THEN excluded.translated_at ELSE event_articles.translated_at END
	`, art.EventID, art.EventCode, art.CanonicalURL, art.Status, art.Title, art.Byline,
		art.SiteName, art.LeadImage, art.Language, art.ContentMD, art.TranslatedMD,
		string(imagesRaw), art.CharCount, art.ErrorMsg, art.FetchedAt, art.TranslatedAt)
	return err
}

// SaveArticleTranslation updates the cached Chinese translation for an extracted article.
func (s *Store) SaveArticleTranslation(ctx context.Context, eventID int64, translatedMD string) error {
	if s == nil || s.writeDB == nil || eventID <= 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	now := time.Now().Unix()
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE event_articles
		SET translated_md = ?, translated_at = ?
		WHERE event_id = ?
	`, translatedMD, now, eventID)
	return err
}

// PruneOldArticles removes cached full-text articles older than maxAge to keep SQLite compact.
func (s *Store) PruneOldArticles(ctx context.Context, maxAge time.Duration) (int64, error) {
	if s == nil || s.writeDB == nil || maxAge <= 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	cutoff := time.Now().Add(-maxAge).Unix()
	res, err := s.writeDB.ExecContext(ctx, `DELETE FROM event_articles WHERE fetched_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
