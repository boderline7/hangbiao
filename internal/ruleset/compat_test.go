package ruleset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
)

const urlRegexLine = `URL-REGEX,^https?:\/\/www\.amazon\.com\/(Amazon-Video|gp\/video)\/`

func TestNormalizeCompat(t *testing.T) {
	for raw, want := range map[string]string{"": CompatMihomo, "mihomo": CompatMihomo, "Mihomo": CompatMihomo, " clash-premium ": CompatClashPremium, "CLASH-PREMIUM": CompatClashPremium} {
		got, err := NormalizeCompat(raw)
		if err != nil || got != want {
			t.Errorf("NormalizeCompat(%q)=%q,%v，期望 %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"urltest", "premium", "mihomo,clash-premium"} {
		if _, err := NormalizeCompat(raw); err == nil {
			t.Errorf("非法兼容模式 %q 应报错", raw)
		}
	}
}

func TestMihomoWhitelistAndTypes(t *testing.T) {
	for _, typ := range []string{
		"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-REGEX", "DOMAIN-WILDCARD",
		"GEOSITE", "IP-CIDR", "IP-CIDR6", "IP-SUFFIX", "IP-ASN", "GEOIP", "SRC-GEOIP",
		"SRC-IP-ASN", "SRC-IP-CIDR", "SRC-IP-SUFFIX", "DST-PORT", "SRC-PORT", "IN-PORT",
		"IN-TYPE", "IN-USER", "IN-NAME", "REMATCH-NAME", "PROCESS-NAME", "PROCESS-NAME-REGEX",
		"PROCESS-NAME-WILDCARD", "PROCESS-PATH", "PROCESS-PATH-REGEX", "PROCESS-PATH-WILDCARD",
		"UID", "NETWORK", "DSCP", "RULE-SET", "SUB-RULE", "MATCH", "AND", "OR", "NOT",
	} {
		if !IsMihomoRuleType(strings.ToLower(typ)) {
			t.Errorf("mihomo 支持的类型 %s 不应被过滤", typ)
		}
	}
	for _, typ := range []string{"URL-REGEX", "PROCESS-NAME-REGEX-PREMIUM", "RULE-SET-OLD", ""} {
		if IsMihomoRuleType(typ) {
			t.Errorf("类型 %q 不在 mihomo 白名单", typ)
		}
	}
	if got := RuleTypeOf("  url-regex,^https://example.com,$"); got != "URL-REGEX" {
		t.Errorf("RuleTypeOf=%q", got)
	}
}

// 复现现场：ProxyMedia.list 第 43 行是 Clash Premium 专有的 URL-REGEX。
// 默认 mihomo 模式必须跳过它并给出规则集名、原始行号与原文，其它规则原样保留。
func TestExpandMihomoSkipsURLRegexWithExactDiagnostic(t *testing.T) {
	rs := model.RuleSet{Name: "ProxyMedia", Behavior: "classical", Format: "text"}
	var body strings.Builder
	body.WriteString("# 国外媒体\n")
	for i := 2; i <= 42; i++ {
		body.WriteString("DOMAIN-SUFFIX,media" + itoaTest(i) + ".example\n")
	}
	body.WriteString(urlRegexLine + "\n") // 第 43 行
	body.WriteString("DOMAIN-SUFFIX,amazonvideo.com\n")
	original := body.String()

	var skipped []SkippedRule
	got, err := ExpandWithOptions(rs, []byte(original), "🌍 国外媒体", "", ExpandOptions{OnSkip: func(s SkippedRule) { skipped = append(skipped, s) }})
	if err != nil {
		t.Fatalf("默认 mihomo 模式不应因 URL-REGEX 整体失败：%v", err)
	}
	if len(got) != 42 || len(skipped) != 1 {
		t.Fatalf("应保留42条并跳过1条：kept=%d skipped=%d", len(got), len(skipped))
	}
	for _, line := range got {
		if strings.HasPrefix(line, "URL-REGEX,") {
			t.Errorf("输出仍含 URL-REGEX：%s", line)
		}
	}
	if got[len(got)-1] != "DOMAIN-SUFFIX,amazonvideo.com,🌍 国外媒体" {
		t.Errorf("URL-REGEX 后面的规则应继续保留：%q", got[len(got)-1])
	}
	s := skipped[0]
	if s.RuleSet != "ProxyMedia" || s.Line != 43 || s.Type != "URL-REGEX" || s.Text != urlRegexLine {
		t.Errorf("跳过诊断不准确：%+v", s)
	}
	msg := s.CompatWarning()
	for _, want := range []string{"URL-REGEX", "ProxyMedia", "43", urlRegexLine, "已跳过"} {
		if !strings.Contains(msg, want) {
			t.Errorf("告警缺少 %q：%s", want, msg)
		}
	}
	// 过滤在输出层完成，传入的原始缓存正文不会被改动。
	if original != string(body.String()) || strings.Count(original, "URL-REGEX") != 1 {
		t.Error("原始正文被修改")
	}
}

func TestExpandClashPremiumKeepsURLRegex(t *testing.T) {
	rs := model.RuleSet{Name: "ProxyMedia", Behavior: "classical", Format: "text"}
	body := "DOMAIN-SUFFIX,amazonvideo.com\n" + urlRegexLine + "\nDOMAIN-SUFFIX,media-amazon.com\n"
	called := false
	got, err := ExpandWithOptions(rs, []byte(body), "🌍 国外媒体", "", ExpandOptions{
		Compat: CompatClashPremium,
		OnSkip: func(SkippedRule) { called = true },
	})
	if err != nil {
		t.Fatalf("clash-premium 展开失败：%v", err)
	}
	want := []string{
		"DOMAIN-SUFFIX,amazonvideo.com,🌍 国外媒体",
		urlRegexLine + ",🌍 国外媒体",
		"DOMAIN-SUFFIX,media-amazon.com,🌍 国外媒体",
	}
	if !reflect.DeepEqual(got, want) || called {
		t.Fatalf("clash-premium 应原样保留 URL-REGEX：%q called=%v", got, called)
	}
}

func TestExpandMihomoDoesNotDropWildcardTypes(t *testing.T) {
	rs := model.RuleSet{Name: "wildcards", Behavior: "classical", Format: "text"}
	body := "DOMAIN-WILDCARD,*.example.com\nPROCESS-NAME-WILDCARD,*telegram*\nPROCESS-PATH-WILDCARD,/usr/*/curl\n"
	got, err := Expand(rs, []byte(body), "DIRECT", "")
	if err != nil || len(got) != 3 {
		t.Fatalf("mihomo 支持的 wildcard 类型被误删：%v / %q", err, got)
	}
	// 只有 URL-REGEX 的规则集在 mihomo 模式下可以安全产出空集合。
	var skipped int
	only, err := ExpandWithOptions(rs, []byte(urlRegexLine+"\n"), "DIRECT", "", ExpandOptions{OnSkip: func(SkippedRule) { skipped++ }})
	if err != nil || len(only) != 0 || skipped != 1 {
		t.Fatalf("全部过滤应返回空集合与告警：%v %q %d", err, only, skipped)
	}
}

func TestFilterProviderTextAndYAML(t *testing.T) {
	rs := model.RuleSet{Name: "ProxyMedia", Behavior: "classical", Format: "text"}
	body := []byte("# header\nDOMAIN-SUFFIX,amazonvideo.com\n" + urlRegexLine + "\nDOMAIN,example.com\n")
	before := sha256.Sum256(body)
	var skipped []SkippedRule
	out, err := FilterProvider(rs, body, CompatMihomo, func(s SkippedRule) { skipped = append(skipped, s) })
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if strings.Contains(text, "URL-REGEX") {
		t.Fatalf("过滤版仍含不支持类型：%s", text)
	}
	for _, want := range []string{"# header", "DOMAIN-SUFFIX,amazonvideo.com", "DOMAIN,example.com"} {
		if !strings.Contains(text, want) {
			t.Errorf("过滤版丢了合法内容 %q：%s", want, text)
		}
	}
	if len(skipped) != 1 || skipped[0].Line != 3 || skipped[0].Type != "URL-REGEX" {
		t.Errorf("过滤版诊断不对：%+v", skipped)
	}
	if sha256.Sum256(body) != before {
		t.Error("FilterProvider 改动了原始正文字节")
	}
	if again, _ := FilterProvider(rs, body, CompatMihomo, nil); string(again) != text {
		t.Error("同一原文过滤结果应确定可复现")
	}
	raw, _ := FilterProvider(rs, body, CompatClashPremium, nil)
	if !reflect.DeepEqual(raw, body) {
		t.Error("clash-premium 应返回原始字节")
	}

	yr := model.RuleSet{Name: "yaml广告", Behavior: "classical", Format: "yaml"}
	ybody := []byte("payload:\n  - DOMAIN-SUFFIX,ok.example\n  - " + urlRegexLine + "\n  - DST-PORT,80\n")
	yout, err := FilterProvider(yr, ybody, CompatMihomo, nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Payload []string `yaml:"payload"`
	}
	if err := yaml.Unmarshal(yout, &doc); err != nil {
		t.Fatalf("过滤版 YAML 无效：%v\n%s", err, yout)
	}
	if !reflect.DeepEqual(doc.Payload, []string{"DOMAIN-SUFFIX,ok.example", "DST-PORT,80"}) {
		t.Fatalf("过滤版 YAML payload 不对：%q", doc.Payload)
	}
}

func TestFilterProviderLeavesNonClassicalUntouched(t *testing.T) {
	cases := []model.RuleSet{
		{Name: "domain", Behavior: "domain", Format: "text"},
		{Name: "ip", Behavior: "ipcidr", Format: "yaml"},
		{Name: "mrs", Behavior: "domain", Format: "mrs"},
	}
	for _, rs := range cases {
		body := []byte{0, 1, 2, 'U', 'R', 'L', '-', 'R', 'E', 'G', 'E', 'X', '\n'}
		got, err := FilterProvider(rs, body, CompatMihomo, func(SkippedRule) { t.Errorf("%s 不应产生跳过记录", rs.Name) })
		if err != nil || !reflect.DeepEqual(got, body) {
			t.Errorf("%s/%s 应原样返回：err=%v got=%q", rs.Behavior, rs.Format, err, got)
		}
		if RequiresProviderFiltering(rs, CompatMihomo) {
			t.Errorf("%s/%s 不需要服务端过滤", rs.Behavior, rs.Format)
		}
	}
	rs := model.RuleSet{Name: "plain", Behavior: "classical", Format: "text", URL: "https://example.com/a.list"}
	if !RequiresProviderFiltering(rs, CompatMihomo) || RequiresProviderFiltering(rs, CompatClashPremium) {
		t.Error("classical 明文只在 mihomo 兼容模式需要过滤")
	}
}

// 缓存层：原始文件与索引摘要必须保持原样；过滤分发只生成输出。
func TestManagerFilteredProviderDoesNotRewriteRawCache(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource()
	url := "https://raw.githubusercontent.com/ACL4SSR/ACL4SSR/rev/Clash/ProxyMedia.list"
	body := "# 国外媒体列表\nDOMAIN-SUFFIX,amazonvideo.com\n" + urlRegexLine + "\nDOMAIN-SUFFIX,amazon.co.uk\n"
	src.set(url, body, nil)
	clock := &fakeClock{t: time.Date(2027, 1, 1, 15, 0, 0, 0, time.Local)}
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil), WithClock(clock.Now))
	rs := model.RuleSet{ID: "rs1", Name: "ProxyMedia", Behavior: "classical", Format: "text", URL: url, Interval: 86400}
	sum := m.Refresh(context.Background(), []model.RuleSet{rs}, true)
	if sum.OK != 1 {
		t.Fatalf("缓存原始正文失败：%+v", sum)
	}
	raw, ok, err := m.Content(rs)
	if err != nil || !ok || string(raw) != body {
		t.Fatalf("原始缓存不应被过滤覆盖：%v %v %q", ok, err, raw)
	}
	entryPath := filepath.Join(dir, Key(rs)+".list")
	before, _ := os.ReadFile(entryPath)
	if string(before) != body {
		t.Fatal("磁盘原始文件应与上游字节一致")
	}
	filtered, err := m.FilteredProvider(Key(rs))
	if err != nil {
		t.Fatalf("过滤分发失败：%v", err)
	}
	if strings.Contains(string(filtered), "URL-REGEX") || !strings.Contains(string(filtered), "amazon.co.uk") {
		t.Fatalf("过滤版内容不对：%s", filtered)
	}
	after, _ := os.ReadFile(entryPath)
	if string(after) != string(before) {
		t.Error("提供过滤版时改写了原始缓存文件")
	}
	if raw2, ok2, _ := m.Content(rs); !ok2 || string(raw2) != body {
		t.Error("摘要校验的原缓存被破坏")
	}
	sum2 := sha256.Sum256(raw)
	idxBytes, _ := os.ReadFile(filepath.Join(dir, "index.json"))
	if !strings.Contains(string(idxBytes), hex.EncodeToString(sum2[:])) {
		t.Error("索引里的原始摘要应保持不变")
	}
	if _, err := m.FilteredProvider("../../etc/passwd"); !errors.Is(err, ErrProviderNotFound) {
		t.Errorf("非法键不能读取文件：%v", err)
	}
	if _, err := m.FilteredProvider(strings.Repeat("0", 32)); !errors.Is(err, ErrProviderNotFound) {
		t.Errorf("未知键应不存在：%v", err)
	}
	if got := ProviderFileName(rs); got != Key(rs)+".list" {
		t.Errorf("ProviderFileName=%q", got)
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
