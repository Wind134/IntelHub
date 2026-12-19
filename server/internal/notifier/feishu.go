package notifier

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/ledger"
	"intel-hub/internal/model"
)

var shanghaiLoc = time.FixedZone("Asia/Shanghai", 8*3600)

// FeishuNotifier sends Interactive Cards via Webhook or Feishu App Bot API.
type FeishuNotifier struct {
	cfg        config.NotifyConfig
	httpClient *http.Client

	mu          sync.Mutex
	tenantToken string
	tokenExp    time.Time
}

func NewFeishuNotifier(cfg config.NotifyConfig) *FeishuNotifier {
	return &FeishuNotifier{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 12 * time.Second},
	}
}

func (f *FeishuNotifier) Enabled() bool {
	return strings.TrimSpace(f.cfg.FeishuWebhook) != "" ||
		(strings.TrimSpace(f.cfg.FeishuAppID) != "" && strings.TrimSpace(f.cfg.FeishuAppSecret) != "" && strings.TrimSpace(f.cfg.FeishuChatID) != "")
}

func (f *FeishuNotifier) SendEventCard(ctx context.Context, ev *model.IntelEvent) (string, error) {
	if !f.Enabled() {
		return "", nil
	}
	card := buildFeishuCard(ev)
	if strings.TrimSpace(f.cfg.FeishuWebhook) != "" {
		return "", f.sendWebhook(ctx, card)
	}
	return f.sendAppMessage(ctx, card)
}

func (f *FeishuNotifier) SendVerificationUpdate(ctx context.Context, ev *model.IntelEvent) error {
	if !f.Enabled() || ev.VerificationNote == "" {
		return nil
	}
	badge := "🔍 多源核验补充"
	if ev.VerificationStatus == "confirmed" {
		badge = "✅ 权威信源已交叉印证"
	}
	verifyCard := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": "blue",
			"title": map[string]any{
				"tag":     "plain_text",
				"content": fmt.Sprintf("%s | %s", badge, ev.EventCode),
			},
		},
		"elements": []any{
			map[string]any{
				"tag":     "markdown",
				"content": fmt.Sprintf("**核验结论**\n%s", ev.VerificationNote),
			},
		},
	}
	return f.deliverFollowupCard(ctx, ev, verifyCard)
}

// SendProgressUpdate notifies Feishu of a high-impact (9-10) substantive update to an existing event.
func (f *FeishuNotifier) SendProgressUpdate(ctx context.Context, ev *model.IntelEvent, updateSummary string) error {
	if !f.Enabled() {
		return nil
	}
	summary := strings.TrimSpace(updateSummary)
	if summary == "" {
		summary = strings.TrimSpace(ev.VerificationNote)
	}
	if summary == "" {
		return nil
	}
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": "red",
			"title": map[string]any{
				"tag":     "plain_text",
				"content": fmt.Sprintf("🔄 重大进展 [%d/10] | %s", ev.Score, ev.ZhTitle),
			},
		},
		"elements": []any{
			map[string]any{
				"tag":     "markdown",
				"content": fmt.Sprintf("**最新进展**\n%s\n\n**事件编号**：`#%s`", summary, ev.EventCode),
			},
		},
	}
	return f.deliverFollowupCard(ctx, ev, card)
}

func (f *FeishuNotifier) deliverFollowupCard(ctx context.Context, ev *model.IntelEvent, card map[string]any) error {
	if strings.TrimSpace(f.cfg.FeishuWebhook) != "" {
		return f.sendWebhook(ctx, card)
	}
	if strings.TrimSpace(ev.FeishuMessageID) != "" {
		if err := f.replyInThread(ctx, ev.FeishuMessageID, card); err == nil {
			return nil
		}
		if err := f.patchAppCard(ctx, ev.FeishuMessageID, buildFeishuCard(ev)); err == nil {
			return nil
		}
	}
	_, err := f.sendAppMessage(ctx, card)
	return err
}

