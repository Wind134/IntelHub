package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"intel-hub/internal/model"
	"intel-hub/internal/pipeline"
	"intel-hub/internal/scorer"
)

const (
	articleImageProxyTTL  = 24 * time.Hour
	articleImageMaxBytes  = 5 * 1024 * 1024
	articleRetryCooldown  = 10 * time.Minute
	articleCachePruneAge  = 14 * 24 * time.Hour
	imageSignSettingKey   = "article_image_hmac_key"
)

var reMDImgLink = regexp.MustCompile(`(!\[[^\]]*\]\()([^)\s]+)(\))`)

type articleFetchCall struct {
	done chan struct{}
	art  *model.EventArticle
}

func (s *Server) initArticleImageSignKey() []byte {
	if s.store != nil {
		if saved, err := s.store.GetSetting(context.Background(), imageSignSettingKey); err == nil && len(saved) >= 32 {
			if raw, derr := hex.DecodeString(strings.TrimSpace(saved)); derr == nil && len(raw) >= 16 {
				return raw
			}
		}
		if !s.store.IsReadOnly() {
			key := make([]byte, 32)
			if _, err := rand.Read(key); err == nil {
				_ = s.store.SetSetting(context.Background(), imageSignSettingKey, hex.EncodeToString(key))
				return key
			}
		}
	}
	// Ephemeral CSPRNG key when DB is read-only/unavailable and no persisted key exists.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("failed to generate ephemeral article image sign key: " + err.Error())
	}
	return key
}

func (s *Server) signArticleImage(imgURL, referer string, exp int64) string {
	if strings.ContainsRune(imgURL, 0) || strings.ContainsRune(referer, 0) {
		return ""
	}
	mac := hmac.New(sha256.New, s.imageSignKey)
	mac.Write([]byte(imgURL))
	mac.Write([]byte{0})
	mac.Write([]byte(referer))
	mac.Write([]byte{0})
	mac.Write([]byte(strconv.FormatInt(exp, 10)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) buildSignedImageProxyPath(imgURL, articleURL string) string {
	imgURL = strings.TrimSpace(imgURL)
	if imgURL == "" || strings.HasPrefix(imgURL, "/api/v1/article-image") || strings.ContainsRune(imgURL, 0) {
		return imgURL
	}
	ref := extractRefererOrigin(articleURL)
	if strings.ContainsRune(ref, 0) {
		ref = ""
	}
	exp := time.Now().Add(articleImageProxyTTL).Unix()
	sig := s.signArticleImage(imgURL, ref, exp)
	if sig == "" {
		return imgURL
	}
	q := url.Values{}
	q.Set("url", imgURL)
	if ref != "" {
		q.Set("ref", ref)
	}
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", sig)
	return "/api/v1/article-image?" + q.Encode()
}

func isSelfContainedOfficialSource(sourceName, canonicalURL string) bool {
	s := strings.ToLower(strings.TrimSpace(sourceName))
	u := strings.ToLower(strings.TrimSpace(canonicalURL))
	return strings.HasSuffix(s, "-status") ||
		s == "cisa-kev" ||
		s == "finnhub_ws" ||
		strings.Contains(s, "nasdaq") ||
		strings.Contains(s, "polymarket") ||
		strings.Contains(s, "huggingface") ||
		strings.Contains(u, "nvd.nist.gov/vuln/detail/") ||
		strings.Contains(u, "nasdaqtrader.com/") ||
		strings.Contains(u, "polymarket.com/")
}

func containsCJKRunes(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) {
			return true
		}
	}
	return false
}

func extractRefererOrigin(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/"
}

func (s *Server) rewriteArticleForClient(src *model.EventArticle) *model.EventArticle {
	if src == nil {
		return nil
	}
	cp := *src
	rewriteMD := func(md string) string {
		if md == "" {
			return ""
		}
		return reMDImgLink.ReplaceAllStringFunc(md, func(m string) string {
			sub := reMDImgLink.FindStringSubmatch(m)
			if len(sub) != 4 {
				return m
			}
			imgURL := strings.TrimSpace(sub[2])
			if !strings.HasPrefix(strings.ToLower(imgURL), "http://") && !strings.HasPrefix(strings.ToLower(imgURL), "https://") {
				return m
			}
			return sub[1] + s.buildSignedImageProxyPath(imgURL, src.CanonicalURL) + sub[3]
		})
	}
	cp.ContentMD = rewriteMD(src.ContentMD)
	cp.TranslatedMD = rewriteMD(src.TranslatedMD)
	if src.LeadImage != "" {
		cp.LeadImage = s.buildSignedImageProxyPath(src.LeadImage, src.CanonicalURL)
	}
	if len(src.Images) > 0 {
		cp.Images = make([]string, len(src.Images))
		for i, u := range src.Images {
			cp.Images[i] = s.buildSignedImageProxyPath(u, src.CanonicalURL)
		}
	}
	return &cp
}

