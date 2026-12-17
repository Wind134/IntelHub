package pipeline

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"
)

var (
	articleFetchClient = newSafeArticleClient()
	reScriptStyle      = regexp.MustCompile(`(?is)<(script|style|noscript|svg|header|footer|nav|aside)[^>]*>.*?</(script|style|noscript|svg|header|footer|nav|aside)>`)
	reArticleTag       = regexp.MustCompile(`(?is)<(article|main)[^>]*>(.*?)</(article|main)>`)
	reParaTag          = regexp.MustCompile(`(?is)<p[^>]*>(.*?)</p>`)
)

func newSafeArticleClient() *http.Client {
	return NewSafeHTTPClient(5 * time.Second)
}

// NewSafeHTTPClient builds an SSRF-safe HTTP client restricted to public unicast IPs and HTTP(S).
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialTimeout := 4 * time.Second
	if timeout < dialTimeout {
		dialTimeout = timeout
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSHandshakeTimeout:   dialTimeout,
			ResponseHeaderTimeout: timeout,
			IdleConnTimeout:       30 * time.Second,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				if port != "80" && port != "443" {
					return nil, fmt.Errorf("blocked non-HTTP(S) port %s", port)
				}
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil || len(ips) == 0 {
					if err != nil {
						return nil, err
					}
					return nil, fmt.Errorf("no ip resolved for %s", host)
				}
				for _, ia := range ips {
					if !isSafePublicIP(ia.IP) {
						return nil, fmt.Errorf("blocked non-public address %s", ia.IP.String())
					}
				}
				var lastErr error
				for _, ia := range ips {
					conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ia.IP.String(), port))
					if derr == nil {
						return conn, nil
					}
					lastErr = derr
				}
				return nil, lastErr
			},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("stopped after 5 redirects")
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("unsupported redirect scheme: %s", scheme)
			}
			return nil
		},
	}
}

var (
	fakeIPPrefix      = netip.MustParsePrefix("198.18.0.0/15")
	blockedIPPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT (RFC 6598)
		netip.MustParsePrefix("192.0.0.0/24"),    // IETF Protocol Assignments
		netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
		netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
		netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
		netip.MustParsePrefix("240.0.0.0/4"),     // Reserved / Class E
		netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known
		netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use
		netip.MustParsePrefix("100::/64"),        // Discard-Only IPv6
		netip.MustParsePrefix("2001::/32"),       // Teredo
		netip.MustParsePrefix("2001:db8::/32"),   // IPv6 Documentation
		netip.MustParsePrefix("2002::/16"),       // 6to4
	}
)

func allowFakeIP() bool {
	v := strings.TrimSpace(os.Getenv("INTEL_ALLOW_FAKE_IP"))
	return v == "1" || strings.EqualFold(v, "true")
}

func isSafePublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	if fakeIPPrefix.Contains(addr) {
		return allowFakeIP()
	}
	for _, pfx := range blockedIPPrefixes {
		if pfx.Contains(addr) {
			return false
		}
	}
	return true
}

// shouldFetchArticleExcerpt triggers only for short RSS/web teasers that have a direct article URL.
func shouldFetchArticleExcerpt(sourceType, rawURL, summary string) bool {
	switch sourceType {
	case "twitter_api", "finnhub_ws", "status_atom", "cisa_kev",
		"nasdaq_halt", "sec_efts_8k", "sec_form4", "hkex_filings", "cninfo_filings",
		"okx_announcements", "polymarket_mover", "hf_models":
		return false
	}
	u := strings.ToLower(strings.TrimSpace(rawURL))
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return false
	}
	if strings.Contains(u, "x.com/") || strings.Contains(u, "twitter.com/") || strings.Contains(u, "t.co/") {
		return false
	}
	return len([]rune(strings.TrimSpace(summary))) < 90
}

// fetchArticleExcerpt performs a fast best-effort HTML paragraph extraction when an RSS feed only supplies a short teaser.
func fetchArticleExcerpt(ctx context.Context, rawURL string, tradZh bool) string {
	return fetchArticleExcerptWithClient(ctx, articleFetchClient, rawURL, tradZh)
}

func fetchArticleExcerptWithClient(ctx context.Context, client *http.Client, rawURL string, tradZh bool) string {
	u := strings.ToLower(strings.TrimSpace(rawURL))
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return ""
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return ""
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") {
		return ""
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil || len(rawBytes) == 0 {
		return ""
	}
	return extractParagraphsFromHTML(string(rawBytes), tradZh)
}

func extractParagraphsFromHTML(htmlStr string, tradZh bool) string {
	cleaned := reScriptStyle.ReplaceAllString(htmlStr, " ")
	scope := cleaned
	if m := reArticleTag.FindStringSubmatch(cleaned); len(m) >= 3 && len(m[2]) > 180 {
		scope = m[2]
	}

	matches := reParaTag.FindAllStringSubmatch(scope, 40)
	if len(matches) == 0 && scope != cleaned {
		matches = reParaTag.FindAllStringSubmatch(cleaned, 40)
	}

	var paras []string
	totalRunes := 0
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		txt := CleanText(m[1], tradZh)
		rLen := len([]rune(txt))
		if rLen < 18 {
			continue
		}
		lower := strings.ToLower(txt)
		if strings.Contains(lower, "cookie") || strings.Contains(lower, "copyright") ||
			strings.Contains(txt, "扫码关注") || strings.Contains(txt, "阅读原文") ||
			strings.Contains(txt, "版权声明") || strings.Contains(txt, "免责声明") {
			continue
		}
		paras = append(paras, txt)
		totalRunes += rLen
		if totalRunes >= 1100 || len(paras) >= 8 {
			break
		}
	}
	if totalRunes < 60 {
		return ""
	}
	return strings.Join(paras, "\n\n")
}
