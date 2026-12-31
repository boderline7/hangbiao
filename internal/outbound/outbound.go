// Package outbound 统一管理航标自己出网时使用的 HTTP 客户端。
//
// 用户可以在设置里填写一个拉取加速代理（HTTP / HTTPS / SOCKS5）。配置后所有
// 由服务端发起的拉取都先走代理，代理这次不通时再按原来的方式直连重试；
// 这样代理临时故障不会让订阅刷新整体失败。已经下发到客户端的节点不经过这里。
package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// RouteProxy 表示本次请求经用户配置的加速代理完成。
	RouteProxy = "proxy"
	// RouteDirect 表示本次请求没有经加速代理（未配置或代理失败后的直连重试）。
	RouteDirect = "direct"
)

// snapshot 是一份不可变的出站配置；Configure 切换配置时整体替换。
type snapshot struct {
	proxy    *url.URL
	proxyTr  *http.Transport
	directTr *http.Transport
	display  string
	secrets  []string
}

var (
	mu  sync.RWMutex
	cur = newSnapshot(nil)
)

func newSnapshot(proxy *url.URL) *snapshot {
	s := &snapshot{proxy: proxy, directTr: newTransport(nil), secrets: proxySecrets(proxy)}
	if proxy != nil {
		s.proxyTr = newTransport(proxy)
		s.display = proxy.Host
	}
	return s
}

func newTransport(proxy *url.URL) *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
	}
	return tr
}

func proxySecrets(proxy *url.URL) []string {
	if proxy == nil || proxy.User == nil {
		return nil
	}
	var out []string
	add := func(v string) {
		if v != "" {
			out = append(out, v)
		}
	}
	if pass, ok := proxy.User.Password(); ok {
		add(pass)
		add(url.QueryEscape(pass))
		add(url.PathEscape(pass))
		add(proxy.User.String())
	}
	return out
}

// ParseProxy 校验用户填写的加速代理地址。空串表示不使用代理。
// 只接受 http / https / socks5 / socks5h，地址里可以带账号密码。
func ParseProxy(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("加速代理地址格式不对，请按 http://地址:端口 或 socks5://地址:端口 的格式填写")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("不支持的加速代理类型，目前支持 HTTP、HTTPS 和 SOCKS5")
	}
	if u.Hostname() == "" {
		return nil, errors.New("加速代理地址缺少主机名或 IP，例如 http://192.168.1.2:7890")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("加速代理端口必须是 1 到 65535 之间的数字")
		}
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("加速代理地址只填到端口即可，不要带路径、查询参数或 # 后面的内容")
	}
	u.Path = ""
	return u, nil
}

// Configure 应用新的加速代理配置；传空串即恢复纯直连。立即对后续请求生效。
func Configure(raw string) error {
	u, err := ParseProxy(raw)
	if err != nil {
		return err
	}
	next := newSnapshot(u)
	mu.Lock()
	old := cur
	cur = next
	mu.Unlock()
	if old != nil {
		if old.proxyTr != nil {
			old.proxyTr.CloseIdleConnections()
		}
		if old.directTr != nil {
			old.directTr.CloseIdleConnections()
		}
	}
	return nil
}

func current() *snapshot {
	mu.RLock()
	s := cur
	mu.RUnlock()
	return s
}

// Enabled 报告当前是否配置了加速代理。
func Enabled() bool { return current().proxy != nil }

// ProxyHost 返回不含账号密码的代理主机:端口，供界面状态展示。
func ProxyHost() string { return current().display }

// Attempt 记录一次出网尝试走的是哪条路以及失败原因（已脱敏）。
type Attempt struct {
	Route string
	Err   error
}

// RequestError 表示代理（若启用）和直连都没有拿到可用的 HTTP 响应。
type RequestError struct {
	Attempts []Attempt
}

func (e *RequestError) Error() string {
	parts := make([]string, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		label := "直连"
		if a.Route == RouteProxy {
			label = "加速代理"
		}
		parts = append(parts, label+"失败："+a.Err.Error())
	}
	return strings.Join(parts, "；")
}

