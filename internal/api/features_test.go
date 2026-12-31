package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"towerdocker/internal/model"
	"towerdocker/internal/outbound"
	"towerdocker/internal/ruleset"
	"towerdocker/internal/store"
)

func newAPIStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("打开存储：%v", err)
	}
	return st
}

func doJSON(t *testing.T, srv http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func seedInlineAPI(t *testing.T) (*store.Store, *ruleset.Manager, []byte) {
	t.Helper()
	st := newAPIStore(t)
	body := []byte("# 样例规则\nDOMAIN-KEYWORD,admarvel\nDOMAIN-SUFFIX,ads.example\nIP-CIDR,10.0.0.0/8,no-resolve\n")
	if err := st.Update(func(s *model.State) error {
		s.Subs = []model.Subscription{{ID: "s1", Name: "样例", Nodes: []model.Proxy{{"name": "节点A", "type": "ss", "server": "192.0.2.1", "port": 8388, "cipher": "aes-128-gcm", "password": "pw"}}}}
		s.Groups = []model.Group{{ID: "g1", Name: "节点选择", Type: "select", Members: []string{"$nodes", "DIRECT"}}}
		s.RuleSets = []model.RuleSet{{ID: "rs1", Name: "广告", Behavior: "classical", Format: "text", URL: "https://rules.example/BanAD.list", Path: "./ruleset/广告.list", Interval: 86400}}
		s.Rules = []model.Rule{
			{ID: "r0", Type: "DOMAIN-SUFFIX", Value: "manual.example", Target: "节点选择", Position: "g1"},
			{ID: "r1", Type: "RULE-SET", Value: "广告", Target: "REJECT", Position: "g1"},
		}
		s.Settings.Title = "航标"
		s.Settings.InlineRules = true
		return nil
	}); err != nil {
		t.Fatalf("写入初始状态：%v", err)
	}
	fetch := func(ctx context.Context, raw string) ([]byte, string, error) {
		return append([]byte(nil), body...), "", nil
	}
	m, err := ruleset.Open(filepath.Join(t.TempDir(), "ruleset"), ruleset.WithFetcher(fetch), ruleset.WithPrepare(nil))
	if err != nil {
		t.Fatalf("打开规则缓存：%v", err)
	}
	return st, m, body
}

func TestInlineRulesAPIEndToEnd(t *testing.T) {
	st, cache, rawRules := seedInlineAPI(t)
	srv := New(st, nil, cache)

	// 开关已打开但尚未取回内容：预览、下载、订阅都必须明确 503，不能退回外链。
	for _, target := range []string{"/api/export?format=clash", "/sub?target=clash"} {
		rec := doJSON(t, srv, http.MethodGet, target, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s 缺缓存应返回 503，实际 %d：%s", target, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "广告") || strings.Contains(rec.Body.String(), "rule-providers") {
			t.Errorf("%s 错误应指出规则集名称且不含外链配置：%s", target, rec.Body.String())
		}
	}

	// 状态接口显示未缓存且尚未就绪。
	rec := doJSON(t, srv, http.MethodGet, "/api/rulesets/cache", nil)
	if rec.Code != 200 {
		t.Fatalf("cache 状态码 = %d", rec.Code)
	}
	var before rulesCacheResp
	if err := json.Unmarshal(rec.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before.AllOK || before.Total != 1 || before.Needed != 1 || before.Ready != 0 || len(before.Items) != 1 || before.Items[0].Cached {
		t.Fatalf("初始缓存状态不对：%+v", before)
	}

	// 手动刷新：通过真实 API 走 Manager、落盘并返回逐项状态。
	rec = doJSON(t, srv, http.MethodPost, "/api/rulesets/refresh", nil)
	if rec.Code != 200 {
		t.Fatalf("refresh 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	var refreshed struct {
		rulesCacheResp
		Summary ruleset.RefreshSummary `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refreshed); err != nil {
		t.Fatalf("解析刷新响应：%v / %s", err, rec.Body.String())
	}
	if refreshed.Summary.OK != 1 || refreshed.Summary.Failed != 0 || !refreshed.AllOK || refreshed.Ready != 1 {
		t.Fatalf("刷新后状态不对：%+v", refreshed)
	}
	it := refreshed.Items[0]
	if !it.Cached || it.Bytes != len(rawRules) || it.Rules != 3 || it.FetchedAt == "" || !it.InlineSupported {
		t.Fatalf("条目状态不对：%+v", it)
	}

	// 预览返回实际规则正文，不再有 rule-providers / RULE-SET 引用。
	rec = doJSON(t, srv, http.MethodGet, "/api/export?format=clash", nil)
	if rec.Code != 200 {
		t.Fatalf("内置导出状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	var exported struct {
		Body        string   `json:"body"`
		Filename    string   `json:"filename"`
		Warnings    []string `json:"warnings"`
		Bytes       int      `json:"bytes"`
		InlineRules bool     `json:"inlineRules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if !exported.InlineRules || exported.Bytes != len(exported.Body) || exported.Filename != "航标.yaml" {
		t.Errorf("导出元信息不对：%+v", exported)
	}
	for _, want := range []string{
		"DOMAIN-SUFFIX,manual.example", "DOMAIN-KEYWORD,admarvel,REJECT", "DOMAIN-SUFFIX,ads.example,REJECT", "IP-CIDR,10.0.0.0/8,REJECT,no-resolve",
	} {
		if !strings.Contains(exported.Body, want) {
			t.Errorf("内置配置缺少展开后的规则 %q", want)
		}
	}
	if strings.Contains(exported.Body, "rule-providers") || strings.Contains(exported.Body, "RULE-SET") {
		t.Error("内置配置仍包含 rule-providers 或 RULE-SET 引用")
	}
	// 原手动规则仍在原位置之前，内联规则位于 manual 和 MATCH 之间。
	if a, b, c := strings.Index(exported.Body, "DOMAIN-SUFFIX,manual.example"), strings.Index(exported.Body, "DOMAIN-KEYWORD,admarvel"), strings.LastIndex(exported.Body, "MATCH,"); !(a > 0 && a < b && b < c) {
		t.Errorf("内置后的规则位置不对：manual=%d ad=%d match=%d", a, b, c)
	}

	// 订阅与下载必须与预览是同一份文字。
	subRec := doJSON(t, srv, http.MethodGet, "/sub?target=clash", nil)
	if subRec.Code != 200 || subRec.Body.String() != exported.Body {
		t.Errorf("订阅正文与预览不一致：code=%d len=%d vs %d", subRec.Code, subRec.Body.Len(), len(exported.Body))
	}
	if ct := subRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("订阅 Content-Type = %q", ct)
	}
	dl := doJSON(t, srv, http.MethodGet, "/api/export?format=clash&download=1", nil)
	if dl.Code != 200 || dl.Body.String() != exported.Body {
		t.Errorf("下载正文与预览不一致：code=%d len=%d vs %d", dl.Code, dl.Body.Len(), len(exported.Body))
	}
	// 小火箭走同一套内置规则。
	sr := doJSON(t, srv, http.MethodGet, "/api/export?format=shadowrocket", nil)
	if sr.Code != 200 {
		t.Fatalf("小火箭内置导出失败：%d %s", sr.Code, sr.Body.String())
	}
	var srExp struct {
		Body string `json:"body"`
	}
	_ = json.Unmarshal(sr.Body.Bytes(), &srExp)
	if strings.Contains(srExp.Body, "rule-providers") || strings.Contains(srExp.Body, "RULE-SET") || !strings.Contains(srExp.Body, "DOMAIN-KEYWORD,admarvel") {
		t.Error("小火箭内置导出内容不对")
	}
	// PassWall 仍只发节点。
	if pw := doJSON(t, srv, http.MethodGet, "/api/export?format=passwall", nil); pw.Code != 200 {
		t.Errorf("PassWall 导出被内置开关影响：%d %s", pw.Code, pw.Body.String())
	}

	// 关闭开关立即恢复外链方式，不需要清理缓存。
	if err := st.Update(func(s *model.State) error { s.Settings.InlineRules = false; return nil }); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, srv, http.MethodGet, "/api/export?format=clash", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &exported)
	if rec.Code != 200 || !strings.Contains(exported.Body, "rule-providers:") || !strings.Contains(exported.Body, "RULE-SET,广告") || exported.InlineRules {
		t.Errorf("关闭开关后应恢复旧的引用方式：code=%d inline=%v", rec.Code, exported.InlineRules)
	}
}

func TestProxySettingValidationAndTestEndpoint(t *testing.T) {
	t.Cleanup(func() { _ = outbound.Configure("") })
	st := newAPIStore(t)
	srv := New(st, nil, nil)

	bad := doJSON(t, srv, http.MethodPut, "/api/state", map[string]any{"settings": map[string]any{"pullProxy": "ftp://127.0.0.1:21"}})
	if bad.Code != 400 || !strings.Contains(bad.Body.String(), "加速代理") {
		t.Fatalf("非法代理应 400：%d %s", bad.Code, bad.Body.String())
	}
	if outbound.Enabled() || st.Get().Settings.PullProxy != "" {
		t.Error("校验失败不应生效或写入状态")
	}

	good := doJSON(t, srv, http.MethodPut, "/api/state", map[string]any{"settings": map[string]any{"pullProxy": "http://alice:secret-pw@127.0.0.1:7890"}})
	if good.Code != 200 {
		t.Fatalf("合法代理保存失败：%d %s", good.Code, good.Body.String())
	}
	if !outbound.Enabled() || outbound.ProxyHost() != "127.0.0.1:7890" {
		t.Errorf("保存后应立即生效且状态不含密码：enabled=%v host=%q", outbound.Enabled(), outbound.ProxyHost())
	}
	if st.Get().Settings.PullProxy == "" {
		t.Error("代理配置应随设置持久化")
	}
	// 设置页保存其它内容时不清掉代理。
	again := doJSON(t, srv, http.MethodPut, "/api/state", map[string]any{"settings": map[string]any{"pullProxy": "http://alice:secret-pw@127.0.0.1:7890", "title": "新名字"}})
	if again.Code != 200 || st.Get().Settings.Title != "新名字" || !outbound.Enabled() {
		t.Errorf("再次保存设置后代理应保持：%d enabled=%v", again.Code, outbound.Enabled())
	}

	if rec := doJSON(t, srv, http.MethodPost, "/api/proxy/test", map[string]any{"proxy": "ftp://bad"}); rec.Code != 400 {
		t.Errorf("测试接口非法地址应400：%d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, srv, http.MethodPost, "/api/proxy/test", map[string]any{"proxy": "http://alice:secret-pw@127.0.0.1:1"})
	if rec.Code != 200 {
		t.Fatalf("测试接口状态码 = %d %s", rec.Code, rec.Body.String())
	}
	var probe outbound.ProbeResult
	_ = json.Unmarshal(rec.Body.Bytes(), &probe)
	if probe.OK || probe.Error == "" || strings.Contains(probe.Error, "secret-pw") || strings.Contains(rec.Body.String(), "secret-pw") {
		t.Fatalf("不可达代理应失败且不泄露密码：body=%s", rec.Body.String())
	}
}

// 订阅的网络拉取真的经过设置里的代理；代理坏掉后自动直连并更新实际路线。
func TestSubscriptionPullUsesProxyAndReportsRoute(t *testing.T) {
	t.Cleanup(func() { _ = outbound.Configure("") })
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "trojan://pw@tj.example.com:443#via-proxy\n")
	}))
	defer target.Close()
	// 最小明文 HTTP 正向代理。
	direct := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 3 * time.Second}
	var hits int
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL == nil || !r.URL.IsAbs() {
			http.Error(w, "not proxy", 400)
			return
		}
		hits++
		resp, err := direct.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
	if err := outbound.Configure(proxy.URL); err != nil {
		t.Fatal(err)
	}
	st := newAPIStore(t)
	srv := New(st, nil, nil)
	rec := doJSON(t, srv, http.MethodPost, "/api/subs", map[string]any{"url": target.URL, "name": "测试机场"})
	if rec.Code != 200 {
		t.Fatalf("经代理添加订阅失败：%d %s", rec.Code, rec.Body.String())
	}
	cur := st.Get()
	if len(cur.Subs) != 1 || cur.Subs[0].LastRoute != outbound.RouteProxy || hits != 1 {
		t.Fatalf("首次订阅应经代理成功：subs=%+v hits=%d", cur.Subs, hits)
	}
	// 停掉代理，手动全部刷新：回退直连成功，并如实记录 direct。
	proxy.CloseClientConnections()
	proxy.Close()
	rec = doJSON(t, srv, http.MethodPost, "/api/subs/refresh", nil)
	if rec.Code != 200 {
		t.Fatalf("代理坏后全部刷新失败：%d %s", rec.Code, rec.Body.String())
	}
	cur = st.Get()
	if cur.Subs[0].LastRoute != outbound.RouteDirect || cur.Subs[0].Error != "" || hits != 1 {
		t.Fatalf("代理坏后应直连成功并记录 direct：%+v hits=%d", cur.Subs[0], hits)
	}
}
