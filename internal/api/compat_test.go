package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
	"towerdocker/internal/ruleset"
	"towerdocker/internal/store"
)

const apiURLRegex = `URL-REGEX,^https?:\/\/www\.amazon\.com\/(Amazon-Video|gp\/video)\/`

func seedCompatAPI(t *testing.T) (*Server, *ruleset.Manager, *store.Store, model.RuleSet, []byte) {
	t.Helper()
	st := newAPIStore(t)
	raw := []byte("# 国外媒体列表\nDOMAIN-SUFFIX,amazonvideo.com\nDOMAIN-SUFFIX,media-amazon.com\n" + apiURLRegex + "\nDOMAIN-SUFFIX,amazon.co.uk\nDOMAIN-SUFFIX,pv-cdn.net\n")
	rs := model.RuleSet{ID: "rs1", Name: "ProxyMedia", Behavior: "classical", Format: "text", URL: "https://raw.githubusercontent.com/ACL4SSR/ACL4SSR/a901/Clash/ProxyMedia.list", Path: "./ruleset/ProxyMedia.list", Interval: 86400}
	if err := st.Update(func(s *model.State) error {
		s.Subs = []model.Subscription{{ID: "s1", Nodes: []model.Proxy{{"name": "节点A", "type": "ss", "server": "192.0.2.1", "port": 8388, "cipher": "aes-128-gcm", "password": "pw"}}}}
		s.Groups = []model.Group{
			{ID: "g1", Name: "🌍 国外媒体", Type: "select", Members: []string{"节点A", "DIRECT"}},
			{ID: "g2", Name: "节点选择", Type: "select", Members: []string{"节点A", "DIRECT"}},
		}
		s.RuleSets = []model.RuleSet{rs}
		s.Rules = []model.Rule{
			{ID: "r0", Type: "DOMAIN-SUFFIX", Value: "manual-before.example", Target: "节点选择", Position: "g2"},
			{ID: "r1", Type: "RULE-SET", Value: "ProxyMedia", Target: "🌍 国外媒体", Position: "g1"},
			{ID: "r2", Type: "RULE-SET", Value: "ProxyMedia", Target: "节点选择", Position: "g2"},
		}
		s.Settings.Title = "航标"
		s.Settings.InlineRules = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fetch := func(ctx context.Context, rawURL string) ([]byte, string, error) {
		return append([]byte(nil), raw...), "", nil
	}
	m, err := ruleset.Open(filepath.Join(t.TempDir(), "ruleset"), ruleset.WithFetcher(fetch), ruleset.WithPrepare(nil))
	if err != nil {
		t.Fatal(err)
	}
	if sum := m.Refresh(context.Background(), st.Get().RuleSets, true); sum.OK != 1 {
		t.Fatalf("准备原始缓存失败：%+v", sum)
	}
	return New(st, nil, m), m, st, rs, raw
}

func providerURLFromYAML(t *testing.T, body string) string {
	t.Helper()
	var doc struct {
		Providers map[string]struct {
			URL string `yaml:"url"`
		} `yaml:"rule-providers"`
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("订阅 YAML 无法解析：%v", err)
	}
	return doc.Providers["ProxyMedia"].URL
}

// 非内置(rule-providers)模式下，默认 mihomo 兼容生成过滤版并提供本机下载；
// 原始缓存、摘要和 clash-premium 原始输出都不受影响。
func TestCompatProviderModeHTTP(t *testing.T) {
	srv, m, _, rs, raw := seedCompatAPI(t)

	// 默认不带 compat，等价 mihomo。
	rec := doJSON(t, srv, http.MethodGet, "/sub?target=clash", nil)
	if rec.Code != 200 {
		t.Fatalf("默认订阅失败：%d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Hangbiao-Compat"); got != ruleset.CompatMihomo {
		t.Errorf("默认兼容头=%q", got)
	}
	if strings.Contains(rec.Body.String(), "URL-REGEX") {
		t.Error("rule-providers 订阅本身不应含 URL-REGEX")
	}
	localURL := providerURLFromYAML(t, rec.Body.String())
	wantURL := "http://example.com/ruleset/" + ruleset.ProviderFileName(rs)
	if localURL != wantURL {
		t.Fatalf("provider URL=%q，期望本机过滤版 %q", localURL, wantURL)
	}
	u, err := url.Parse(localURL)
	if err != nil {
		t.Fatal(err)
	}

	// 客户端实际下载过滤版：不含 URL-REGEX，合法 Amazon 域名规则仍在。
	got := doJSON(t, srv, http.MethodGet, u.Path, nil)
	if got.Code != 200 {
		t.Fatalf("获取过滤版 provider 失败：%d %s", got.Code, got.Body.String())
	}
	text := got.Body.String()
	if strings.Contains(text, "URL-REGEX") || strings.Contains(text, "Amazon-Video") {
		t.Fatalf("客户端拿到的 provider 仍含不支持规则：\n%s", text)
	}
	for _, want := range []string{"# 国外媒体列表", "DOMAIN-SUFFIX,amazonvideo.com", "DOMAIN-SUFFIX,media-amazon.com", "DOMAIN-SUFFIX,amazon.co.uk", "DOMAIN-SUFFIX,pv-cdn.net"} {
		if !strings.Contains(text, want) {
			t.Errorf("过滤版丢失合法内容 %q", want)
		}
	}
	etag := got.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(got.Header().Get("Content-Type"), "text/plain") || got.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Errorf("过滤版响应头不对：ETag=%q CT=%q Cache=%q", etag, got.Header().Get("Content-Type"), got.Header().Get("Cache-Control"))
	}
	// HEAD、If-None-Match、非法方法与未知键。
	headReq := httptest.NewRequest(http.MethodHead, u.Path, nil)
	head := httptest.NewRecorder()
	srv.ServeHTTP(head, headReq)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
		t.Errorf("HEAD 响应不对：code=%d len=%d etag=%q", head.Code, head.Body.Len(), head.Header().Get("ETag"))
	}
	condReq := httptest.NewRequest(http.MethodGet, u.Path, nil)
	condReq.Header.Set("If-None-Match", etag)
	cond := httptest.NewRecorder()
	srv.ServeHTTP(cond, condReq)
	if cond.Code != http.StatusNotModified || cond.Body.Len() != 0 {
		t.Errorf("If-None-Match 应返回304：%d len=%d", cond.Code, cond.Body.Len())
	}
	if post := doJSON(t, srv, http.MethodPost, u.Path, nil); post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST 应405：%d", post.Code)
	}
	if unknown := doJSON(t, srv, http.MethodGet, "/ruleset/"+strings.Repeat("0", 32)+".list", nil); unknown.Code != http.StatusNotFound {
		t.Errorf("未知键应404：%d", unknown.Code)
	}

	// 原始缓存文件与 Content 仍是完整原文，带 URL-REGEX 且摘要校验通过。
	rawAgain, ok, err := m.Content(rs)
	if err != nil || !ok || string(rawAgain) != string(raw) || !strings.Contains(string(rawAgain), "URL-REGEX") {
		t.Fatalf("过滤分发污染了原始缓存：ok=%v err=%v body=%q", ok, err, rawAgain)
	}

	// clash-premium 保留原始上游 URL，不要求本地过滤版。
	premium := doJSON(t, srv, http.MethodGet, "/sub?target=clash&compat=clash-premium", nil)
	if premium.Code != 200 || premium.Header().Get("X-Hangbiao-Compat") != ruleset.CompatClashPremium {
		t.Fatalf("clash-premium 订阅失败：%d %v", premium.Code, premium.Header())
	}
	rawURL := providerURLFromYAML(t, premium.Body.String())
	if strings.Contains(rawURL, "/ruleset/") || !strings.Contains(rawURL, rs.URL) {
		t.Errorf("clash-premium 应保留原始上游 URL：%q", rawURL)
	}
	bad := doJSON(t, srv, http.MethodGet, "/sub?target=clash&compat=unknown", nil)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "不支持的兼容模式") {
		t.Errorf("非法 compat 应400：%d %s", bad.Code, bad.Body.String())
	}
}

