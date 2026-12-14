package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/dslipak/pdf"

	"intel-hub/internal/model"
)

const (
	maxFullPDFBytes = 10 * 1024 * 1024
	maxPDFPages     = 40
)

func isPDFResponse(contentType, rawURL string, head []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "application/pdf") || strings.Contains(ct, "application/x-pdf") {
		return true
	}
	if len(head) >= 5 && bytes.Equal(head[:5], []byte("%PDF-")) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	if idx := strings.IndexAny(lower, "?#"); idx >= 0 {
		lower = lower[:idx]
	}
	return strings.HasSuffix(lower, ".pdf")
}

// ExtractArticleFromPDF extracts readable UTF-8 text from official PDF filings (e.g. HKEXnews, CNINFO).
// Prefers host pdftotext when available for layout fidelity, with a zero-dependency pure-Go fallback.
func ExtractArticleFromPDF(ctx context.Context, rawBytes []byte, baseURLStr string, tradZh bool) *model.EventArticle {
	now := time.Now().Unix()
	art := &model.EventArticle{
		CanonicalURL: baseURLStr,
		Status:       "failed",
		Language:     "zh",
		FetchedAt:    now,
	}
	if len(rawBytes) < 8 || !bytes.Contains(rawBytes[:minInt(len(rawBytes), 1024)], []byte("%PDF-")) {
		art.ErrorMsg = "PDF 文件头异常，请点击右上角在浏览器中查看"
		return art
	}

	rawText := extractPDFViaPoppler(ctx, rawBytes)
	if len([]rune(strings.TrimSpace(rawText))) < 40 {
		if goText, err := extractPDFPureGo(rawBytes); err == nil && len([]rune(strings.TrimSpace(goText))) > len([]rune(strings.TrimSpace(rawText))) {
			rawText = goText
		}
	}

	md := formatPDFTextToMarkdown(rawText, tradZh)
	plain := stripMarkdownSyntax(md)
	plainRunes := len([]rune(plain))
	if plainRunes < 30 {
		art.ErrorMsg = "该 PDF 可能是扫描图片版或加密文档，未能提取文字，请点击右上角在浏览器中查看"
		return art
	}

	if len([]rune(md)) > maxArticleContentLen {
		r := []rune(md)
		md = strings.TrimSpace(string(r[:maxArticleContentLen])) + "\n\n---\n\n*（PDF 公告较长，已截断尾部，可点击右上角查看完整文件）*"
	}

	art.Status = "ok"
	art.ContentMD = md
	art.CharCount = plainRunes
	art.Language = detectLanguage(plain)
	return art
}

func extractPDFViaPoppler(ctx context.Context, rawBytes []byte) string {
	bin, err := exec.LookPath("pdftotext")
	if err != nil {
		return ""
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, bin, "-enc", "UTF-8", "-nopgbrk", "-", "-")
	cmd.Stdin = bytes.NewReader(rawBytes)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return out.String()
}

func extractPDFPureGo(rawBytes []byte) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pdf parser panic: %v", r)
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(rawBytes), int64(len(rawBytes)))
	if err != nil {
		return "", err
	}
	pages := reader.NumPage()
	if pages > maxPDFPages {
		pages = maxPDFPages
	}
	var sb strings.Builder
	for i := 1; i <= pages; i++ {
		p := reader.Page(i)
		if p.V.IsNull() {
			continue
		}
		rows, rerr := p.GetTextByRow()
		if rerr == nil && len(rows) > 0 {
			for _, row := range rows {
				var line strings.Builder
				for _, word := range row.Content {
					s := word.S
					if s == "" {
						continue
					}
					if line.Len() > 0 && needsSpaceBetween(line.String(), s) {
						line.WriteByte(' ')
					}
					line.WriteString(s)
				}
				if trimmed := strings.TrimSpace(line.String()); trimmed != "" {
					sb.WriteString(trimmed)
					sb.WriteByte('\n')
				}
			}
			sb.WriteByte('\n')
			continue
		}
		if plain, perr := p.GetPlainText(nil); perr == nil && strings.TrimSpace(plain) != "" {
			sb.WriteString(strings.TrimSpace(plain))
			sb.WriteString("\n\n")
		}
	}
	return sb.String(), nil
}

func needsSpaceBetween(left, right string) bool {
	lr := lastRune(left)
	rr := firstRune(right)
	if lr == 0 || rr == 0 {
		return false
	}
	if unicode.IsSpace(lr) || unicode.IsSpace(rr) {
		return false
	}
	return isASCIIWordRune(lr) && isASCIIWordRune(rr)
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func lastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func formatPDFTextToMarkdown(raw string, tradZh bool) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	raw = strings.ReplaceAll(raw, "\f", "\n\n")
	if tradZh {
		raw = TraditionalToSimplified(raw)
	}

	lines := strings.Split(raw, "\n")
	var paras []string
	var cur strings.Builder

	flush := func() {
		s := strings.TrimSpace(cur.String())
		if s != "" {
			paras = append(paras, s)
		}
		cur.Reset()
	}

	for _, line := range lines {
		clean := strings.TrimSpace(horizSpaceRe.ReplaceAllString(line, " "))
		if clean == "" {
			flush()
			continue
		}
		// Drop isolated page-number footer lines like "- 1 -" or "3 / 12"
		if isIsolatedPageNumber(clean) {
			continue
		}
		if cur.Len() > 0 {
			prev := cur.String()
			if shouldStartNewPDFParagraph(prev, clean) {
				flush()
			} else if needsSpaceBetween(prev, clean) {
				cur.WriteByte(' ')
			}
		}
		cur.WriteString(clean)
	}
	flush()
	return strings.TrimSpace(strings.Join(paras, "\n\n"))
}

func isIsolatedPageNumber(s string) bool {
	trimmed := strings.Trim(s, "-–— 　第页/")
	if trimmed == "" || len(trimmed) > 6 {
		return false
	}
	for _, r := range trimmed {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len([]rune(s)) <= 10
}

func shouldStartNewPDFParagraph(prev, next string) bool {
	last := lastRune(prev)
	if last == '。' || last == '！' || last == '？' || last == '；' || last == ':' || last == '：' || last == '.' {
		return true
	}
	for _, prefix := range []string{"一、", "二、", "三、", "四、", "五、", "六、", "1、", "2、", "3、", "4、", "（1）", "（2）", "（3）", "Item ", "ITEM "} {
		if strings.HasPrefix(next, prefix) {
			return true
		}
	}
	return false
}
