package exporter

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
	"towerdocker/internal/ruleset"
)

const exporterURLRegex = `URL-REGEX,^https?:\/\/www\.amazon\.com\/(Amazon-Video|gp\/video)\/`

func compatRuleCache() *fakeRuleCache {
	return &fakeRuleCache{bodies: map[string][]byte{
		"广告":   []byte("# 广告\nDOMAIN-KEYWORD,admarvel\n" + exporterURLRegex + "\nDOMAIN-SUFFIX,ads.example\n"),
		"国内域名": []byte("payload:\n  - DOMAIN-SUFFIX,example.cn\n  - DST-PORT,80\n"),
	}}
}

func TestInlineMihomoFiltersURLRegexAndReportsWarning(t *testing.T) {
	st := inlineTestState()
	res, err := ClashWithOptions(st, Options{InlineRules: true, Compat: ruleset.CompatMihomo, Rules: compatRuleCache()})
	if err != nil {
		t.Fatalf("mihomo 兼容导出不应整体失败：%v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(res.Body, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["rule-providers"]; ok {
		t.Error("内置模式不应输出 rule-providers")
	}
	body := string(res.Body)
	if strings.Contains(body, "URL-REGEX") {
		t.Fatal("默认 mihomo 订阅仍含 URL-REGEX")
	}
	// Amazon 域名规则与前后规则仍在原位置，说明只丢了一条。
	rules := rulesOf(t, doc)
	joined := strings.Join(rules, "\n")
	if !strings.Contains(joined, "DOMAIN-KEYWORD,admarvel,REJECT") || !strings.Contains(joined, "DOMAIN-SUFFIX,ads.example,REJECT") {
		t.Errorf("同一规则集里的合法规则丢失：%s", joined)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "URL-REGEX") || !strings.Contains(res.Warnings[0], "广告") || !strings.Contains(res.Warnings[0], "第 3 行") {
		t.Fatalf("应生成一条包含规则集、行号、类型的提示：%v", res.Warnings)
	}
	if strings.Contains(strings.Join(res.Warnings, "\n"), "DOMAIN-WILDCARD") {
		t.Error("误报")
	}

	// 同一份缓存切到 clash-premium：原文里的 URL-REGEX 必须原样保留。
	raw, err := ClashWithOptions(st, Options{InlineRules: true, Compat: ruleset.CompatClashPremium, Rules: compatRuleCache()})
	if err != nil {
		t.Fatal(err)
	}
	rawBody := string(raw.Body)
	if !strings.Contains(rawBody, "URL-REGEX,") || !strings.Contains(rawBody, "Amazon-Video") {
		t.Errorf("clash-premium 未保留 URL-REGEX：%s", rawBody)
	}
	if strings.Contains(strings.Join(raw.Warnings, "\n"), "URL-REGEX") {
		t.Errorf("clash-premium 不应提示过滤：%v", raw.Warnings)
	}
}

// 不只规则集展开这一处：手工规则列表自身若含不支持类型，也要在最终输出前过滤。
func TestInlineMihomoFiltersManualUnsupportedRule(t *testing.T) {
	st := inlineTestState()
	st.Rules = append(st.Rules, model.Rule{ID: "manual-url", Type: "URL-REGEX", Value: `^https://manual.example/`, Target: "REJECT", Position: "g1"})
	res, err := ClashWithOptions(st, Options{InlineRules: true, Compat: ruleset.CompatMihomo, Rules: compatRuleCache()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res.Body), "https://manual.example") || strings.Contains(string(res.Body), "URL-REGEX") {
		t.Error("手工添加的 URL-REGEX 也应在 mihomo 模式被过滤")
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "URL-REGEX") && strings.Contains(w, "规则列表") {
			found = true
		}
	}
	if !found {
		t.Errorf("手工规则过滤也应有提示：%v", res.Warnings)
	}
	// premium 模式则原样输出手工规则。
	premium, err := ClashWithOptions(st, Options{InlineRules: true, Compat: ruleset.CompatClashPremium, Rules: compatRuleCache()})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(premium.Body), "URL-REGEX,^https://manual.example/,REJECT") {
		t.Error("clash-premium 应保留手工 URL-REGEX")
	}
}

func decodeProviders(t *testing.T, body []byte) map[string]map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	raw, ok := doc["rule-providers"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 rule-providers：%T", doc["rule-providers"])
	}
	out := map[string]map[string]any{}
	for k, v := range raw {
		out[k], _ = v.(map[string]any)
	}
	return out
}