// SendDigestCard pushes the generated daily executive briefing card to Feishu.
func (f *FeishuNotifier) SendDigestCard(ctx context.Context, d model.DailyDigest) error {
	if !f.Enabled() {
		return nil
	}
	elements := buildFeishuMarkdownElements(d.ContentMD, 3400, true)
	elements = append(elements, map[string]any{
		"tag": "note",
		"elements": []any{
			map[string]any{
				"tag":     "plain_text",
				"content": "完整排版可在 Windows / Android 客户端「内参」页随时回看",
			},
		},
	})
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": "indigo",
			"title": map[string]any{
				"tag":     "plain_text",
				"content": fmt.Sprintf("📘 %s · %s (%d条精选)", d.DigestDate, d.Title, d.EventCount),
			},
		},
		"elements": elements,
	}
	if strings.TrimSpace(f.cfg.FeishuWebhook) != "" {
		return f.sendWebhook(ctx, card)
	}
	_, err := f.sendAppMessage(ctx, card)
	return err
}

// SendQuantIntentCard pushes a pending OrderIntent approval reminder card to Feishu.
func (f *FeishuNotifier) SendQuantIntentCard(ctx context.Context, it ledger.OrderIntent) error {
	if !f.Enabled() || strings.TrimSpace(it.IntentID) == "" {
		return nil
	}
	expireStr := "即将过期"
	if it.ExpiresAt > 0 {
		rem := int(it.ExpiresAt - time.Now().Unix())
		if rem <= 0 {
			return nil
		}
		mins := (rem + 59) / 60
		expireStr = fmt.Sprintf("%s 过期（约 %d 分钟有效）", time.Unix(it.ExpiresAt, 0).In(shanghaiLoc).Format("15:04:05"), mins)
	}
	safeSym := sanitizeFeishuMarkdown(it.Symbol)
	safeAcc := sanitizeFeishuMarkdown(it.AccountID)
	priceLine := fmt.Sprintf("**参考价**：%s", formatQuantPrice(it.RefPrice))
	if it.LimitPrice > 0 {
		priceLine = fmt.Sprintf("**参考价 / 限价**：%s / %s", formatQuantPrice(it.RefPrice), formatQuantPrice(it.LimitPrice))
	}
	lines := []string{
		fmt.Sprintf("**标的**：`%s`（%s · %s）", safeSym, it.Market, safeAcc),
		fmt.Sprintf("**方向 / 数量**：**%s** %s", it.Side, formatQuantQty(it.Qty)),
		priceLine,
	}
	if it.StopLoss > 0 {
		lines = append(lines, fmt.Sprintf("**硬止损**：%s", formatQuantPrice(it.StopLoss)))
	}
	if it.RiskPct > 0 {
		lines = append(lines, fmt.Sprintf("**风险占比**：%.2f%%（滑点护栏 %.1f%%）", it.RiskPct, it.MaxSlippagePct))
	}
	lines = append(lines, fmt.Sprintf("**有效期**：%s", expireStr))
	if r := sanitizeFeishuMarkdown(it.Rationale); r != "" {
		lines = append(lines, fmt.Sprintf("**触发理由**：%s", truncateRunes(r, 200)))
	}
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": "orange",
			"title": map[string]any{
				"tag":     "plain_text",
				"content": fmt.Sprintf("⚡ 待审批下单 · %s %s", it.Side, it.Symbol),
			},
		},
		"elements": []any{
			map[string]any{
				"tag":     "markdown",
				"content": strings.Join(lines, "\n"),
			},
			map[string]any{
				"tag": "note",
				"elements": []any{
					map[string]any{
						"tag":     "plain_text",
						"content": fmt.Sprintf("请前往 Windows / Android 客户端及时批准或拒绝 · %s", it.IntentID),
					},
				},
			},
		},
	}
	if strings.TrimSpace(f.cfg.FeishuWebhook) != "" {
		return f.sendWebhook(ctx, card)
	}
	_, err := f.sendAppMessage(ctx, card)
	return err
}

