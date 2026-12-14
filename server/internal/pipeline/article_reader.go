package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"intel-hub/internal/model"
)

const (
	maxFullHTMLBytes     = 2 * 1024 * 1024
	maxArticleImages     = 24
	maxArticleContentLen = 28000
)

var (
	fullArticleClient = NewSafeHTTPClient(20 * time.Second)
	articleSECUAMu    sync.RWMutex
	articleSECUA      = "InformationHubResearch/1.0 (research@informationhub.app)"

	hardWallDomains = []string{
		"wsj.com",
		"ft.com",
		"bloomberg.com",
		"barrons.com",
		"economist.com",
		"x.com",
		"twitter.com",
	}

	reExactBodyAttr = regexp.MustCompile(`(?i)(^|[\s_-])(article__content|article-content|article_content|article-body|article__body|articleBody|articleDetailContent|post-content|post_content|entry-content|rich_media_content|story-body|news-content|detail-content|paragraph)($|[\s])`)
	rePositiveClass = regexp.MustCompile(`(?i)(article|post|entry|story|content|main|body|text|detail|paragraph|rich_media|markdown|prose)`)
	reStrictNoise   = regexp.MustCompile(`(?i)(quickbrief|ai-summary|ai_summary|article-summary|summary-box|brief-entry|article__header|article-header|article-meta|article-info|article__meta|article__comment|comment-list|comment-box|sidebar|side-bar|related-list|related-news|recommend-list|breadcrumb|share-bar|social-share|advert|ad-box|ads-box|banner|popup|modal|cookie|copyright|disclaimer|author-card|subscribe|newsletter|qrcode|qr-code|toolbar|tag-list|pagination|pager)`)
	reNegativeClass = regexp.MustCompile(`(?i)(comment|related|recommend|footer|header|navbar|nav-|menu|share|social|ad-|ads-|tags)`)
	reNoiseImage    = regexp.MustCompile(`(?i)(logo|icon|avatar|emoji|smiley|qrcode|qr_code|erweima|weixin|wechat_qr|badge|pixel|spacer|blank\.gif|1x1|loading\.gif|placeholder|tracker|analytics|doubleclick|googlesyndication|adserver)`)
	reBoilerplate   = regexp.MustCompile(`(?i)(版权声明|免责声明|未经授权禁止转载|扫码关注|长按识别二维码|关注公众号|点击阅读原文|下载.*客户端|本文来自.*不代表.*立场|all rights reserved|subscribe to continue reading|already a subscriber|sign in to continue|enable javascript and cookies)`)
	rePaywallHint   = regexp.MustCompile(`(?i)(subscribe to read|subscribers only|already a subscriber|create a free account to continue|this article is for subscribers|paywall|请登录后查看全文|开通会员阅读全文)`)
)

// SetArticleSECUserAgent sets the institutional User-Agent used when fetching SEC/BLS filings.
func SetArticleSECUserAgent(ua string) {
	if trimmed := strings.TrimSpace(ua); trimmed != "" {
		articleSECUAMu.Lock()
		articleSECUA = trimmed
		articleSECUAMu.Unlock()
	}
}

func isRegulatoryUserAgentHost(hostLower string) bool {
	return hostLower == "sec.gov" || strings.HasSuffix(hostLower, ".sec.gov") ||
		hostLower == "bls.gov" || strings.HasSuffix(hostLower, ".bls.gov")
}

func articleUserAgentForHost(hostLower string) string {
	if isRegulatoryUserAgentHost(hostLower) {
		articleSECUAMu.RLock()
		ua := articleSECUA
		articleSECUAMu.RUnlock()
		return ua
	}
	return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
}

// FetchFullArticle downloads rawURL with SSRF protection and extracts clean GFM Markdown + images.
func FetchFullArticle(ctx context.Context, rawURL string, tradZh bool) *model.EventArticle {
	return FetchFullArticleWithClient(ctx, fullArticleClient, rawURL, tradZh)
}

