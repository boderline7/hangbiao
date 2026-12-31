package exporter

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
)

type fakeRuleCache struct {
	bodies map[string][]byte
	calls  map[string]int
}

func (f *fakeRuleCache) Content(rs model.RuleSet) ([]byte, bool, error) {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[rs.Name]++
	b, ok := f.bodies[rs.Name]
	return b, ok, nil
}

func inlineTestState() *model.State {
	st := &model.State{
		Subs: []model.Subscription{{ID: "s1", Name: "样例", Nodes: []model.Proxy{{
			"name": "🇭🇰 香港", "type": "ss", "server": "192.0.2.1", "port": 8388, "cipher": "aes-128-gcm", "password": "pw",
		}}}},
		Groups: []model.Group{{ID: "g1", Name: "节点选择", Type: "select", Members: []string{"$nodes", "DIRECT"}}},
		RuleSets: []model.RuleSet{
			{ID: "rs1", Name: "广告", Behavior: "classical", Format: "text", URL: "https://example.com/ad.list", Path: "./ruleset/广告.list", Interval: 86400},
			{ID: "rs2", Name: "国内域名", Behavior: "classical", Format: "yaml", URL: "https://example.com/cn.yaml", Path: "./ruleset/cn.yaml", Interval: 86400},
			{ID: "rs3", Name: "未引用", Behavior: "classical", Format: "text", URL: "https://example.com/unused.list", Path: "./ruleset/unused.list", Interval: 86400},
		},
		Rules: []model.Rule{
			{ID: "m1", Type: "DOMAIN-SUFFIX", Value: "manual-before.example", Target: "节点选择", Position: "g1"},
			{ID: "r1", Type: "RULE-SET", Value: "广告", Target: "REJECT", Position: "g1"},
			{ID: "r2", Type: "RULE-SET", Value: "国内域名", Target: "节点选择", Position: "g1"},
			{ID: "m2", Type: "DOMAIN", Value: "manual-after.example", Target: "DIRECT", Position: "g1"},
			// 同一规则集在另一处再次引用，目标不同，要按各自目标再次展开。
			{ID: "r3", Type: "RULE-SET", Value: "广告", Target: "节点选择", Position: "g1"},
		},
		Settings: model.Settings{Title: "航标", MixedPort: 7890},
	}
	st.Normalize()
	return st
}

func TestInlineRulesExpandInPlaceAndDropProviders(t *testing.T) {
	st := inlineTestState()
	cache := &fakeRuleCache{bodies: map[string][]byte{
		"广告":   []byte("# 注释\nDOMAIN-KEYWORD,admarvel\nDOMAIN-SUFFIX,ads.example\nIP-CIDR,10.0.0.0/8,no-resolve\n"),
		"国内域名": []byte("payload:\n  - DOMAIN-SUFFIX,example.cn\n  - DST-PORT,80\n"),
	}}
	res, err := ClashWithOptions(st, Options{InlineRules: true, Rules: cache})
	if err != nil {
		t.Fatalf("内置导出失败：%v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(res.Body, &doc); err != nil {
		t.Fatalf("生成的 YAML 无效：%v", err)
	}
	if _, ok := doc["rule-providers"]; ok {
		t.Error("规则全部内置后不应再输出 rule-providers")
	}
	got := rulesOf(t, doc)
	// 跳过最前面的直连环路规则，核对用户规则部分。
	bypass := len(bypassRules(st.Settings))
	wantTail := []string{
		"DOMAIN-SUFFIX,manual-before.example,节点选择",
		"DOMAIN-KEYWORD,admarvel,REJECT",
		"DOMAIN-SUFFIX,ads.example,REJECT",
		"IP-CIDR,10.0.0.0/8,REJECT,no-resolve",
		"DOMAIN-SUFFIX,example.cn,节点选择",
		"DST-PORT,80,节点选择",
		"DOMAIN,manual-after.example,DIRECT",
		"DOMAIN-KEYWORD,admarvel,节点选择",
		"DOMAIN-SUFFIX,ads.example,节点选择",
		"IP-CIDR,10.0.0.0/8,节点选择,no-resolve",
		"MATCH,节点选择",
	}
	if len(got) < bypass+len(wantTail) {
		t.Fatalf("规则数量不足：%d 条，%v", len(got), got)
	}
	tail := got[bypass:]
	if len(tail) != len(wantTail) {
		t.Fatalf("展开后规则数 = %d，期望 %d：\n%q", len(tail), len(wantTail), tail)
	}
	for i := range wantTail {
		if tail[i] != wantTail[i] {
			t.Errorf("第 %d 条 = %q，期望 %q", i+1, tail[i], wantTail[i])
		}
	}
	// 同一规则集被两处引用只读一次缓存；未引用的不读取。
	if cache.calls["广告"] != 1 || cache.calls["国内域名"] != 1 || cache.calls["未引用"] != 0 {
		t.Errorf("缓存读取次数不对：%v", cache.calls)
	}
	if res.Kept != 1 || len(res.Warnings) != 0 {
		t.Errorf("节点或警告异常：kept=%d warnings=%v", res.Kept, res.Warnings)
	}
}

func TestInlineRulesWorksForShadowrocket(t *testing.T) {
	st := inlineTestState()
	cache := &fakeRuleCache{bodies: map[string][]byte{
		"广告":   []byte("DOMAIN-KEYWORD,ad\n"),
		"国内域名": []byte("payload:\n  - DOMAIN-SUFFIX,example.cn\n"),
	}}
	base, err := BuildWithOptions(st, "shadowrocket", Options{InlineRules: false, Rules: cache})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(base.Body), "rule-providers:") {
		t.Fatal("关闭内置时应保持原来的 rule-providers")
	}
	inlined, err := BuildWithOptions(st, "shadowrocket", Options{InlineRules: true, Rules: cache})
	if err != nil {
		t.Fatalf("小火箭内置导出失败：%v", err)
	}
	if strings.Contains(string(inlined.Body), "rule-providers:") {
		t.Error("小火箭内置导出不应再含 rule-providers")
	}
	for _, want := range []string{"DOMAIN-KEYWORD,ad,REJECT", "DOMAIN-SUFFIX,example.cn,节点选择", "RULE-SET"} {
		has := strings.Contains(string(inlined.Body), want)
		if want == "RULE-SET" && has {
			t.Error("小火箭内置导出仍含 RULE-SET 引用")
		}
		if want != "RULE-SET" && !has {
			t.Errorf("小火箭内置导出缺少 %q", want)
		}
	}
	if inlined.Filename != "航标-shadowrocket.yaml" {
		t.Errorf("文件名变了：%s", inlined.Filename)
	}
}