// 全内联模式：预览、下载、订阅默认过滤；提示带规则集名、行号、原文；
// preview 与 /sub 完全一致；切到 clash-premium 则原样保留 URL-REGEX。
func TestCompatInlineModeHTTPAndWarnings(t *testing.T) {
	srv, m, st, rs, raw := seedCompatAPI(t)
	// 开启全内联。
	if err := st.Update(func(s *model.State) error {
		s.Settings.InlineRules = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, srv, http.MethodGet, "/api/export?format=clash", nil)
	if rec.Code != 200 {
		t.Fatalf("mihomo 内联导出失败：%d %s", rec.Code, rec.Body.String())
	}
	var exp struct {
		Body     string   `json:"body"`
		Bytes    int      `json:"bytes"`
		Warnings []string `json:"warnings"`
		Compat   string   `json:"compat"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Compat != ruleset.CompatMihomo || exp.Bytes != len(exp.Body) {
		t.Errorf("导出元信息不对：compat=%q bytes=%d len=%d", exp.Compat, exp.Bytes, len(exp.Body))
	}
	if strings.Contains(exp.Body, "URL-REGEX") || strings.Contains(exp.Body, "Amazon-Video") || strings.Contains(exp.Body, "rule-providers") {
		t.Fatal("默认内联订阅仍含 URL-REGEX 或 rule-providers")
	}
	for _, want := range []string{
		"DOMAIN-SUFFIX,amazonvideo.com,", "DOMAIN-SUFFIX,media-amazon.com,", "DOMAIN-SUFFIX,amazon.co.uk,", "DOMAIN-SUFFIX,pv-cdn.net,",
	} {
		if strings.Count(exp.Body, want) != 2 { // ProxyMedia 被两个组各引用一次，两次都展开
			t.Errorf("合法 Amazon 域名规则 %q 应展开两次，实际 %d", want, strings.Count(exp.Body, want))
		}
	}
	// 两个引用位置都跳过同一行，但提示/日志只记一条。
	if len(exp.Warnings) != 1 {
		t.Fatalf("应只有一条过滤提示：%v", exp.Warnings)
	}
	for _, want := range []string{"URL-REGEX", "ProxyMedia", "第 4 行", "Amazon-Video"} {
		if !strings.Contains(exp.Warnings[0], want) {
			t.Errorf("提示缺少 %q：%s", want, exp.Warnings[0])
		}
	}
	// /sub 与预览一致。
	sub := doJSON(t, srv, http.MethodGet, "/sub?target=clash", nil)
	if sub.Code != 200 || sub.Body.String() != exp.Body {
		t.Errorf("/sub 与预览不一致：code=%d len=%d/%d", sub.Code, sub.Body.Len(), len(exp.Body))
	}
	if sub.Header().Get("X-Hangbiao-Compat") != ruleset.CompatMihomo {
		t.Errorf("内联订阅默认兼容头=%q", sub.Header().Get("X-Hangbiao-Compat"))
	}
	// clash-premium 保留原规则。
	rawRec := doJSON(t, srv, http.MethodGet, "/api/export?format=clash&compat=clash-premium", nil)
	if rawRec.Code != 200 {
		t.Fatalf("premium 导出失败：%d %s", rawRec.Code, rawRec.Body.String())
	}
	var rawExp struct {
		Body     string   `json:"body"`
		Warnings []string `json:"warnings"`
		Compat   string   `json:"compat"`
	}
	_ = json.Unmarshal(rawRec.Body.Bytes(), &rawExp)
	if rawExp.Compat != ruleset.CompatClashPremium || !strings.Contains(rawExp.Body, "URL-REGEX") || !strings.Contains(rawExp.Body, "Amazon-Video") {
		t.Errorf("clash-premium 应保留 URL-REGEX 及目标组：compat=%q", rawExp.Compat)
	}
	var rawDoc map[string]any
	if err := yaml.Unmarshal([]byte(rawExp.Body), &rawDoc); err != nil {
		t.Fatal(err)
	}
	foundRaw := false
	rawRules, _ := rawDoc["rules"].([]any)
	for _, item := range rawRules {
		line, _ := item.(string)
		if strings.HasPrefix(line, "URL-REGEX,") && strings.HasSuffix(line, ",🌍 国外媒体") {
			foundRaw = true
		}
	}
	if !foundRaw {
		t.Error("clash-premium 中 URL-REGEX 应保留原策略目标 🌍 国外媒体")
	}
	if strings.Contains(strings.Join(rawExp.Warnings, "\n"), "URL-REGEX") {
		t.Errorf("clash-premium 不应出现过滤提示：%v", rawExp.Warnings)
	}
	if bad := doJSON(t, srv, http.MethodGet, "/api/export?format=clash&compat=bad", nil); bad.Code != 400 {
		t.Errorf("非法 compat 导出应400：%d", bad.Code)
	}
	// 原始缓存仍完整。
	if got, ok, err := m.Content(rs); !ok || err != nil || string(got) != string(raw) {
		t.Error("内联过滤不应修改原始缓存")
	}
}