func (s *Server) loadOrFetchEventArticle(ctx context.Context, ev *model.IntelEvent, forceRefresh bool) *model.EventArticle {
	if !forceRefresh {
		if cached, err := s.store.GetEventArticle(ctx, ev.ID); err == nil && cached != nil {
			if cached.Status == "ok" && cached.ContentMD != "" {
				return cached
			}
			if time.Since(time.Unix(cached.FetchedAt, 0)) < articleRetryCooldown {
				return cached
			}
		}
	}

	// Singleflight deduplication per event ID
	s.articleFetchMu.Lock()
	if inFlight, ok := s.articleFetchWait[ev.ID]; ok {
		s.articleFetchMu.Unlock()
		select {
		case <-inFlight.done:
			return inFlight.art
		case <-ctx.Done():
			return &model.EventArticle{
				EventID:      ev.ID,
				EventCode:    ev.EventCode,
				CanonicalURL: ev.CanonicalURL,
				Status:       "failed",
				Language:     "zh",
				ErrorMsg:     "请求已取消",
				FetchedAt:    time.Now().Unix(),
			}
		}
	}
	call := &articleFetchCall{done: make(chan struct{})}
	s.articleFetchWait[ev.ID] = call
	s.articleFetchMu.Unlock()

	defer func() {
		s.articleFetchMu.Lock()
		delete(s.articleFetchWait, ev.ID)
		s.articleFetchMu.Unlock()
		close(call.done)
	}()

	tradZh := strings.Contains(strings.ToLower(ev.CanonicalURL), "hkexnews.hk")
	art := pipeline.FetchFullArticle(ctx, ev.CanonicalURL, tradZh)
	if art.Status != "ok" && isSelfContainedOfficialSource(ev.SourceName, ev.CanonicalURL) {
		if summary := strings.TrimSpace(ev.Summary); len([]rune(summary)) >= 40 {
			art.Status = "ok"
			art.ContentMD = summary + "\n\n---\n\n*（该一手源由官方接口直发，上方已包含完整公告内容；如需原始页面可点击右上角打开）*"
			art.CharCount = len([]rune(summary))
			art.ErrorMsg = ""
			if containsCJKRunes(summary) {
				art.Language = "zh"
			} else {
				art.Language = "en"
			}
		}
	}
	art.EventID = ev.ID
	art.EventCode = ev.EventCode
	if art.Title == "" {
		art.Title = ev.ZhTitle
	}
	if art.SiteName == "" {
		art.SiteName = ev.SourceName
	}
	art.Cached = false

	// Preserve existing translation if we refreshed and content didn't change meaningfully
	if prev, err := s.store.GetEventArticle(ctx, ev.ID); err == nil && prev != nil && prev.TranslatedMD != "" && art.Status == "ok" && prev.ContentMD == art.ContentMD {
		art.TranslatedMD = prev.TranslatedMD
		art.TranslatedAt = prev.TranslatedAt
	}

	_ = s.store.UpsertEventArticle(context.Background(), art)
	call.art = art
	return art
}

func (s *Server) handleGetEventArticle(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	ev, err := s.store.GetEventByCode(r.Context(), code)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "event not found"})
		return
	}
	forceRefresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	art := s.loadOrFetchEventArticle(r.Context(), ev, forceRefresh)
	writeJSON(w, http.StatusOK, s.rewriteArticleForClient(art))
}

