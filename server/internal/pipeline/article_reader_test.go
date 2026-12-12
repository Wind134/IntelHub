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
