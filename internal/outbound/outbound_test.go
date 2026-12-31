package outbound

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseProxy(t *testing.T) {
	ok := []string{
		"http://192.168.1.2:7890",
		"https://user:pass@proxy.example.com:8443/",
		"socks5://user:p%40ss@127.0.0.1:1080",
		"socks5h://[2001:db8::1]:1080",
	}
	for _, raw := range ok {
		u, err := ParseProxy(raw)
		if err != nil || u == nil {
			t.Errorf("ParseProxy(%q) 应通过，实际 %v / %v", raw, u, err)
		}
	}
	if u, err := ParseProxy("   "); err != nil || u != nil {
		t.Errorf("空地址应表示不使用代理：%v / %v", u, err)
	}
	bad := []string{
		"192.168.1.2:7890",
		"ftp://127.0.0.1:21",
		"http://",
		"http://127.0.0.1:70000",
		"http://127.0.0.1:7890/path",
		"http://127.0.0.1:7890?x=1",
		"http://127.0.0.1:abc",
	}
	for _, raw := range bad {
		if _, err := ParseProxy(raw); err == nil {
			t.Errorf("ParseProxy(%q) 应报错", raw)
		}
	}
}

// newForwardProxy 起一个最小的 HTTP 正向代理，只处理明文 HTTP 目标，供测试用。
func newForwardProxy(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	direct := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 3 * time.Second}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL == nil || !r.URL.IsAbs() {
			http.Error(w, "not a proxy request", http.StatusBadRequest)
			return
		}
		hits.Add(1)
		if r.Header.Get("X-Test") != "keep" {
			http.Error(w, "request header lost", http.StatusBadRequest)
			return
		}
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, r.URL.String(), nil)
		resp, err := direct.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
}

func getVia(t *testing.T, target string) (*http.Response, string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test", "keep")
	return Do(context.Background(), 3*time.Second, req)
}

func TestDoPrefersProxyThenFallsBackDirect(t *testing.T) {
	t.Cleanup(func() { _ = Configure("") })
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "subscription-body")
	}))
	defer target.Close()
	var hits atomic.Int32
	proxy := newForwardProxy(t, &hits)

	if err := Configure(proxy.URL); err != nil {
		t.Fatalf("Configure：%v", err)
	}
	resp, route, err := getVia(t, target.URL)
	if err != nil {
		t.Fatalf("经代理请求失败：%v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if route != RouteProxy || string(body) != "subscription-body" || hits.Load() != 1 {
		t.Fatalf("应经代理成功：route=%q body=%q hits=%d", route, body, hits.Load())
	}
	if !Enabled() || ProxyHost() == "" || strings.Contains(ProxyHost(), "@") {
		t.Errorf("代理状态不对：enabled=%v host=%q", Enabled(), ProxyHost())
	}

	// 关掉代理服务器：先尝试代理失败，再直连成功，结果为 direct。
	proxy.Close()
	resp, route, err = getVia(t, target.URL)
	if err != nil {
		t.Fatalf("代理坏掉后应能直连回退：%v", err)
	}
	resp.Body.Close()
	if route != RouteDirect {
		t.Errorf("代理失败后路线 = %q，期望 direct", route)
	}

	// 清空配置后只走直连，不再碰已经坏掉的代理。
	if err := Configure(""); err != nil {
		t.Fatal(err)
	}
	resp, route, err = getVia(t, target.URL)
	if err != nil {
		t.Fatalf("关闭代理后应能直连：%v", err)
	}
	resp.Body.Close()
	if route != RouteDirect || Enabled() {
		t.Errorf("关闭代理后仍标记使用代理：route=%q enabled=%v", route, Enabled())
	}
}

