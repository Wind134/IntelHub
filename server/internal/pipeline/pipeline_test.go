package pipeline

import (
	"math/bits"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

func TestCanonicalizeURLAndT2S(t *testing.T) {
	got := CanonicalizeURL("https://Example.com/news/123?utm_source=x&mod=hp&id=42#sec")
	if got != "https://example.com/news/123?id=42" {
		t.Fatalf("unexpected canonical url: %s", got)
	}
	zh := CleanText("<b>美國聯準會宣布緊急降息，英偉達股價暴漲</b>", true)
	if zh != "美国联准会宣布紧急降息，英伟达股价暴涨" {
		t.Fatalf("unexpected t2s output: %s", zh)
	}
	sum := CleanSummaryText("<p>第一段內容。</p><p>第二段<br/>換行測試。</p>", true)
	if sum != "第一段内容。\n\n第二段\n换行测试。" {
		t.Fatalf("unexpected CleanSummaryText output: %q", sum)
	}
}

func TestSimHashNearDuplicate(t *testing.T) {
	h1 := ComputeSimHash64("英伟达盘后急跌6%：美国司法部向英伟达发出反垄断调查传票")
	h2 := ComputeSimHash64("英伟达盘后急跌6%，美国司法部向英伟达发出反垄断调查传票！")
	dist := bits.OnesCount64(h1 ^ h2)
	if dist > 3 {
		t.Fatalf("expected near-duplicate Hamming distance <= 3, got %d", dist)
	}
}

func TestRuleFilter(t *testing.T) {
	rf := NewRuleFilter(config.FilterConfig{
		ExcludeKeywords: []string{"美食", "旅游"},
	})
	if pass, _ := rf.Match(model.RawItem{Title: "周末美食旅游攻略推荐", Summary: "好吃好玩"}); pass {
		t.Fatalf("expected excluded lifestyle item to be dropped")
	}
	if pass, _ := rf.Match(model.RawItem{Title: "OpenAI 突发宣布新一代旗舰模型发布", Summary: "API 价格腰斩"}); !pass {
		t.Fatalf("expected AI breaking news to pass")
	}
}

func TestCrossSourceSemanticDedupAndCorroboration(t *testing.T) {
	recent := []model.IntelEvent{
		{
			ID:             10,
			EventCode:      "EVT-20261128-1734",
			SourceName:     "wscn-global",
			Category:       "finance",
			RawTitle:       "United Fidelity Bank shut down by FDIC",
			ZhTitle:        "美两年最大银行倒闭",
			ImpactAnalysis: "FDIC关闭联合富达银行，第一公民承接存款资产，推升区域银行风险。",
			Entities:       []string{"联合富达银行", "FDIC", "第一公民银行"},
		},
		{
			ID:             11,
			EventCode:      "EVT-20261128-1800",
			SourceName:     "ithome",
			Category:       "ai",
			RawTitle:       "OpenAI releases GPT-5.5",
			ZhTitle:        "OpenAI 发布旗舰模型 GPT-5.5",
			ImpactAnalysis: "推理成本下降 40%，全面开放 API 调用。",
			Entities:       []string{"OPENAI", "GPT-5.5"},
		},
	}

	// Cross-language rewrite of the same bank failure should match EVT-20261128-1734
	dup := findSimilarEvent(recent, model.ScoreResult{
		Score:           8,
		Category:        "finance",
		ZhTitle:         "FDIC关闭联合富达银行",
		Impact:          "美国监管关闭联合富达银行，第一公民接手资产，区域银行风险升温。",
		Entities:        []string{"FDIC", "联合富达银行", "第一公民银行"},
		PrimaryTopicKey: "finance:FDIC",
	}, model.RawItem{SourceName: "reuters", Title: "FDIC closes United Fidelity Bank"})
	if dup == nil || dup.EventCode != "EVT-20261128-1734" {
		t.Fatalf("expected duplicate match for bank failure, got %+v", dup)
	}

	// Distinct OpenAI news (executive hiring, not GPT-5.5 release) should NOT falsely merge
	distinct := findSimilarEvent(recent, model.ScoreResult{
		Score:           7,
		Category:        "ai",
		ZhTitle:         "OpenAI 任命新任首席财务官",
		Impact:          "强化上市前财务合规与基础设施融资规划。",
		Entities:        []string{"OPENAI"},
		PrimaryTopicKey: "ai:OPENAI",
	}, model.RawItem{SourceName: "bloomberg", Title: "OpenAI hires new CFO"})
	if distinct != nil {
		t.Fatalf("expected distinct OpenAI story not to merge, got %+v", distinct)
	}

	// Corroboration note should append once and deduplicate repeated sources
	n1, changed := mergeCorroborationNote("", "reuters")
	if !changed || n1 == "" {
		t.Fatalf("expected corroboration note to be generated")
	}
	if _, again := mergeCorroborationNote(n1, "reuters"); again {
		t.Fatalf("expected duplicate source not to re-append")
	}
}

func TestAuthoritativeDomainBoundary(t *testing.T) {
	auths := []string{"ft.com", "reuters.com"}
	if got := matchAuthoritativeDomain("microsoft.com", auths); got != "" {
		t.Fatalf("microsoft.com must not match ft.com, got %q", got)
	}
	if got := matchAuthoritativeDomain("lyft.com", auths); got != "" {
		t.Fatalf("lyft.com must not match ft.com, got %q", got)
	}
	if got := matchAuthoritativeDomain("www.ft.com", auths); got != "ft.com" {
		t.Fatalf("www.ft.com should match ft.com, got %q", got)
	}
	if got := matchAuthoritativeDomain("FT.COM", auths); got != "ft.com" {
		t.Fatalf("FT.COM should match ft.com, got %q", got)
	}
}
