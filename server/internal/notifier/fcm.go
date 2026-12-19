package notifier

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/model"
)

type serviceAccountKey struct {
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// ErrFCMTokenUnregistered indicates FCM rejected the device token as expired or uninstalled (404 UNREGISTERED).
var ErrFCMTokenUnregistered = errors.New("fcm token unregistered")

func IsUnregisteredFCMError(err error) bool {
	return errors.Is(err, ErrFCMTokenUnregistered)
}

// FCMNotifier sends high-priority Android native wake-up notifications via FCM HTTP v1
// using pure Go stdlib JWT signing (zero heavyweight Google SDK dependencies).
type FCMNotifier struct {
	sa                   *serviceAccountKey
	privKey              *rsa.PrivateKey
	projectID            string
	httpClient           *http.Client
	sendEndpointOverride string

	mu          sync.Mutex
	accessToken string
	tokenExp    time.Time
}

func NewFCMNotifier(serviceAccountPath, projectIDOverride string) (*FCMNotifier, error) {
	if strings.TrimSpace(serviceAccountPath) == "" {
		return &FCMNotifier{}, nil
	}
	raw, err := os.ReadFile(serviceAccountPath)
	if err != nil {
		return nil, err
	}
	var sa serviceAccountKey
	if err := json.Unmarshal(raw, &sa); err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, fmt.Errorf("invalid private_key pem in fcm service account")
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rsaKey, ok := keyAny.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("fcm service account key is not RSA")
	}
	pid := sa.ProjectID
	if projectIDOverride != "" {
		pid = projectIDOverride
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &FCMNotifier{
		sa:         &sa,
		privKey:    rsaKey,
		projectID:  pid,
		httpClient: &http.Client{Timeout: 12 * time.Second},
	}, nil
}

func (f *FCMNotifier) Enabled() bool {
	return f != nil && f.sa != nil && f.privKey != nil && f.projectID != ""
}

func (f *FCMNotifier) ProjectID() string {
	if f == nil {
		return ""
	}
	return f.projectID
}

// SendToDevice dispatches a high-priority Android notification mapped to the right Notification Channel.
func (f *FCMNotifier) SendToDevice(ctx context.Context, device model.ClientDevice, ev *model.IntelEvent) error {
	titlePrefix := "🟠"
	if ev.Score >= 9 {
		titlePrefix = "🔴"
	}
	title := fmt.Sprintf("%s [%d/10 %s] %s", titlePrefix, ev.Score, categoryLabel(ev.Category), ev.ZhTitle)
	return f.sendMessage(ctx, device, ev, title, ev.ImpactAnalysis, "event.created")
}

// SendMajorUpdateToDevice dispatches a high-priority Android alert for a major (9-10) progress update.
func (f *FCMNotifier) SendMajorUpdateToDevice(ctx context.Context, device model.ClientDevice, ev *model.IntelEvent, updateSummary string) error {
	bodyText := strings.TrimSpace(updateSummary)
	if bodyText == "" {
		bodyText = ev.ImpactAnalysis
	}
	title := fmt.Sprintf("🔄 【重大进展】%s", ev.ZhTitle)
	return f.sendMessage(ctx, device, ev, title, bodyText, "event.major_update")
}

func (f *FCMNotifier) sendMessage(ctx context.Context, device model.ClientDevice, ev *model.IntelEvent, title, bodyText, eventType string) error {
	if !f.Enabled() || device.FCMToken == "" {
		return nil
	}

	channelID := "intel_high"
	if ev.Score >= 9 || eventType == "event.major_update" {
		channelID = "intel_critical"
	}

	payload := map[string]any{
		"message": map[string]any{
			"token": device.FCMToken,
			"notification": map[string]any{
				"title": title,
				"body":  bodyText,
			},
			"data": map[string]string{
				"event_type": eventType,
				"event_code": ev.EventCode,
				"event_id":   fmt.Sprintf("%d", ev.ID),
				"category":   ev.Category,
				"score":      fmt.Sprintf("%d", ev.Score),
				"url":        ev.CanonicalURL,
			},
			"android": map[string]any{
				"priority":       "HIGH",
				"ttl":            "3600s",
				"direct_boot_ok": true,
				"notification": map[string]any{
					"channel_id":              channelID,
					"tag":                     ev.EventCode,
					"icon":                    "ic_stat_intel",
					"color":                   "#0066FF",
					"notification_priority":   "PRIORITY_MAX",
					"default_sound":           true,
					"default_vibrate_timings": true,
				},
			},
		},
	}

	return f.sendPayload(ctx, payload)
}

// SendQuantIntentToDevice dispatches a high-priority Android notification for a pending OrderIntent.
func (f *FCMNotifier) SendQuantIntentToDevice(ctx context.Context, device model.ClientDevice, it ledger.OrderIntent) error {
	if !f.Enabled() || device.FCMToken == "" || strings.TrimSpace(it.IntentID) == "" {
		return nil
	}
	ttlSec := 300
	if it.ExpiresAt > 0 {
		rem := int(it.ExpiresAt - time.Now().Unix())
		if rem <= 0 {
			return nil
		}
		if rem < ttlSec {
			ttlSec = rem
		}
		if ttlSec < 30 {
			ttlSec = 30
		}
	}
	title := fmt.Sprintf("⚡ 待审批下单 · %s %s", it.Side, it.Symbol)
	bodyText := formatQuantIntentBody(it, ttlSec)
	tag := "quant:" + it.IntentID
	payload := map[string]any{
		"message": map[string]any{
			"token": device.FCMToken,
			"notification": map[string]any{
				"title": title,
				"body":  bodyText,
			},
			"data": map[string]string{
				"event_type":      "quant.intent",
				"quant_intent_id": it.IntentID,
				"symbol":          it.Symbol,
				"market":          string(it.Market),
				"side":            it.Side,
			},
			"android": map[string]any{
				"priority":       "HIGH",
				"ttl":            fmt.Sprintf("%ds", ttlSec),
				"direct_boot_ok": true,
				"notification": map[string]any{
					"channel_id":              "intel_critical",
					"tag":                     tag,
					"icon":                    "ic_stat_intel",
					"color":                   "#0066FF",
					"notification_priority":   "PRIORITY_MAX",
					"default_sound":           true,
					"default_vibrate_timings": true,
				},
			},
		},
	}
	return f.sendPayload(ctx, payload)
}

func formatQuantPrice(p float64) string {
	if p == 0 {
		return "0.00"
	}
	abs := p
	if abs < 0 {
		abs = -abs
	}
	switch {
	case abs < 0.01:
		return strconv.FormatFloat(p, 'f', 6, 64)
	case abs < 1:
		return strconv.FormatFloat(p, 'f', 4, 64)
	default:
		return fmt.Sprintf("%.2f", p)
	}
}

func formatQuantQty(q float64) string {
	return strconv.FormatFloat(q, 'f', -1, 64)
}

func formatQuantIntentBody(it ledger.OrderIntent, ttlSec int) string {
	parts := []string{
		fmt.Sprintf("数量 %s · 参考价 %s", formatQuantQty(it.Qty), formatQuantPrice(it.RefPrice)),
	}
	if it.StopLoss > 0 {
		parts = append(parts, fmt.Sprintf("止损 %s", formatQuantPrice(it.StopLoss)))
	}
	mins := (ttlSec + 59) / 60
	if mins < 1 {
		mins = 1
	}
	parts = append(parts, fmt.Sprintf("%d分钟内有效", mins))
	body := strings.Join(parts, " · ")
	if r := strings.TrimSpace(it.Rationale); r != "" {
		body += " | " + truncateRunes(r, 80)
	}
	return body
}

func (f *FCMNotifier) sendPayload(ctx context.Context, payload map[string]any) error {
	tok, err := f.getAccessToken(ctx)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(payload)
	endpoint := f.sendEndpointOverride
	if endpoint == "" {
		endpoint = fmt.Sprintf("https://fcm.googleapis.com/v1/projects/%s/messages:send", f.projectID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		bodyStr := strings.TrimSpace(string(raw))
		if resp.StatusCode == http.StatusNotFound ||
			strings.Contains(bodyStr, `"UNREGISTERED"`) ||
			strings.Contains(bodyStr, `"NotRegistered"`) {
			return fmt.Errorf("%w (http %d): %s", ErrFCMTokenUnregistered, resp.StatusCode, bodyStr)
		}
		return fmt.Errorf("fcm http %d: %s", resp.StatusCode, bodyStr)
	}
	return nil
}

func (f *FCMNotifier) getAccessToken(ctx context.Context) (string, error) {
	f.mu.Lock()
	if f.accessToken != "" && time.Now().Before(f.tokenExp) {
		tok := f.accessToken
		f.mu.Unlock()
		return tok, nil
	}
	f.mu.Unlock()

	now := time.Now().Unix()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claimsJSON, _ := json.Marshal(map[string]any{
		"iss":   f.sa.ClientEmail,
		"scope": "https://www.googleapis.com/auth/firebase.messaging",
		"aud":   f.sa.TokenURI,
		"iat":   now,
		"exp":   now + 3600,
	})
	claims := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signingInput := header + "." + claims
	hashed := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.privKey, crypto.SHA256, hashed[:])
	if err != nil {
		return "", err
	}
	assertion := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)

	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.sa.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("google oauth token status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil {
		return "", err
	}
	if tokResp.AccessToken == "" {
		return "", fmt.Errorf("empty oauth access token from google")
	}

	f.mu.Lock()
	f.accessToken = tokResp.AccessToken
	f.tokenExp = time.Now().Add(time.Duration(tokResp.ExpiresIn-120) * time.Second)
	f.mu.Unlock()
	return tokResp.AccessToken, nil
}