// SendHAAlertCard sends an operational failover/failback alert card to Feishu.
func (f *FeishuNotifier) SendHAAlertCard(ctx context.Context, level, title, bodyMD string) error {
	if !f.Enabled() {
		return nil
	}
	template := "blue"
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "critical", "error":
		template = "red"
	case "warn", "warning":
		template = "orange"
	case "ok", "info", "recovered":
		template = "green"
	}
	elements := buildFeishuMarkdownElements(bodyMD, 3400, false)
	elements = append(elements, map[string]any{
		"tag": "note",
		"elements": []any{
			map[string]any{
				"tag":     "plain_text",
				"content": "Intel-Hub HA Arbiter · " + time.Now().Format("2006-01-02 15:04:05 MST"),
			},
		},
	})
	card := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": template,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": title,
			},
		},
		"elements": elements,
	}
	if strings.TrimSpace(f.cfg.FeishuWebhook) != "" {
		return f.sendWebhook(ctx, card)
	}
	_, err := f.sendAppMessage(ctx, card)
	return err
}

// buildFeishuMarkdownElements converts standard Markdown (including # headings, > blockquotes, and --- rules,
// which Feishu Card v1 markdown tag does not natively render) into crisp Feishu card elements.
func buildFeishuMarkdownElements(md string, maxRunes int, skipTopH1 bool) []any {
	src := strings.ReplaceAll(truncateRunes(strings.TrimSpace(md), maxRunes), "\r\n", "\n")
	lines := strings.Split(src, "\n")

	var elements []any
	var cur []string
	flush := func() {
		block := strings.TrimSpace(strings.Join(cur, "\n"))
		cur = cur[:0]
		if block != "" {
			elements = append(elements, map[string]any{
				"tag":     "markdown",
				"content": block,
			})
		}
	}

	firstNonEmpty := true
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			if len(cur) > 0 && cur[len(cur)-1] != "" {
				cur = append(cur, "")
			}
			continue
		}

		// Horizontal rule -> native Feishu hr divider
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			flush()
			if len(elements) > 0 {
				elements = append(elements, map[string]any{"tag": "hr"})
			}
			firstNonEmpty = false
			continue
		}

		// H1 heading: skip if it duplicates the card header title on the first line
		if strings.HasPrefix(trimmed, "# ") {
			title := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if skipTopH1 && firstNonEmpty {
				firstNonEmpty = false
				continue
			}
			firstNonEmpty = false
			cur = append(cur, fmt.Sprintf("<font color='blue'>**%s**</font>", title))
			continue
		}
		firstNonEmpty = false

		// H2 section heading -> visual divider + bold blue section bar
		if strings.HasPrefix(trimmed, "## ") {
			title := strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
			flush()
			if len(elements) > 0 {
				if last, ok := elements[len(elements)-1].(map[string]any); !ok || last["tag"] != "hr" {
					elements = append(elements, map[string]any{"tag": "hr"})
				}
			}
			cur = append(cur, fmt.Sprintf("<font color='blue'>**▍ %s**</font>", title))
			continue
		}

		// H3 / H4 subheading
		if strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "#### ") {
			title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			cur = append(cur, fmt.Sprintf("**▸ %s**", title))
			continue
		}

		// Blockquote -> clean vertical bar accent supported by Feishu markdown
		if strings.HasPrefix(trimmed, ">") {
			quote := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			if quote != "" {
				cur = append(cur, fmt.Sprintf("<font color='grey'>┃</font> %s", quote))
			}
			continue
		}

		cur = append(cur, rawLine)
	}
	flush()

	if len(elements) == 0 {
		elements = append(elements, map[string]any{"tag": "markdown", "content": truncateRunes(md, maxRunes)})
	}
	return elements
}