func TestInlineRulesFailClosed(t *testing.T) {
	st := inlineTestState()
	// 缺一份内容：必须报“未准备好”，不能悄悄退回外链。
	cache := &fakeRuleCache{bodies: map[string][]byte{"广告": []byte("DOMAIN-KEYWORD,ad\n")}}
	res, err := ClashWithOptions(st, Options{InlineRules: true, Rules: cache})
	if !errors.Is(err, ErrRulesUnavailable) || !strings.Contains(err.Error(), "国内域名") {
		t.Fatalf("应报规则未准备并指出名称：res=%v err=%v", res.Body, err)
	}
	if len(res.Body) != 0 {
		t.Error("失败时不应返回一半配置")
	}
	if _, err := ClashWithOptions(st, Options{InlineRules: true, Rules: nil}); !errors.Is(err, ErrRulesUnavailable) {
		t.Errorf("无缓存管理器应为未准备好：%v", err)
	}

	// mrs 明确说支持范围，不伪装成未准备或悄悄外链。
	st2 := inlineTestState()
	st2.RuleSets[0].Format = "mrs"
	cache.bodies["国内域名"] = []byte("payload:\n  - DOMAIN-SUFFIX,example.cn\n")
	_, err = ClashWithOptions(st2, Options{InlineRules: true, Rules: cache})
	if err == nil || !strings.Contains(err.Error(), "mrs") || !strings.Contains(err.Error(), "广告") {
		t.Errorf("mrs 应明确拒绝：%v", err)
	}

	// 引用不存在的规则集：不能生成缺规则的配置。
	st3 := inlineTestState()
	st3.Rules = append(st3.Rules, model.Rule{ID: "bad", Type: "RULE-SET", Value: "查无此集", Target: "节点选择", Position: "g1"})
	if _, err := ClashWithOptions(st3, Options{InlineRules: true, Rules: cache}); !errors.Is(err, ErrRulesUnavailable) || !strings.Contains(err.Error(), "查无此集") {
		t.Errorf("缺失规则集应指出名称：%v", err)
	}

	// PassWall 只发节点，不受内置开关影响，也不需要规则缓存。
	if pw, err := BuildWithOptions(st, "passwall", Options{InlineRules: true}); err != nil || pw.Kept != 1 {
		t.Errorf("PassWall 不应依赖规则缓存：kept=%d err=%v", pw.Kept, err)
	}
}

type corruptRuleCache struct{}

func (corruptRuleCache) Content(rs model.RuleSet) ([]byte, bool, error) {
	if rs.Name == "广告" {
		return nil, false, errors.New("已保存的规则文件校验不通过，等待重新拉取")
	}
	return []byte("payload:\n  - DOMAIN,ok.example\n"), true, nil
}

func TestInlineRulesReportsCorruptCache(t *testing.T) {
	_, err := ClashWithOptions(inlineTestState(), Options{InlineRules: true, Rules: corruptRuleCache{}})
	if !errors.Is(err, ErrRulesUnavailable) || !strings.Contains(err.Error(), "校验不通过") || !strings.Contains(err.Error(), "广告") {
		t.Fatalf("损坏缓存应可操作地报错：%v", err)
	}
}
