package pipeline

import (
	"context"
	"strings"
	"testing"
)

func TestExtractArticleFromHTMLChineseWithLazyImages(t *testing.T) {
	sample := `<!doctype html>
<html>
<head>
  <meta property="og:title" content="华为昇腾发布 2026 新一代推理架构" />
  <meta property="og:site_name" content="测试科技网" />
  <meta name="author" content="张研" />
</head>
<body>
  <nav><a href="/">首页</a><a href="/tech">科技</a><a href="/ai">AI</a></nav>
  <div class="sidebar">相关推荐广告链接</div>
  <article class="article-content">
    <h2>核心架构突破</h2>
    <p>根据官方发布的技术白皮书，新一代推理引擎通过算子融合与显存压缩技术，将千亿参数模型吞吐提升 42.5%，同时显著降低单位推理能耗。</p>
    <figure>
      <img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" data-original="//img.example.com/2026/arch.jpg" alt="新架构示意图" />
      <figcaption>图1：超节点互联架构</figcaption>
    </figure>
    <blockquote>业内分析师指出，这标志着国产算力生态进入规模化商用阶段。</blockquote>
    <p>此外，开发工具链已全面开源，支持主流大模型框架无缝迁移，首批合作云厂商将在下季度上线生产集群。</p>
    <img src="https://img.example.com/static/qrcode_follow.png" alt="扫码关注" />
    <img src="https://img.example.com/pixel.gif" width="1" height="1" />
    <p>版权声明：未经授权禁止转载。</p>
  </article>
  <footer>All rights reserved</footer>
</body>
</html>`

	art := ExtractArticleFromHTML([]byte(sample), "text/html; charset=utf-8", "https://news.example.com/p/123", false)
	if art.Status != "ok" {
		t.Fatalf("expected status ok, got %s (%s)", art.Status, art.ErrorMsg)
	}
	if art.Language != "zh" {
		t.Fatalf("expected language zh, got %s", art.Language)
	}
	if art.Byline != "张研" || art.SiteName != "测试科技网" {
		t.Fatalf("unexpected meta: byline=%q site=%q", art.Byline, art.SiteName)
	}
	if len(art.Images) != 1 || art.Images[0] != "https://img.example.com/2026/arch.jpg" {
		t.Fatalf("expected 1 cleaned lazy image, got %#v", art.Images)
	}
	if !strings.Contains(art.ContentMD, "## 核心架构突破") {
		t.Fatalf("expected markdown heading, got:\n%s", art.ContentMD)
	}
	if !strings.Contains(art.ContentMD, "![新架构示意图](https://img.example.com/2026/arch.jpg)") {
		t.Fatalf("expected markdown image embed, got:\n%s", art.ContentMD)
	}
	if strings.Contains(art.ContentMD, "版权声明") || strings.Contains(art.ContentMD, "qrcode") {
		t.Fatalf("boilerplate or noise image leaked:\n%s", art.ContentMD)
	}
}

func TestExtractArticleFromHTMLEnglishAndPaywallDomain(t *testing.T) {
	enHTML := `<html><head><meta property="og:image" content="https://cdn.example.org/hero.webp" /></head>
	<body><main>
	  <p>Global semiconductor equipment spending is forecast to climb sharply in 2026 as hyperscalers accelerate AI cluster buildouts across North America and Asia.</p>
	  <p>Industry executives noted that advanced packaging capacity remains the tightest bottleneck across the entire high-bandwidth memory supply chain.</p>
	</main></body></html>`

	art := ExtractArticleFromHTML([]byte(enHTML), "text/html", "https://example.org/story/1", false)
	if art.Status != "ok" || art.Language != "en" {
		t.Fatalf("expected ok/en, got %s/%s (%s)", art.Status, art.Language, art.ErrorMsg)
	}
	if art.LeadImage != "https://cdn.example.org/hero.webp" || len(art.Images) != 1 {
		t.Fatalf("expected og:image lead fallback, got lead=%q imgs=%#v", art.LeadImage, art.Images)
	}

	wall := FetchFullArticle(context.Background(), "https://www.wsj.com/articles/test-paywall", false)
	if wall.Status != "paywall" {
		t.Fatalf("expected paywall status for wsj.com, got %s", wall.Status)
	}
}