func sanitizeFeishuMarkdown(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Neutralize Feishu <at ...> mention injection from untrusted feed content.
	s = strings.ReplaceAll(s, "<at", "&lt;at")
	s = strings.ReplaceAll(s, "<AT", "&lt;AT")
	return s
}

func isSafeHTTPURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
}

func buildFeishuCard(ev *model.IntelEvent) map[string]any {
	template := "orange"
	level := "P1 突发"
	if ev.Score >= 9 {
		template = "red"
		level = "P1 特急"
	}
	pubStr := time.Unix(ev.PublishedAt, 0).In(shanghaiLoc).Format("2006-01-02 15:04 (UTC+8)")
	catLabel := categoryLabel(ev.Category)

	var sections []string
	if imp := sanitizeFeishuMarkdown(ev.ImpactAnalysis); imp != "" {
		sections = append(sections, fmt.Sprintf("**核心影响**\n%s", imp))
	}
	if sum := sanitizeFeishuMarkdown(ev.Summary); sum != "" {
		sections = append(sections, fmt.Sprintf("**事件摘要**\n%s", truncateRunes(sum, 260)))
	}
	if vnote := sanitizeFeishuMarkdown(ev.VerificationNote); vnote != "" {
		vTitle := "**🔍 多源核验补充**"
		if ev.VerificationStatus == "confirmed" {
			vTitle = "**✅ 权威信源已交叉印证**"
		}
		sections = append(sections, fmt.Sprintf("%s\n%s", vTitle, vnote))
	}
	metaLines := []string{
		"**情报元信息**",
		fmt.Sprintf("　• 来源：%s", sanitizeFeishuMarkdown(ev.SourceName)),
		fmt.Sprintf("　• 时间：%s", pubStr),
		fmt.Sprintf("　• 编号：`#%s`", ev.EventCode),
	}
	sections = append(sections, strings.Join(metaLines, "\n"))

	elements := []any{
		map[string]any{"tag": "markdown", "content": strings.Join(sections, "\n\n")},
	}
	if isSafeHTTPURL(ev.CanonicalURL) {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []any{
				map[string]any{
					"tag":  "button",
					"type": "primary",
					"text": map[string]any{"tag": "plain_text", "content": "查看原文"},
					"url":  strings.TrimSpace(ev.CanonicalURL),
				},
			},
		})
	}
	elements = append(elements, map[string]any{
		"tag": "note",
		"elements": []any{
			map[string]any{
				"tag":     "plain_text",
				"content": fmt.Sprintf("可直接回复或 @Hermes 追问 #%s，或在客户端流式深挖", ev.EventCode),
			},
		},
	})

	return map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": template,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": fmt.Sprintf("[%s · %s %d/10] %s", level, catLabel, ev.Score, ev.ZhTitle),
			},
		},
		"elements": elements,
	}
}

func (f *FeishuNotifier) sendWebhook(ctx context.Context, card map[string]any) error {
	payload := map[string]any{
		"msg_type": "interactive",
		"card":     card,
	}
	if f.cfg.FeishuSecret != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		payload["timestamp"] = ts
		payload["sign"] = feishuSign(ts, f.cfg.FeishuSecret)
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.cfg.FeishuWebhook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("feishu webhook http %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		// Some webhook endpoints return an empty body on success.
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil
		}
		return fmt.Errorf("feishu webhook decode: %w", err)
	}
	if parsed.Code != 0 {
		return fmt.Errorf("feishu webhook code %d: %s", parsed.Code, parsed.Msg)
	}
	return nil
}