// 两条路都不通时，错误要分别说明，且绝不能带出代理密码。
func TestDoBothFailRedactsPassword(t *testing.T) {
	t.Cleanup(func() { _ = Configure("") })
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	secret := "v3ry-s3cret-pw"
	u, _ := url.Parse("http://alice:" + secret + "@127.0.0.1:1")
	if err := Configure(u.String()); err != nil {
		t.Fatal(err)
	}
	resp, route, err := getVia(t, deadURL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || route != "" {
		t.Fatalf("两条路都不通应报错：route=%q err=%v", route, err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "加速代理失败") || !strings.Contains(msg, "直连失败") {
		t.Errorf("错误应分别说明代理与直连两条路：%s", msg)
	}
	if strings.Contains(msg, secret) || strings.Contains(msg, "alice:"+secret) {
		t.Errorf("错误泄露了代理密码：%s", msg)
	}
	re, ok := err.(*RequestError)
	if !ok || len(re.Attempts) != 2 {
		t.Errorf("应记录两次尝试：%#v", err)
	}
	if strings.Contains(Redact("bad alice:"+secret+"@host"), secret) {
		t.Error("Redact 未遮住密码")
	}
}

func TestConfigureRejectsBadAddressWithoutChangingCurrent(t *testing.T) {
	t.Cleanup(func() { _ = Configure("") })
	if err := Configure("http://127.0.0.1:7890"); err != nil {
		t.Fatal(err)
	}
	if err := Configure("ftp://127.0.0.1:21"); err == nil {
		t.Fatal("不支持的协议应报错")
	}
	if !Enabled() || ProxyHost() != "127.0.0.1:7890" {
		t.Errorf("校验失败不应改坏已有配置：enabled=%v host=%q", Enabled(), ProxyHost())
	}
}

func TestDoFallsBackWhenProxyItselfReturnsGatewayError(t *testing.T) {
	t.Cleanup(func() { _ = Configure("") })
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok-direct")
	}))
	defer target.Close()
	badProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
	}))
	defer badProxy.Close()
	if err := Configure(badProxy.URL); err != nil {
		t.Fatal(err)
	}
	resp, route, err := getVia(t, target.URL)
	if err != nil {
		t.Fatalf("代理返回 503 后应回退直连：%v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if route != RouteDirect || string(body) != "ok-direct" {
		t.Fatalf("应直连成功：route=%q body=%q", route, body)
	}
	// 没有配置代理时，目标自己返回 5xx 原样交给调用方，不吞成网络错误。
	if err := Configure(""); err != nil {
		t.Fatal(err)
	}
	failTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "target down", http.StatusBadGateway)
	}))
	defer failTarget.Close()
	resp, route, err = getVia(t, failTarget.URL)
	if err != nil || resp.StatusCode != http.StatusBadGateway || route != RouteDirect {
		t.Fatalf("目标自身 502 应原样返回：resp=%v route=%q err=%v", resp, route, err)
	}
	resp.Body.Close()
}

func TestProxySelfCheckOnlyUsesProxyAndHidesPassword(t *testing.T) {
	t.Cleanup(func() { _ = Configure("") })
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	var hits atomic.Int32
	direct := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 2 * time.Second}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		resp, err := direct.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
	}))
	defer proxy.Close()
	raw := strings.Replace(proxy.URL, "http://", "http://user:pw-secret@", 1)
	res := TestProxy(context.Background(), raw, target.URL, 2*time.Second)
	if !res.OK || res.Host == "" || res.Error != "" || hits.Load() == 0 {
		t.Fatalf("经可用代理自检应通过：%+v hits=%d", res, hits.Load())
	}
	if strings.Contains(res.Host, "pw-secret") || strings.Contains(res.Host, "user") {
		t.Errorf("探测结果泄露了账号密码：%+v", res)
	}
	bad := TestProxy(context.Background(), "http://user:pw-secret@127.0.0.1:1", target.URL, time.Second)
	if bad.OK || bad.Error == "" || strings.Contains(bad.Error, "pw-secret") {
		t.Fatalf("不可达代理应失败且不泄露密码：%+v", bad)
	}
	if empty := TestProxy(context.Background(), "", target.URL, time.Second); empty.OK || empty.Error == "" {
		t.Errorf("空地址应提示：%+v", empty)
	}
	// 自检不能偷偷改动正在生效的配置。
	if Enabled() {
		t.Error("TestProxy 不应修改全局配置")
	}
}