func TestExtractArticleSkipsSiteQuickBriefAndDrillsIntoArticleContent(t *testing.T) {
	huxiuHTML := `<!doctype html>
<html>
<head><meta property="og:title" content="猪肉卖不动了？11月生猪价跌破9元/公斤" /></head>
<body>
  <div class="article-wrap">
    <div class="article__quickbrief-card">
      <p><strong>要点 1. 猪价创新低</strong> 这是网站自带的 AI 速览卡片内容，不应混入正文开头。</p>
      <div class="article__quickbrief-entry__label-text"><strong>速览</strong></div>
    </div>
    <div class="article__header">
      <span>2026-12-12 15:31</span>
      <h1>猪肉卖不动了？11月生猪价跌破9元/公斤</h1>
      <span>时代周报</span>
    </div>
    <div class="article__bottom-content">
      <div class="article__content auto-height">
        <p>11月生猪价格仍然不乐观。截至12月11日，已有多家生猪养殖企业陆续发布11月销售简报。</p>
        <p>根据统计数据，牧原股份销售商品猪598.9万头，环比小幅上涨，同比下降9.29%，行业去产能进程持续推进。</p>
        <img src="https://img.huxiu.com/2026/pig.jpg" alt="养殖场配图" />
      </div>
    </div>
  </div>
</body>
</html>`

	art := ExtractArticleFromHTML([]byte(huxiuHTML), "text/html; charset=utf-8", "https://www.huxiu.com/article/4912974.html", false)
	if art.Status != "ok" {
		t.Fatalf("expected ok, got %s (%s)", art.Status, art.ErrorMsg)
	}
	if strings.Contains(art.ContentMD, "AI 速览") || strings.Contains(art.ContentMD, "要点 1.") || strings.Contains(art.ContentMD, "2026-12-12 15:31") {
		t.Fatalf("quickbrief/header leaked into article body:\n%s", art.ContentMD)
	}
	if !strings.HasPrefix(art.ContentMD, "11月生猪价格仍然不乐观") {
		t.Fatalf("expected clean body start, got:\n%s", art.ContentMD)
	}
	if len(art.Images) != 1 || art.Images[0] != "https://img.huxiu.com/2026/pig.jpg" {
		t.Fatalf("expected body image preserved, got %#v", art.Images)
	}
}

func TestArticleUserAgentAndSECXBRL(t *testing.T) {
	if !strings.Contains(articleUserAgentForHost("www.sec.gov"), "InformationHubResearch") {
		t.Fatalf("expected institutional UA for www.sec.gov, got %q", articleUserAgentForHost("www.sec.gov"))
	}
	if !strings.Contains(articleUserAgentForHost("www.bls.gov"), "InformationHubResearch") {
		t.Fatalf("expected institutional UA for www.bls.gov, got %q", articleUserAgentForHost("www.bls.gov"))
	}
	if !strings.Contains(articleUserAgentForHost("openai.com"), "Mozilla/5.0") {
		t.Fatalf("expected browser UA for openai.com, got %q", articleUserAgentForHost("openai.com"))
	}

	secHTML := `<?xml version='1.0' encoding='ASCII'?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:ix="http://www.xbrl.org/2013/inlineXBRL">
<head><title>jnj-20261214</title></head>
<body>
  <div style="display:none"><ix:header><ix:hidden><ix:nonNumeric>0000200406 HIDDEN-XBRL-METADATA</ix:nonNumeric></ix:hidden></ix:header></div>
  <div><p>UNITED STATES SECURITIES AND EXCHANGE COMMISSION — FORM 8-K</p></div>
  <div><p>Item 5.02 Departure of Directors or Certain Officers; Election of Directors. On December 14, 2026, Johnson &amp; Johnson announced key executive leadership changes effective January 1, 2027.</p></div>
  <div><p>Item 8.01 Other Events. The Board of Directors also approved a quarterly dividend distribution and updated capital allocation guidance for fiscal year 2027.</p></div>
</body>
</html>`
	art := ExtractArticleFromHTML([]byte(secHTML), "text/html; charset=utf-8", "https://www.sec.gov/Archives/edgar/data/200406/000020040626000221/jnj-20261214.htm", false)
	if art.Status != "ok" {
		t.Fatalf("expected ok for SEC 8-K, got %s (%s)", art.Status, art.ErrorMsg)
	}
	if strings.Contains(art.ContentMD, "HIDDEN-XBRL-METADATA") {
		t.Fatalf("hidden XBRL metadata leaked:\n%s", art.ContentMD)
	}
	if !strings.Contains(art.ContentMD, "Item 5.02") || !strings.Contains(art.ContentMD, "Item 8.01") {
		t.Fatalf("expected all sibling 8-K sections preserved:\n%s", art.ContentMD)
	}
}

func TestPDFDetectionAndMarkdownFormatting(t *testing.T) {
	if !isPDFResponse("application/pdf", "https://example.com/file", nil) {
		t.Fatalf("expected application/pdf detected")
	}
	if !isPDFResponse("", "https://www1.hkexnews.hk/listedco/20261214.pdf?v=1", nil) {
		t.Fatalf("expected .pdf URL detected")
	}
	if !isPDFResponse("application/octet-stream", "https://example.com/doc", []byte("%PDF-1.7\n")) {
		t.Fatal("expected %PDF magic bytes detected")
	}
	if isPDFResponse("text/html", "https://openai.com/news/post", []byte("<html>")) {
		t.Fatalf("expected HTML not misclassified as PDF")
	}

	raw := "證券代碼：00700\n\n- 1 -\n一、盈利預喜\n本公司董事會宣佈，\n2026年淨利潤大幅增長。\n二、未來展望\n持續加碼AI算力投入。"
	md := formatPDFTextToMarkdown(raw, true)
	if strings.Contains(md, "- 1 -") {
		t.Fatalf("expected isolated page number stripped:\n%s", md)
	}
	if !strings.Contains(md, "证券") || !strings.Contains(md, "一、盈利预喜") || !strings.Contains(md, "二、未来展望") {
		t.Fatalf("expected Traditional-to-Simplified and clean sections:\n%s", md)
	}
}