func (f *FeishuNotifier) sendAppMessage(ctx context.Context, card map[string]any) (string, error) {
	token, err := f.getTenantToken(ctx)
	if err != nil {
		return "", err
	}
	cardJSON, _ := json.Marshal(card)
	body, _ := json.Marshal(map[string]any{
		"receive_id": f.cfg.FeishuChatID,
		"msg_type":   "interactive",
		"content":    string(cardJSON),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=chat_id", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("feishu app im http %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err == nil {
		if parsed.Code != 0 {
			return "", fmt.Errorf("feishu app im code %d: %s", parsed.Code, parsed.Msg)
		}
		return parsed.Data.MessageID, nil
	}
	return "", nil
}

func (f *FeishuNotifier) replyInThread(ctx context.Context, messageID string, card map[string]any) error {
	token, err := f.getTenantToken(ctx)
	if err != nil {
		return err
	}
	cardJSON, _ := json.Marshal(card)
	body, _ := json.Marshal(map[string]any{
		"msg_type":        "interactive",
		"content":         string(cardJSON),
		"reply_in_thread": true,
	})
	endpoint := fmt.Sprintf("https://open.feishu.cn/open-apis/im/v1/messages/%s/reply", messageID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("feishu reply http %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &parsed); err == nil && parsed.Code != 0 {
		return fmt.Errorf("feishu reply code %d: %s", parsed.Code, parsed.Msg)
	}
	return nil
}

func (f *FeishuNotifier) patchAppCard(ctx context.Context, messageID string, card map[string]any) error {
	token, err := f.getTenantToken(ctx)
	if err != nil {
		return err
	}
	cardJSON, _ := json.Marshal(card)
	body, _ := json.Marshal(map[string]any{
		"content": string(cardJSON),
	})
	endpoint := fmt.Sprintf("https://open.feishu.cn/open-apis/im/v1/messages/%s", messageID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("feishu patch http %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &parsed); err == nil && parsed.Code != 0 {
		return fmt.Errorf("feishu patch code %d: %s", parsed.Code, parsed.Msg)
	}
	return nil
}

func (f *FeishuNotifier) getTenantToken(ctx context.Context) (string, error) {
	f.mu.Lock()
	if f.tenantToken != "" && time.Now().Before(f.tokenExp) {
		tok := f.tenantToken
		f.mu.Unlock()
		return tok, nil
	}
	f.mu.Unlock()

	body, _ := json.Marshal(map[string]string{
		"app_id":     f.cfg.FeishuAppID,
		"app_secret": f.cfg.FeishuAppSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://open.feishu.cn/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("feishu token http %d: %s", resp.StatusCode, string(raw))
	}
	var parsed struct {
		Code              int    `json:"code"`
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
		Msg               string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if parsed.Code != 0 || parsed.TenantAccessToken == "" {
		return "", fmt.Errorf("feishu token failed code=%d: %s", parsed.Code, parsed.Msg)
	}
	f.mu.Lock()
	f.tenantToken = parsed.TenantAccessToken
	f.tokenExp = time.Now().Add(time.Duration(parsed.Expire-120) * time.Second)
	f.mu.Unlock()
	return parsed.TenantAccessToken, nil
}

func feishuSign(timestamp, secret string) string {
	strToSign := timestamp + "\n" + secret
	h := hmac.New(sha256.New, []byte(strToSign))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// FormatWeixinLine enforces the <=120-char clickable Markdown link rule from weixin-news-alerts.
func FormatWeixinLine(prefix, title, link string) string {
	link = strings.TrimSpace(link)
	if len(link) > 100 || link == "" {
		return ""
	}
	// Format: "<prefix> [<title>](<link>)"
	overhead := len([]rune(prefix)) + 1 + 4 + len([]rune(link))
	budget := 120 - overhead
	if budget < 4 {
		return fmt.Sprintf("%s [链接](%s)", prefix, link)
	}
	titleRunes := []rune(strings.TrimSpace(title))
	if len(titleRunes) > budget {
		title = string(titleRunes[:budget-3]) + "..."
	}
	return fmt.Sprintf("%s [%s](%s)", prefix, title, link)
}

func categoryLabel(cat string) string {
	switch cat {
	case "finance":
		return "金融"
	case "ai":
		return "AI"
	case "world":
		return "全球"
	default:
		return "大厂"
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