// FetchFullArticleWithClient allows injecting a test HTTP client while sharing full extraction logic.
func FetchFullArticleWithClient(ctx context.Context, client *http.Client, rawURL string, tradZh bool) *model.EventArticle {
	now := time.Now().Unix()
	trimmed := strings.TrimSpace(rawURL)
	art := &model.EventArticle{
		CanonicalURL: trimmed,
		Status:       "failed",
		Language:     "zh",
		FetchedAt:    now,
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		art.ErrorMsg = "该情报没有可抓取的网页链接"
		return art
	}

	hostLower := strings.ToLower(parsed.Hostname())
	for _, dom := range hardWallDomains {
		if hostLower == dom || strings.HasSuffix(hostLower, "."+dom) {
			art.Status = "paywall"
			art.ErrorMsg = "该站点存在付费墙或登录限制，无法直接提取全文，请点击右上角在浏览器中查看"
			return art
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, trimmed, nil)
	if err != nil {
		art.ErrorMsg = "构建抓取请求失败"
		return art
	}
	req.Header.Set("User-Agent", articleUserAgentForHost(hostLower))
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,application/pdf;q=0.8,*/*;q=0.7")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		art.ErrorMsg = fmt.Sprintf("拉取原文超时或网络受阻：%v", err)
		return art
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusPaymentRequired || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnavailableForLegalReasons {
		art.Status = "paywall"
		art.ErrorMsg = fmt.Sprintf("目标站点返回 HTTP %d（反爬校验或付费墙拦截），请点击右上角在浏览器中查看", resp.StatusCode)
		return art
	}
	if resp.StatusCode >= 300 {
		art.ErrorMsg = fmt.Sprintf("目标站点返回 HTTP %d，暂无法提取原文", resp.StatusCode)
		return art
	}

	finalURL := trimmed
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if isPDFResponse(ct, finalURL, nil) {
		pdfBytes, rerr := io.ReadAll(io.LimitReader(resp.Body, maxFullPDFBytes))
		if rerr != nil || len(pdfBytes) == 0 {
			art.ErrorMsg = "读取 PDF 公告内容为空"
			return art
		}
		return ExtractArticleFromPDF(ctx, pdfBytes, finalURL, tradZh)
	}
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") && !strings.Contains(ct, "text/plain") && !strings.Contains(ct, "application/octet-stream") {
		art.ErrorMsg = "原文链接非网页格式（如压缩包或下载文件），请在浏览器中打开"
		return art
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxFullHTMLBytes))
	if err != nil || len(rawBytes) == 0 {
		art.ErrorMsg = "读取原文页面内容为空"
		return art
	}
	if isPDFResponse(ct, finalURL, rawBytes) {
		return ExtractArticleFromPDF(ctx, rawBytes, finalURL, tradZh)
	}
	return ExtractArticleFromHTML(rawBytes, resp.Header.Get("Content-Type"), finalURL, tradZh)
}

// ExtractArticleFromHTML parses raw HTML (with automatic GBK/UTF-8 charset detection) into clean Markdown + images.
func ExtractArticleFromHTML(rawBytes []byte, contentType, baseURLStr string, tradZh bool) *model.EventArticle {
	now := time.Now().Unix()
	art := &model.EventArticle{
		CanonicalURL: baseURLStr,
		Status:       "failed",
		Language:     "zh",
		FetchedAt:    now,
	}

	baseURL, _ := url.Parse(baseURLStr)

	utf8Reader, err := charset.NewReader(bytes.NewReader(rawBytes), contentType)
	var doc *html.Node
	if err == nil {
		doc, err = html.Parse(utf8Reader)
	} else {
		doc, err = html.Parse(bytes.NewReader(rawBytes))
	}
	if err != nil || doc == nil {
		art.ErrorMsg = "解析网页结构失败"
		return art
	}

	meta := extractPageMeta(doc, baseURL)
	art.Title = CleanText(meta.title, tradZh)
	art.Byline = CleanText(meta.author, tradZh)
	art.SiteName = CleanText(meta.siteName, tradZh)
	art.LeadImage = meta.ogImage

	bestNode, bestScore := pickBestContentNode(doc)
	if baseURL != nil {
		h := strings.ToLower(baseURL.Hostname())
		if h == "sec.gov" || strings.HasSuffix(h, ".sec.gov") {
			if bodyNode := findElementByTag(doc, "body"); bodyNode != nil {
				bestNode = bodyNode
				bestScore = 100
			}
		}
	}

	var md string
	var images []string
	if bestNode != nil && bestScore > 25 {
		conv := &mdConverter{
			baseURL:   baseURL,
			tradZh:    tradZh,
			pageTitle: art.Title,
			seenImgs:  map[string]bool{},
		}
		conv.walk(bestNode, false)
		md = conv.finish()
		images = conv.images
	}

	// Fallback to JSON-LD articleBody if DOM scoring yielded sparse text
	if len([]rune(stripMarkdownSyntax(md))) < 120 && meta.jsonLDBody != "" {
		body := CleanSummaryText(meta.jsonLDBody, tradZh)
		if len([]rune(body)) > len([]rune(stripMarkdownSyntax(md))) {
			md = body
		}
	}

	plain := stripMarkdownSyntax(md)
	plainRunes := len([]rune(plain))
	if plainRunes < 80 {
		bodyText := collectVisibleText(doc, 2500)
		if rePaywallHint.MatchString(bodyText) || strings.Contains(strings.ToLower(bodyText), "cloudflare") {
			art.Status = "paywall"
			art.ErrorMsg = "目标网页需要登录、订阅或人机验证，无法直接提取全文，请点击右上角在浏览器中查看"
			return art
		}
		art.ErrorMsg = "该页面依赖前端动态渲染或正文过短，未能提取出有效全文"
		return art
	}

	// Prepend lead image if article body has no images and og:image is clean
	if len(images) == 0 && art.LeadImage != "" && !isNoiseImageURL(art.LeadImage) {
		images = append(images, art.LeadImage)
		md = fmt.Sprintf("![](%s)\n\n%s", art.LeadImage, md)
	} else if art.LeadImage == "" && len(images) > 0 {
		art.LeadImage = images[0]
	}

	if len([]rune(md)) > maxArticleContentLen {
		r := []rune(md)
		md = strings.TrimSpace(string(r[:maxArticleContentLen])) + "\n\n---\n\n*（正文较长，已截断尾部，可点击右上角查看完整原文）*"
	}

	art.Status = "ok"
	art.ContentMD = md
	art.Images = images
	art.CharCount = plainRunes
	art.Language = detectLanguage(plain)
	return art
}

type pageMeta struct {
	title      string
	author     string
	siteName   string
	ogImage    string
	jsonLDBody string
}

func extractPageMeta(root *html.Node, baseURL *url.URL) pageMeta {
	var m pageMeta
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "title":
				if m.title == "" {
					m.title = strings.TrimSpace(nodeText(n))
				}
			case "meta":
				prop := strings.ToLower(getAttr(n, "property"))
				name := strings.ToLower(getAttr(n, "name"))
				content := strings.TrimSpace(getAttr(n, "content"))
				if content != "" {
					switch {
					case prop == "og:title":
						m.title = content
					case prop == "og:site_name":
						m.siteName = content
					case prop == "og:image" && m.ogImage == "":
						if u := resolveHTTPURL(baseURL, content); u != "" && !isNoiseImageURL(u) {
							m.ogImage = u
						}
					case (name == "author" || prop == "article:author") && m.author == "":
						m.author = content
					}
				}
			case "script":
				if strings.Contains(strings.ToLower(getAttr(n, "type")), "ld+json") && m.jsonLDBody == "" {
					if body := extractJSONLDArticleBody(nodeText(n)); body != "" {
						m.jsonLDBody = body
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return m
}

func extractJSONLDArticleBody(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var obj any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	var find func(any) string
	find = func(v any) string {
		switch x := v.(type) {
		case map[string]any:
			if b, ok := x["articleBody"].(string); ok && len([]rune(strings.TrimSpace(b))) >= 120 {
				return strings.TrimSpace(b)
			}
			if g, ok := x["@graph"]; ok {
				if s := find(g); s != "" {
					return s
				}
			}
		case []any:
			for _, item := range x {
				if s := find(item); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return find(obj)
}

func isSkippableSubtree(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	switch n.Data {
	case "script", "style", "noscript", "iframe", "svg", "canvas", "form", "button", "input", "select", "textarea", "nav", "footer", "aside", "template", "ix:header", "ix:hidden":
		return true
	}
	if strings.EqualFold(getAttr(n, "aria-hidden"), "true") {
		return true
	}
	style := strings.ToLower(strings.ReplaceAll(getAttr(n, "style"), " ", ""))
	if strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden") {
		return true
	}
	idClass := getAttr(n, "id") + " " + getAttr(n, "class")
	if strings.TrimSpace(idClass) != "" {
		if reStrictNoise.MatchString(idClass) {
			return true
		}
		if reNegativeClass.MatchString(idClass) && !rePositiveClass.MatchString(idClass) {
			return true
		}
	}
	return false
}

func findElementByTag(root *html.Node, tag string) *html.Node {
	var found *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, tag) {
			found = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

func isExactBodyNode(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	if strings.EqualFold(getAttr(n, "itemprop"), "articleBody") {
		return true
	}
	idClass := strings.TrimSpace(getAttr(n, "id") + " " + getAttr(n, "class"))
	return idClass != "" && reExactBodyAttr.MatchString(idClass)
}

func pickBestContentNode(root *html.Node) (*html.Node, float64) {
	// Pass 1: prefer explicit semantic article body containers (e.g. .article__content, #paragraph, .entry-content)
	var exactBest *html.Node
	exactScore := -1.0
	var walkExact func(*html.Node)
	walkExact = func(n *html.Node) {
		if isSkippableSubtree(n) {
			return
		}
		if isExactBodyNode(n) {
			sc := scoreCandidateNode(n)
			if sc > exactScore {
				exactScore = sc
				exactBest = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkExact(c)
		}
	}
	walkExact(root)
	if exactBest != nil && exactScore >= 40 {
		return refineInnermostContentNode(exactBest), exactScore
	}

	// Pass 2: generic Readability scoring across structural containers
	var best *html.Node
	bestScore := -1.0

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if isSkippableSubtree(n) {
			return
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "article", "main", "section", "div":
				sc := scoreCandidateNode(n)
				if sc > bestScore {
					bestScore = sc
					best = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if best != nil {
		best = refineInnermostContentNode(best)
	}
	return best, bestScore
}

// refineInnermostContentNode drills into a tighter child container when it already holds >= 75%
// of the parent's paragraph text, stripping sibling headers, AI summaries, and toolbars.
func refineInnermostContentNode(n *html.Node) *html.Node {
	for depth := 0; depth < 6; depth++ {
		parentText := candidateParagraphChars(n)
		if parentText < 120 {
			return n
		}
		var tighter *html.Node
		bestChildText := 0
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode || isSkippableSubtree(ch) {
				continue
			}
			switch ch.Data {
			case "div", "section", "article", "main":
				ct := candidateParagraphChars(ch)
				if ct > bestChildText && float64(ct) >= float64(parentText)*0.75 {
					bestChildText = ct
					tighter = ch
				}
			}
		}
		if tighter == nil {
			return n
		}
		n = tighter
	}
	return n
}

func candidateParagraphChars(n *html.Node) int {
	total := 0
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if isSkippableSubtree(cur) {
			return
		}
		if cur.Type == html.ElementNode && (cur.Data == "p" || cur.Data == "blockquote" || cur.Data == "li") {
			t := strings.TrimSpace(nodeText(cur))
			if r := len([]rune(t)); r >= 18 {
				total += r
			}
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return total
}

func scoreCandidateNode(n *html.Node) float64 {
	var textLen, linkLen, pCount, punctCount int
	var walk func(*html.Node, bool)
	walk = func(cur *html.Node, inLink bool) {
		if isSkippableSubtree(cur) {
			return
		}
		if cur.Type == html.ElementNode {
			if cur.Data == "a" {
				inLink = true
			} else if cur.Data == "p" || cur.Data == "blockquote" {
				t := strings.TrimSpace(nodeText(cur))
				if len([]rune(t)) >= 20 {
					pCount++
				}
			}
		} else if cur.Type == html.TextNode {
			t := strings.TrimSpace(cur.Data)
			if t != "" {
				r := len([]rune(t))
				textLen += r
				if inLink {
					linkLen += r
				}
				for _, ch := range t {
					if ch == '。' || ch == '，' || ch == '.' || ch == ',' || ch == '；' || ch == ';' {
						punctCount++
					}
				}
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inLink)
		}
	}
	walk(n, false)

	if textLen < 80 {
		return 0
	}
	linkDensity := float64(linkLen) / float64(textLen+1)
	if linkDensity > 0.55 {
		return 0
	}

	score := float64(pCount*22+punctCount*4) + float64(min(textLen, 4000))*0.06
	score *= (1.0 - linkDensity*0.85)

	switch n.Data {
	case "article":
		score += 45
	case "main":
		score += 30
	}
	idClass := getAttr(n, "id") + " " + getAttr(n, "class")
	if rePositiveClass.MatchString(idClass) {
		score += 35
	}
	if reNegativeClass.MatchString(idClass) {
		score -= 40
	}
	// Slight penalty for giant wrapper nodes (like outer page body container)
	if textLen > 12000 && n.Data == "div" && !rePositiveClass.MatchString(idClass) {
		score *= 0.65
	}
	return score
}

type mdConverter struct {
	baseURL   *url.URL
	tradZh    bool
	pageTitle string
	buf       strings.Builder
	images    []string
	seenImgs  map[string]bool
}

func (c *mdConverter) ensureBlankLine() {
	s := c.buf.String()
	if s == "" || strings.HasSuffix(s, "\n\n") {
		return
	}
	if strings.HasSuffix(s, "\n") {
		c.buf.WriteByte('\n')
		return
	}
	c.buf.WriteString("\n\n")
}

func (c *mdConverter) addImage(n *html.Node) {
	if len(c.images) >= maxArticleImages {
		return
	}
	if isTinyImage(n) {
		return
	}
	rawSrc := pickBestImageSrc(n)
	resolved := resolveHTTPURL(c.baseURL, rawSrc)
	if resolved == "" || isNoiseImageURL(resolved) || c.seenImgs[resolved] {
		return
	}
	c.seenImgs[resolved] = true
	c.images = append(c.images, resolved)

	alt := CleanText(getAttr(n, "alt"), c.tradZh)
	alt = strings.NewReplacer("[", "", "]", "", "\n", " ", "\r", " ").Replace(alt)
	if len([]rune(alt)) > 48 {
		alt = string([]rune(alt)[:48])
	}
	c.ensureBlankLine()
	c.buf.WriteString(fmt.Sprintf("![%s](%s)\n\n", alt, resolved))
}

func (c *mdConverter) walk(n *html.Node, inPre bool) {
	if isSkippableSubtree(n) {
		return
	}
	if n.Type == html.TextNode {
		txt := n.Data
		if inPre {
			c.buf.WriteString(txt)
			return
		}
		txt = horizSpaceRe.ReplaceAllString(strings.ReplaceAll(strings.ReplaceAll(txt, "\r", " "), "\n", " "), " ")
		if c.tradZh {
			txt = TraditionalToSimplified(txt)
		}
		c.buf.WriteString(txt)
		return
	}
	if n.Type != html.ElementNode {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.walk(ch, inPre)
		}
		return
	}

	switch n.Data {
	case "h1":
		text := CleanText(nodeText(n), c.tradZh)
		// Skip duplicate H1 matching the article title (already rendered by the client header)
		if text != "" && !reBoilerplate.MatchString(text) && !isDuplicateTitleHeading(text, c.pageTitle) {
			c.ensureBlankLine()
			c.buf.WriteString("## " + text + "\n\n")
		}
	case "h2":
		text := CleanText(nodeText(n), c.tradZh)
		if text != "" && !reBoilerplate.MatchString(text) && !isDuplicateTitleHeading(text, c.pageTitle) {
			c.ensureBlankLine()
			c.buf.WriteString("## " + text + "\n\n")
		}
	case "h3", "h4", "h5", "h6":
		text := CleanText(nodeText(n), c.tradZh)
		if text != "" && !reBoilerplate.MatchString(text) {
			c.ensureBlankLine()
			c.buf.WriteString("### " + text + "\n\n")
		}
	case "p":
		plain := CleanText(nodeText(n), c.tradZh)
		hasImg := containsTag(n, "img")
		if plain == "" && !hasImg {
			return
		}
		if plain != "" && reBoilerplate.MatchString(plain) && len([]rune(plain)) < 120 && !hasImg {
			return
		}
		c.ensureBlankLine()
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.walk(ch, false)
		}
		c.ensureBlankLine()
	case "br":
		c.buf.WriteString("  \n")
	case "hr":
		c.ensureBlankLine()
		c.buf.WriteString("---\n\n")
	case "img":
		c.addImage(n)
	case "figure":
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == html.ElementNode && ch.Data == "figcaption" {
				capTxt := CleanText(nodeText(ch), c.tradZh)
				if capTxt != "" && !reBoilerplate.MatchString(capTxt) {
					c.ensureBlankLine()
					c.buf.WriteString("*" + capTxt + "*\n\n")
				}
				continue
			}
			c.walk(ch, false)
		}
	case "blockquote":
		inner := &mdConverter{baseURL: c.baseURL, tradZh: c.tradZh, seenImgs: c.seenImgs}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			inner.walk(ch, false)
		}
		c.images = append(c.images, inner.images...)
		quoted := strings.TrimSpace(inner.finish())
		if quoted != "" {
			c.ensureBlankLine()
			for _, line := range strings.Split(quoted, "\n") {
				c.buf.WriteString("> " + line + "\n")
			}
			c.buf.WriteByte('\n')
		}
	case "ul", "ol":
		c.ensureBlankLine()
		idx := 1
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == html.ElementNode && ch.Data == "li" {
				itemTxt := CleanText(nodeText(ch), c.tradZh)
				if itemTxt == "" || reBoilerplate.MatchString(itemTxt) {
					continue
				}
				if n.Data == "ol" {
					c.buf.WriteString(fmt.Sprintf("%d. %s\n", idx, itemTxt))
					idx++
				} else {
					c.buf.WriteString("- " + itemTxt + "\n")
				}
			}
		}
		c.buf.WriteByte('\n')
	case "pre":
		code := strings.TrimSpace(nodeText(n))
		if code != "" {
			c.ensureBlankLine()
			c.buf.WriteString("```\n" + code + "\n```\n\n")
		}
	case "code":
		if inPre {
			c.buf.WriteString(nodeText(n))
		} else {
			code := strings.TrimSpace(nodeText(n))
			if code != "" && !strings.Contains(code, "`") {
				c.buf.WriteString("`" + code + "`")
			} else {
				c.buf.WriteString(code)
			}
		}
	case "strong", "b":
		txt := CleanText(nodeText(n), c.tradZh)
		if txt != "" {
			c.buf.WriteString("**" + txt + "**")
		}
	case "em", "i":
		txt := CleanText(nodeText(n), c.tradZh)
		if txt != "" {
			c.buf.WriteString("*" + txt + "*")
		}
	case "a":
		if containsTag(n, "img") {
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				c.walk(ch, false)
			}
			return
		}
		txt := CleanText(nodeText(n), c.tradZh)
		href := resolveHTTPURL(c.baseURL, getAttr(n, "href"))
		if txt == "" {
			return
		}
		if href != "" && len([]rune(txt)) <= 80 {
			c.buf.WriteString(fmt.Sprintf("[%s](%s)", strings.NewReplacer("[", "", "]", "").Replace(txt), href))
		} else {
			c.buf.WriteString(txt)
		}
	case "div", "section", "article", "main", "header":
		hasBlockChild := hasDirectBlockChild(n)
		if !hasBlockChild {
			plain := CleanText(nodeText(n), c.tradZh)
			if plain != "" && reBoilerplate.MatchString(plain) && len([]rune(plain)) < 120 {
				return
			}
			if plain != "" || containsTag(n, "img") {
				c.ensureBlankLine()
				for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
					c.walk(ch, false)
				}
				c.ensureBlankLine()
				return
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.walk(ch, false)
		}
	default:
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.walk(ch, inPre)
		}
	}
}

func (c *mdConverter) finish() string {
	lines := strings.Split(c.buf.String(), "\n")
	out := make([]string, 0, len(lines))
	blankCount := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			if len(out) > 0 && blankCount == 0 {
				out = append(out, "")
				blankCount++
			}
			continue
		}
		blankCount = 0
		if !strings.HasPrefix(trimmed, "```") && !strings.HasPrefix(trimmed, ">") && !strings.HasPrefix(trimmed, "-") && !strings.HasPrefix(trimmed, "#") {
			trimmed = strings.TrimLeft(trimmed, " \t")
		}
		out = append(out, trimmed)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func pickBestImageSrc(n *html.Node) string {
	for _, attr := range []string{"data-original", "data-src", "data-actualsrc", "data-lazy-src", "data-url", "data-image", "src"} {
		v := strings.TrimSpace(getAttr(n, attr))
		if v != "" && !strings.HasPrefix(strings.ToLower(v), "data:") {
			return v
		}
	}
	if srcset := strings.TrimSpace(getAttr(n, "srcset")); srcset != "" {
		parts := strings.Split(srcset, ",")
		best := strings.TrimSpace(parts[len(parts)-1])
		if fields := strings.Fields(best); len(fields) > 0 && !strings.HasPrefix(strings.ToLower(fields[0]), "data:") {
			return fields[0]
		}
	}
	return ""
}

func isTinyImage(n *html.Node) bool {
	if w, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(getAttr(n, "width")), "px")); err == nil && w > 0 && w < 80 {
		return true
	}
	if h, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(getAttr(n, "height")), "px")); err == nil && h > 0 && h < 60 {
		return true
	}
	return false
}

func isNoiseImageURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" || strings.HasPrefix(lower, "data:") {
		return true
	}
	if strings.HasSuffix(lower, ".svg") || strings.Contains(lower, ".svg?") || strings.HasSuffix(lower, ".ico") {
		return true
	}
	return reNoiseImage.MatchString(lower)
}

func resolveHTTPURL(base *url.URL, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(strings.ToLower(raw), "javascript:") || strings.HasPrefix(strings.ToLower(raw), "data:") || strings.HasPrefix(raw, "#") {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		scheme := "https"
		if base != nil && base.Scheme != "" {
			scheme = base.Scheme
		}
		raw = scheme + ":" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return u.String()
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if isSkippableSubtree(cur) {
			return
		}
		if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return sb.String()
}

func collectVisibleText(n *html.Node, limit int) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if sb.Len() >= limit || isSkippableSubtree(cur) {
			return
		}
		if cur.Type == html.TextNode {
			t := strings.TrimSpace(cur.Data)
			if t != "" {
				sb.WriteString(t)
				sb.WriteByte(' ')
			}
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return sb.String()
}

func containsTag(n *html.Node, tag string) bool {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type == html.ElementNode {
			if ch.Data == tag {
				return true
			}
			if containsTag(ch, tag) {
				return true
			}
		}
	}
	return false
}

func hasDirectBlockChild(n *html.Node) bool {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type == html.ElementNode {
			switch ch.Data {
			case "p", "div", "section", "article", "h1", "h2", "h3", "h4", "ul", "ol", "blockquote", "pre", "figure":
				return true
			}
		}
	}
	return false
}

var reMDImg = regexp.MustCompile(`!\[[^\]]*\]\([^)]+\)`)
var reMDLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)

// StripArticleMarkdownImages strips Markdown image embeds (useful for LLM prompts & length counts).
func StripArticleMarkdownImages(md string) string {
	return strings.TrimSpace(reMDImg.ReplaceAllString(md, ""))
}

func stripMarkdownSyntax(md string) string {
	s := reMDImg.ReplaceAllString(md, "")
	s = reMDLink.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("#", "", "*", "", "`", "", ">", "").Replace(s)
	return strings.TrimSpace(s)
}

func detectLanguage(text string) string {
	var cjk, latin int
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			cjk++
		} else if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			latin++
		}
	}
	total := cjk + latin
	if total == 0 {
		return "other"
	}
	if float64(cjk)/float64(total) >= 0.20 {
		return "zh"
	}
	if float64(latin)/float64(total) >= 0.50 {
		return "en"
	}
	return "other"
}

func isDuplicateTitleHeading(heading, pageTitle string) bool {
	h := strings.TrimSpace(strings.ToLower(heading))
	t := strings.TrimSpace(strings.ToLower(pageTitle))
	if h == "" || t == "" {
		return false
	}
	return h == t || strings.HasPrefix(t, h) || strings.HasPrefix(h, t)
}