// 不内联时，mihomo 兼容模式给 classical 明文/YAML 规则集发本机过滤版地址；
// URL 不能指向含 URL-REGEX 的上游原文。
func TestProviderModeMihomoUsesFilteredLocalURLs(t *testing.T) {
	st := inlineTestState()
	cache := compatRuleCache()
	base := "http://192.168.2.1:8630/"
	res, err := ClashWithOptions(st, Options{Compat: ruleset.CompatMihomo, Rules: cache, ProviderBase: base})
	if err != nil {
		t.Fatalf("兼容的 rule-providers 导出失败：%v", err)
	}
	providers := decodeProviders(t, res.Body)
	if len(providers) != 2 {
		t.Fatalf("应只输出被引用的2个规则集：%v", providers)
	}
	adURL, _ := providers["广告"]["url"].(string)
	cnURL, _ := providers["国内域名"]["url"].(string)
	wantAd := "http://192.168.2.1:8630/ruleset/" + ruleset.ProviderFileName(st.RuleSets[0])
	wantCN := "http://192.168.2.1:8630/ruleset/" + ruleset.ProviderFileName(st.RuleSets[1])
	if adURL != wantAd || cnURL != wantCN {
		t.Fatalf("provider URL 不对：ad=%q（期望 %q） cn=%q（期望 %q）", adURL, wantAd, cnURL, wantCN)
	}
	if strings.Contains(adURL, "raw.githubusercontent") || strings.Contains(adURL, "ghproxy") {
		t.Error("mihomo 兼容模式不应把未过滤的上游原文地址发给客户端")
	}
	if providers["广告"]["behavior"] != "classical" || providers["广告"]["format"] != "text" || providers["国内域名"]["format"] != "yaml" {
		t.Errorf("provider 其它属性应保持不变：%v", providers)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "URL-REGEX") || !strings.Contains(res.Warnings[0], "广告") {
		t.Errorf("生成时也应记录被过滤的规则：%v", res.Warnings)
	}
	// 仍保持 rule-providers 模式：rules 里没有展开规则，也没有混入 URL-REGEX。
	doc := map[string]any{}
	_ = yaml.Unmarshal(res.Body, &doc)
	joined := strings.Join(rulesOf(t, doc), "\n")
	if !strings.Contains(joined, "RULE-SET,广告,REJECT") || strings.Contains(joined, "URL-REGEX") {
		t.Errorf("rules 应保留引用并由过滤版 provider 提供内容：%s", joined)
	}

	// 显式 clash-premium：沿用原逻辑，直接引用原始上游地址，不需要本地缓存。
	premium, err := ClashWithOptions(st, Options{Compat: ruleset.CompatClashPremium, ProviderBase: base})
	if err != nil {
		t.Fatalf("clash-premium 不应依赖过滤缓存：%v", err)
	}
	pp := decodeProviders(t, premium.Body)
	rawAdURL, _ := pp["广告"]["url"].(string)
	if strings.Contains(rawAdURL, "/ruleset/") || rawAdURL != st.RuleSets[0].URL {
		t.Errorf("clash-premium 应保留原始上游 URL：%q", rawAdURL)
	}
	if strings.Contains(strings.Join(premium.Warnings, "\n"), "URL-REGEX") {
		t.Error("clash-premium 不应提示过滤")
	}
}

func TestProviderModeMihomoFailsClosedWhenCacheMissing(t *testing.T) {
	st := inlineTestState()
	// 只缓存了「广告」，缺「国内域名」。
	cache := &fakeRuleCache{bodies: map[string][]byte{"广告": []byte("DOMAIN-KEYWORD,ad\n")}}
	res, err := ClashWithOptions(st, Options{Compat: ruleset.CompatMihomo, Rules: cache, ProviderBase: "http://192.168.2.1:8630"})
	if !errors.Is(err, ErrRulesUnavailable) || !strings.Contains(err.Error(), "国内域名") {
		t.Fatalf("缺过滤源应报未准备好，不能退回原始URL：%v body=%q", err, res.Body)
	}
	// 没有 ProviderBase 也不能返回未过滤的外链。
	cache = compatRuleCache()
	if _, err := ClashWithOptions(st, Options{Compat: ruleset.CompatMihomo, Rules: cache}); !errors.Is(err, ErrRulesUnavailable) {
		t.Errorf("缺少本地分发基址应报错：%v", err)
	}
}

func TestProviderModeMihomoLeavesMRSOnUpstream(t *testing.T) {
	st := &model.State{
		Subs:     []model.Subscription{{ID: "s1", Nodes: []model.Proxy{{"name": "节点A", "type": "ss", "server": "192.0.2.1", "port": 8388, "cipher": "aes-128-gcm", "password": "pw"}}}},
		Groups:   []model.Group{{ID: "g1", Name: "节点选择", Type: "select", Members: []string{"$nodes"}}},
		RuleSets: []model.RuleSet{{ID: "rs1", Name: "二进制集合", Behavior: "domain", Format: "mrs", URL: "https://example.com/rules.mrs", Path: "./ruleset/rules.mrs", Interval: 86400}},
		Rules:    []model.Rule{{ID: "r1", Type: "RULE-SET", Value: "二进制集合", Target: "节点选择", Position: "g1"}},
		Settings: model.Settings{Title: "航标", MixedPort: 7890},
	}
	st.Normalize()
	res, err := ClashWithOptions(st, Options{Compat: ruleset.CompatMihomo, ProviderBase: "http://192.168.2.1:8630"})
	if err != nil {
		t.Fatalf("mrs 原生支持，不应被要求缓存过滤：%v", err)
	}
	p := decodeProviders(t, res.Body)["二进制集合"]
	if u, _ := p["url"].(string); !strings.Contains(u, "example.com/rules.mrs") || strings.Contains(u, "/ruleset/") {
		t.Errorf("非 classical 的 mrs 应沿用原地址：%q", u)
	}
	if len(res.Warnings) != 0 || strings.Contains(string(res.Body), "URL-REGEX") {
		t.Errorf("mrs 不应被当作明文过滤：warnings=%v", res.Warnings)
	}
}