func (s *Server) handleTranslateEventArticle(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	ev, err := s.store.GetEventByCode(r.Context(), code)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "event not found"})
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	art := s.loadOrFetchEventArticle(r.Context(), ev, false)
	if art.Status != "ok" || strings.TrimSpace(art.ContentMD) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"error": art.ErrorMsg,
		})
		return
	}
	if !req.Force && strings.TrimSpace(art.TranslatedMD) != "" {
		art.Cached = true
		writeJSON(w, http.StatusOK, s.rewriteArticleForClient(art))
		return
	}

	tctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	translated, _, err := s.scorer.TranslateArticleToZh(tctx, art.Title, art.ContentMD)
	if err != nil {
		if errors.Is(err, scorer.ErrBudgetExceeded) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{
				"error": "本月 API 预算已达上限，全文翻译已触发熔断保护",
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": fmt.Sprintf("全文翻译失败：%v", err),
		})
		return
	}

	art.TranslatedMD = translated
	art.TranslatedAt = time.Now().Unix()
	art.Cached = false
	_ = s.store.SaveArticleTranslation(context.Background(), ev.ID, translated)

	writeJSON(w, http.StatusOK, s.rewriteArticleForClient(art))
}

// sniffAllowedImageMIME verifies actual payload bytes against an explicit safe raster image allowlist.
func sniffAllowedImageMIME(data []byte) (string, bool) {
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	switch detected {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return detected, true
	}
	// ISO BMFF AVIF detection (http.DetectContentType returns application/octet-stream for AVIF).
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		major := string(data[8:12])
		if major == "avif" || major == "avis" {
			return "image/avif", true
		}
		boxLen := int(data[0])<<24 | int(data[1])<<16 | int(data[2])<<8 | int(data[3])
		if boxLen > len(data) {
			boxLen = len(data)
		}
		if boxLen > 64 {
			boxLen = 64
		}
		for off := 16; off+4 <= boxLen; off += 4 {
			brand := string(data[off : off+4])
			if brand == "avif" || brand == "avis" {
				return "image/avif", true
			}
		}
	}
	return "", false
}

// handleArticleImageProxy proxies HMAC-signed article images with SSRF checks, Referer injection,
// magic-byte MIME allowlist, concurrency cap, and 5MB cap so clients never hit 403 hotlink blocks.
func (s *Server) handleArticleImageProxy(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawImgURL := strings.TrimSpace(q.Get("url"))
	ref := strings.TrimSpace(q.Get("ref"))
	expStr := strings.TrimSpace(q.Get("exp"))
	sig := strings.TrimSpace(q.Get("sig"))

	exp, err := strconv.ParseInt(expStr, 10, 64)
	if rawImgURL == "" || err != nil || sig == "" || time.Now().Unix() > exp ||
		strings.ContainsRune(rawImgURL, 0) || strings.ContainsRune(ref, 0) {
		http.Error(w, "invalid or expired image signature", http.StatusForbidden)
		return
	}
	expected := s.signArticleImage(rawImgURL, ref, exp)
	if expected == "" || !hmac.Equal([]byte(sig), []byte(expected)) {
		http.Error(w, "invalid image signature", http.StatusForbidden)
		return
	}

	u, err := url.Parse(rawImgURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		http.Error(w, "invalid image url", http.StatusBadRequest)
		return
	}

	if s.imageProxySem != nil {
		waitTimer := time.NewTimer(3 * time.Second)
		select {
		case s.imageProxySem <- struct{}{}:
			waitTimer.Stop()
			defer func() { <-s.imageProxySem }()
		case <-r.Context().Done():
			waitTimer.Stop()
			http.Error(w, "request canceled", http.StatusRequestTimeout)
			return
		case <-waitTimer.C:
			http.Error(w, "image proxy busy", http.StatusServiceUnavailable)
			return
		}
	}

	reqCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawImgURL, nil)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
	if ref != "" {
		req.Header.Set("Referer", ref)
	}

	resp, err := s.imageProxyClient.Do(req)
	if err != nil {
		http.Error(w, "upstream image fetch failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		http.Error(w, "upstream image unavailable", http.StatusBadGateway)
		return
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, articleImageMaxBytes+1))
	if err != nil || len(data) == 0 {
		http.Error(w, "empty image", http.StatusBadGateway)
		return
	}
	if len(data) > articleImageMaxBytes {
		http.Error(w, "image too large", http.StatusRequestEntityTooLarge)
		return
	}

	ct, ok := sniffAllowedImageMIME(data)
	if !ok {
		http.Error(w, "unsupported image type", http.StatusUnsupportedMediaType)
		return
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
