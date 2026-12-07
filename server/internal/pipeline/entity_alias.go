package pipeline

import "strings"

// entityAliases maps common Chinese/English/ticker variants to a single canonical entity key
// so cross-language reports and different outlets align during dedup and entity indexing.
var entityAliases = map[string]string{
	// Semiconductors & Big Tech
	"英伟达": "NVDA", "辉达": "NVDA", "NVIDIA": "NVDA", "NVDA": "NVDA", "黄仁勋": "NVDA", "JENSEN HUANG": "NVDA",
	"台积电": "TSM", "TSMC": "TSM", "TSM": "TSM",
	"苹果": "AAPL", "APPLE": "AAPL", "AAPL": "AAPL", "库克": "AAPL",
	"微软": "MSFT", "MICROSOFT": "MSFT", "MSFT": "MSFT",
	"谷歌": "GOOGL", "ALPHABET": "GOOGL", "GOOGLE": "GOOGL", "GOOG": "GOOGL", "GOOGL": "GOOGL", "DEEPMIND": "GOOGL", "GOOGLE DEEPMIND": "GOOGL", "GEMINI": "GOOGL",
	"亚马逊": "AMZN", "AMAZON": "AMZN", "AWS": "AMZN", "AMZN": "AMZN",
	"特斯拉": "TSLA", "TESLA": "TSLA", "TSLA": "TSLA", "马斯克": "TSLA", "ELON MUSK": "TSLA", "MUSK": "TSLA",
	"脸书": "META", "FACEBOOK": "META", "META": "META", "LLAMA": "META", "扎克伯格": "META",
	"博通": "AVGO", "BROADCOM": "AVGO", "AVGO": "AVGO",
	"阿斯麦": "ASML", "ASML": "ASML",
	"超威": "AMD", "超微": "AMD", "AMD": "AMD",
	"英特尔": "INTC", "INTEL": "INTC", "INTC": "INTC",
	"高通": "QCOM", "QUALCOMM": "QCOM", "QCOM": "QCOM",
	"甲骨文": "ORCL", "ORACLE": "ORCL", "ORCL": "ORCL",
	"帕兰提尔": "PLTR", "PALANTIR": "PLTR", "PLTR": "PLTR",
	"美光": "MU", "MICRON": "MU", "MU": "MU",
	"三星": "SAMSUNG", "SAMSUNG": "SAMSUNG",
	"海力士": "SKHYNIX", "SK海力士": "SKHYNIX", "SK HYNIX": "SKHYNIX",
	"ARM": "ARM",

	// AI Labs & Models
	"OPENAI": "OPENAI", "CHATGPT": "OPENAI", "奥尔特曼": "OPENAI", "奥特曼": "OPENAI", "SAM ALTMAN": "OPENAI", "ALTMAN": "OPENAI",
	"ANTHROPIC": "ANTHROPIC", "CLAUDE": "ANTHROPIC",
	"深度求索": "DEEPSEEK", "DEEPSEEK": "DEEPSEEK",
	"通义千问": "QWEN", "千问": "QWEN", "QWEN": "QWEN",
	"XAI": "XAI", "GROK": "XAI",
	"MISTRAL": "MISTRAL",
	"字节": "BYTEDANCE", "字节跳动": "BYTEDANCE", "BYTEDANCE": "BYTEDANCE", "TIKTOK": "BYTEDANCE", "豆包": "BYTEDANCE",
	"阿里": "BABA", "阿里巴巴": "BABA", "ALIBABA": "BABA", "BABA": "BABA",
	"腾讯": "TENCENT", "TENCENT": "TENCENT", "00700": "TENCENT",
	"华为": "HUAWEI", "HUAWEI": "HUAWEI", "昇腾": "HUAWEI",
	"小米": "XIAOMI", "XIAOMI": "XIAOMI",
	"百度": "BIDU", "BAIDU": "BIDU", "BIDU": "BIDU",
	"美团": "MEITUAN", "MEITUAN": "MEITUAN",
	"拼多多": "PDD", "PDD": "PDD", "TEMU": "PDD",
	"京东": "JD", "JD": "JD",
	"中芯国际": "SMIC", "SMIC": "SMIC",
	"寒武纪": "CAMBRICON", "CAMBRICON": "CAMBRICON",
	"宁德时代": "CATL", "CATL": "CATL",
	"比亚迪": "BYD", "BYD": "BYD",

	// Macro, Regulators, Indices & Commodities
	"美联储": "FED", "联储": "FED", "鲍威尔": "FED", "FED": "FED", "FOMC": "FED", "FEDERAL RESERVE": "FED", "JEROME POWELL": "FED", "POWELL": "FED",
	"央行": "PBOC", "中国央行": "PBOC", "人民银行": "PBOC", "PBOC": "PBOC",
	"日本央行": "BOJ", "日央行": "BOJ", "BOJ": "BOJ",
	"欧洲央行": "ECB", "欧央行": "ECB", "ECB": "ECB",
	"特朗普": "TRUMP", "川普": "TRUMP", "TRUMP": "TRUMP", "DONALD TRUMP": "TRUMP", "白宫": "WHITEHOUSE", "WHITE HOUSE": "WHITEHOUSE",
	"美国证监会": "SEC", "SEC": "SEC",
	"证监会": "CSRC", "CSRC": "CSRC",
	"美国司法部": "DOJ", "DOJ": "DOJ",
	"标普500": "SPY", "标普": "SPY", "S&P 500": "SPY", "S&P500": "SPY", "SPX": "SPY", "SPY": "SPY",
	"纳斯达克": "QQQ", "纳指": "QQQ", "NASDAQ": "QQQ", "NDX": "QQQ", "QQQ": "QQQ",
	"道琼斯": "DIA", "道指": "DIA", "DOW": "DIA",
	"恒生指数": "HSI", "恒指": "HSI", "HSI": "HSI",
	"沪深300": "CSI300", "CSI300": "CSI300",
	"比特币": "BTC", "BITCOIN": "BTC", "BTC": "BTC",
	"以太坊": "ETH", "ETHEREUM": "ETH", "ETH": "ETH",
	"黄金": "GOLD", "现货黄金": "GOLD", "COMEX黄金": "GOLD", "GOLD": "GOLD", "XAU": "GOLD",
	"原油": "OIL", "国际油价": "OIL", "布伦特原油": "OIL", "WTI原油": "OIL", "CRUDE OIL": "OIL", "BRENT": "OIL", "WTI": "OIL",
	"霍尔木兹海峡": "HORMUZ", "霍尔木兹": "HORMUZ", "STRAIT OF HORMUZ": "HORMUZ",
	"伊朗": "IRAN", "IRAN": "IRAN",
	"以色列": "ISRAEL", "ISRAEL": "ISRAEL",
	"俄罗斯": "RUSSIA", "RUSSIA": "RUSSIA",
	"乌克兰": "UKRAINE", "UKRAINE": "UKRAINE",
	"台海": "TAIWAN", "台湾": "TAIWAN", "TAIWAN": "TAIWAN",
}

// CanonicalizeEntity normalizes an entity string via the alias table (uppercase fallback).
func CanonicalizeEntity(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimLeft(s, "$#")
	upper := strings.ToUpper(s)
	if mapped, ok := entityAliases[upper]; ok {
		return mapped
	}
	if mapped, ok := entityAliases[s]; ok {
		return mapped
	}
	return upper
}

// CanonicalizeEntities deduplicates and normalizes a slice of entities while preserving order.
func CanonicalizeEntities(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(list))
	out := make([]string, 0, len(list))
	for _, raw := range list {
		norm := CanonicalizeEntity(raw)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}
