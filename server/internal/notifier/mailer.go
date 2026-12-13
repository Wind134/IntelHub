package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"intel-hub/internal/config"
)

// Mailer dispatches short-lived verification codes for password resets and email binding.
type Mailer interface {
	Enabled() bool
	SendCode(ctx context.Context, toEmail, purpose, code string, ttlMinutes int) error
}

// ResendMailer sends transactional emails via Resend's HTTPS API (zero SMTP port requirements).
type ResendMailer struct {
	apiKey     string
	from       string
	endpoint   string
	httpClient *http.Client
}

func NewResendMailer(cfg config.MailConfig) *ResendMailer {
	ep := strings.TrimSpace(cfg.ResendURL)
	if ep == "" {
		ep = "https://api.resend.com/emails"
	}
	from := strings.TrimSpace(cfg.From)
	if from == "" {
		from = "informationHub <noreply@moomootrade.cfd>"
	}
	return &ResendMailer{
		apiKey:     strings.TrimSpace(cfg.ResendAPIKey),
		from:       from,
		endpoint:   ep,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (m *ResendMailer) Enabled() bool {
	return m != nil && m.apiKey != "" && m.from != ""
}

func (m *ResendMailer) SendCode(ctx context.Context, toEmail, purpose, code string, ttlMinutes int) error {
	if !m.Enabled() {
		return fmt.Errorf("邮件服务未配置")
	}
	if ttlMinutes <= 0 {
		ttlMinutes = 10
	}

	var subject, actionLabel string
	switch purpose {
	case "bind_email":
		subject = fmt.Sprintf("[informationHub] 绑定邮箱验证码：%s", code)
		actionLabel = "绑定或更换安全邮箱"
	default:
		subject = fmt.Sprintf("[informationHub] 重置密码验证码：%s", code)
		actionLabel = "重置登录密码"
	}

	textBody := fmt.Sprintf(
		"您好，\n\n您正在 informationHub 进行「%s」操作，本次 6 位验证码为：\n\n    %s\n\n验证码 %d 分钟内有效，请勿向他人泄露。如非本人操作，请忽略此邮件。\n",
		actionLabel, code, ttlMinutes,
	)
	htmlBody := fmt.Sprintf(
		`<div style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'PingFang SC','Microsoft YaHei',sans-serif;max-width:480px;margin:0 auto;padding:24px;color:#1b1b1b;background:#ffffff;border:1px solid #e5e7eb;border-radius:12px;">
  <div style="font-size:15px;font-weight:700;color:#0067c0;margin-bottom:12px;">informationHub</div>
  <p style="font-size:14px;line-height:1.6;margin:0 0 14px;">您正在进行 <strong>%s</strong> 操作，本次验证码为：</p>
  <div style="font-size:28px;font-weight:700;letter-spacing:8px;text-align:center;padding:14px 16px;background:#f0f6fc;color:#004e96;border-radius:10px;margin:0 0 16px;">%s</div>
  <p style="font-size:12.5px;color:#606060;line-height:1.6;margin:0;">验证码 %d 分钟内有效且仅可使用一次。如非本人操作，请直接忽略此邮件。</p>
</div>`,
		actionLabel, code, ttlMinutes,
	)

	payload, err := json.Marshal(map[string]any{
		"from":    m.from,
		"to":      []string{strings.TrimSpace(toEmail)},
		"subject": subject,
		"text":    textBody,
		"html":    htmlBody,
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "informationHub/2.0")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("邮件服务请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("Resend 发信失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