// Do 发送一个只含 GET/HEAD 等无请求体语义的请求。proto 只作为模板，
// 每条路线都会 Clone 出独立请求。返回的 Response 由调用方负责关闭 Body。
//
// 网络层错误，以及代理自身常见的拒绝/网关错误（407、502、503、504）才换下
// 一条路线；目标网站自己返回的 4xx 等原样交给调用方处理，避免把目标拒绝误判
// 成代理坏了。
func Do(ctx context.Context, timeout time.Duration, proto *http.Request) (*http.Response, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	snap := current()
	routes := []string{RouteDirect}
	if snap.proxy != nil {
		routes = []string{RouteProxy, RouteDirect}
	}
	var attempts []Attempt
	for _, route := range routes {
		req := proto.Clone(ctx)
		tr := snap.directTr
		if route == RouteProxy {
			tr = snap.proxyTr
		}
		client := &http.Client{Transport: tr, Timeout: timeout}
		resp, err := client.Do(req)
		if err == nil && route == RouteProxy {
			switch resp.StatusCode {
			case http.StatusProxyAuthRequired:
				resp.Body.Close()
				err = errors.New("代理认证失败（HTTP 407），请检查用户名和密码")
			case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				resp.Body.Close()
				err = fmt.Errorf("代理通道返回 HTTP %d", resp.StatusCode)
			}
		}
		if err == nil {
			return resp, route, nil
		}
		attempts = append(attempts, Attempt{Route: route, Err: errors.New(snap.redact(err.Error()))})
	}
	return nil, "", &RequestError{Attempts: attempts}
}

func (s *snapshot) redact(msg string) string {
	for _, secret := range s.secrets {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	return msg
}

// Redact 把文本里可能出现的代理密码替换成星号，供日志与错误信息使用。
func Redact(msg string) string {
	return current().redact(msg)
}

// RouteLabel 给界面与日志使用的中文路线名称。
func RouteLabel(route string) string {
	if route == RouteProxy {
		return "加速代理"
	}
	return "直连"
}

// ProbeResult 是一次“只验证这个代理本身能否出网”的结果。
type ProbeResult struct {
	OK        bool   `json:"ok"`
	Host      string `json:"host"`
	LatencyMs int64  `json:"latencyMs,omitempty"`
	Error     string `json:"error,omitempty"`
}

// TestProxy 用候选地址自己的代理通道请求一个小型探测地址，用来在保存前
// 验证地址、认证和基本连通性。它不修改当前正在生效的配置，也不回退直连，
// 否则测出来的成功可能其实没走代理。错误信息会遮住密码。
func TestProxy(ctx context.Context, raw, target string, timeout time.Duration) ProbeResult {
	u, err := ParseProxy(raw)
	if err != nil {
		return ProbeResult{Error: err.Error()}
	}
	if u == nil {
		return ProbeResult{Error: "请先填写加速代理地址"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	if target == "" {
		target = "https://www.gstatic.com/generate_204"
	}
	snap := newSnapshot(u)
	defer func() {
		if snap.proxyTr != nil {
			snap.proxyTr.CloseIdleConnections()
		}
		snap.directTr.CloseIdleConnections()
	}()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ProbeResult{Error: err.Error()}
	}
	req.Header.Set("User-Agent", "hangbiao proxy test")
	client := &http.Client{Transport: snap.proxyTr, Timeout: timeout}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return ProbeResult{Host: snap.display, Error: "加速代理连接失败：" + snap.redact(err.Error())}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	latency := time.Since(start).Milliseconds()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		return ProbeResult{Host: snap.display, Error: "代理认证失败（HTTP 407），请检查用户名和密码"}
	}
	if resp.StatusCode >= 400 {
		return ProbeResult{Host: snap.display, LatencyMs: latency, Error: fmt.Sprintf("代理已连上，但经它访问测试地址返回 HTTP %d", resp.StatusCode)}
	}
	return ProbeResult{OK: true, Host: snap.display, LatencyMs: latency}
}
