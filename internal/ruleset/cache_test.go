package ruleset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"towerdocker/internal/model"
)

const sampleList = "# sample\nDOMAIN-SUFFIX,ads.example\nDOMAIN-KEYWORD,advert\nIP-CIDR,10.0.0.0/8,no-resolve\n"

type fakeSource struct {
	mu    sync.Mutex
	body  map[string][]byte
	err   map[string]error
	calls map[string]int
	gate  chan struct{}
	hit   chan string
}

func newFakeSource() *fakeSource {
	return &fakeSource{body: map[string][]byte{}, err: map[string]error{}, calls: map[string]int{}, hit: make(chan string, 16)}
}

func (f *fakeSource) set(url string, body string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err[url] = err
	if body != "" {
		f.body[url] = []byte(body)
	}
}

func (f *fakeSource) Fetch(ctx context.Context, url string) ([]byte, string, error) {
	f.mu.Lock()
	f.calls[url]++
	block := f.gate
	f.mu.Unlock()
	select {
	case f.hit <- url:
	default:
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err[url]; err != nil {
		return nil, "", err
	}
	return append([]byte(nil), f.body[url]...), "https://mirror.example/", nil
}

func (f *fakeSource) count(url string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[url]
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func testRuleSet(url string) model.RuleSet {
	return model.RuleSet{ID: "rs1", Name: "广告", Behavior: "classical", Format: "text", URL: url, Interval: 86400}
}

func TestCacheSavesRestoresAndRefreshesByInterval(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{t: time.Date(2026, 12, 31, 10, 0, 0, 0, time.Local)}
	src := newFakeSource()
	url := "https://raw.githubusercontent.com/ACL4SSR/ACL4SSR/rev/Clash/BanAD.list"
	src.set(url, sampleList, nil)
	open := func() *Manager {
		m, err := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil), WithClock(clock.Now))
		if err != nil {
			t.Fatalf("Open：%v", err)
		}
		return m
	}
	m := open()
	rs := testRuleSet(url)
	if st := m.Status(rs); st.Cached || !st.InlineSupported {
		t.Fatalf("初始状态不对：%+v", st)
	}
	sum := m.Refresh(context.Background(), []model.RuleSet{rs}, false)
	if sum.OK != 1 || sum.Failed != 0 || sum.Attempted != 1 {
		t.Fatalf("首次刷新结果不对：%+v", sum)
	}
	st := m.Status(rs)
	if !st.Cached || st.Stale || st.Bytes != len(sampleList) || st.Rules != 3 || st.Mirror != "https://mirror.example/" || st.FetchedAt == "" || st.LastError != "" {
		t.Fatalf("成功后状态不对：%+v", st)
	}
	got, ok, err := m.Content(rs)
	if err != nil || !ok || string(got) != sampleList {
		t.Fatalf("读回内容不一致：ok=%v err=%v body=%q", ok, err, got)
	}
	// 索引与正文都在数据目录里。
	if _, err := os.Stat(filepath.Join(dir, "index.json")); err != nil {
		t.Errorf("没有写索引：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, st.Key+".list")); err != nil {
		t.Errorf("没有按 key 保存正文：%v", err)
	}

	// 模拟容器重启：新实例不联网也能读出同样内容与状态。
	src2 := newFakeSource()
	src2.set(url, sampleList, nil)
	m2, err := Open(dir, WithFetcher(src2.Fetch), WithPrepare(nil), WithClock(clock.Now))
	if err != nil {
		t.Fatalf("重启 Open：%v", err)
	}
	got2, ok, err := m2.Content(rs)
	if err != nil || !ok || string(got2) != sampleList {
		t.Fatalf("重启后读回失败：%v / %v", ok, err)
	}
	if st2 := m2.Status(rs); !st2.Cached || st2.SHA256 != st.SHA256 || st2.Rules != 3 {
		t.Fatalf("重启后状态不对：%+v", st2)
	}

	// 未到期不下载。
	sum = m2.Refresh(context.Background(), []model.RuleSet{rs}, false)
	if sum.Skipped != 1 || sum.Attempted != 0 || src2.count(url) != 0 {
		t.Fatalf("未到期不该下载：%+v calls=%d", sum, src2.count(url))
	}
	clock.Advance(24 * time.Hour)
	if st := m2.Status(rs); !st.Cached || !st.Stale {
		t.Fatalf("到期后应标记陈旧但仍可用：%+v", st)
	}
	sum = m2.Refresh(context.Background(), []model.RuleSet{rs}, false)
	if sum.OK != 1 || src2.count(url) != 1 {
		t.Fatalf("到期应刷新：%+v calls=%d", sum, src2.count(url))
	}
	if st := m2.Status(rs); st.Stale || st.FetchedAt != formatTime(clock.Now()) {
		t.Fatalf("刷新成功后应更新成功时间：%+v", st)
	}
}

func TestCacheKeepsLastGoodOnFailureAndBacksOff(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{t: time.Date(2026, 12, 31, 10, 0, 0, 0, time.Local)}
	src := newFakeSource()
	url := "https://raw.githubusercontent.com/x/rule.list"
	src.set(url, sampleList, nil)
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil), WithClock(clock.Now))
	rs := testRuleSet(url)
	m.Refresh(context.Background(), []model.RuleSet{rs}, false)
	first := m.Status(rs)

	// 到期后更新失败：保留旧正文、旧摘要、旧成功时间。
	clock.Advance(25 * time.Hour)
	src.set(url, "", errors.New("dial tcp: i/o timeout"))
	sum := m.Refresh(context.Background(), []model.RuleSet{rs}, false)
	if sum.Failed != 1 || len(sum.Errors) != 1 || !strings.Contains(sum.Errors[0], "广告") {
		t.Fatalf("失败汇总不对：%+v", sum)
	}
	st := m.Status(rs)
	if !st.Cached || !st.Stale || st.SHA256 != first.SHA256 || st.Bytes != first.Bytes || st.FetchedAt != first.FetchedAt {
		t.Fatalf("失败不应改坏上次成功内容：first=%+v now=%+v", first, st)
	}
	if !strings.Contains(st.LastError, "timeout") || st.NextRetryAt == "" {
		t.Fatalf("应记录失败原因与重试时间：%+v", st)
	}
	body, ok, err := m.Content(rs)
	if err != nil || !ok || string(body) != sampleList {
		t.Fatalf("失败后旧内容不可读：%v %v", ok, err)
	}

	// 5 分钟内不重复尝试；手动 force 无视退避。
	clock.Advance(4 * time.Minute)
	if sum := m.Refresh(context.Background(), []model.RuleSet{rs}, false); sum.Skipped != 1 || src.count(url) != 2 {
		t.Fatalf("退避期内不应重试：%+v calls=%d", sum, src.count(url))
	}
	if sum := m.Refresh(context.Background(), []model.RuleSet{rs}, true); sum.Failed != 1 || src.count(url) != 3 {
		t.Fatalf("手动强制刷新应立即尝试：%+v calls=%d", sum, src.count(url))
	}
	clock.Advance(10 * time.Minute) // 第二次失败后的退避变成 10 分钟，此时应到期重试
	src.set(url, "# new\nDOMAIN,new.example\n", nil)
	sum = m.Refresh(context.Background(), []model.RuleSet{rs}, false)
	if sum.OK != 1 {
		t.Fatalf("恢复后应成功：%+v", sum)
	}
	st = m.Status(rs)
	body, ok, _ = m.Content(rs)
	if !ok || string(body) != "# new\nDOMAIN,new.example\n" || st.Rules != 1 || st.LastError != "" || st.NextRetryAt != "" || st.Stale {
		t.Fatalf("恢复后状态不对：%+v body=%q", st, body)
	}
}

func TestCacheRejectsBadPayloadAndKeepsOld(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{t: time.Now()}
	src := newFakeSource()
	url := "https://example.com/list.txt"
	src.set(url, sampleList, nil)
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil), WithClock(clock.Now))
	rs := testRuleSet(url)
	m.Refresh(context.Background(), []model.RuleSet{rs}, false)
	src.set(url, "<!DOCTYPE html><html>502 Bad Gateway</html>", nil)
	sum := m.Refresh(context.Background(), []model.RuleSet{rs}, true)
	if sum.Failed != 1 {
		t.Fatalf("HTML 错页不应算成功：%+v", sum)
	}
	st := m.Status(rs)
	if !st.Cached || st.Rules != 3 || !strings.Contains(st.LastError, "HTML") {
		t.Fatalf("坏内容后应保留旧版并记错：%+v", st)
	}
	if body, ok, err := m.Content(rs); !ok || err != nil || string(body) != sampleList {
		t.Fatalf("旧正文被覆盖：%q %v", body, err)
	}
}

func TestCacheNeverCachesMRSOrMissingRuleSet(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource()
	url := "https://example.com/x.mrs"
	src.set(url, "\x00binary", nil)
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil))
	rs := model.RuleSet{Name: "压缩规则", Behavior: "domain", Format: "mrs", URL: url, Interval: 3600}
	st := m.Status(rs)
	if st.InlineSupported || st.InlineIssue == "" {
		t.Fatalf("mrs 应标明不支持展开：%+v", st)
	}
	sum := m.Refresh(context.Background(), []model.RuleSet{rs}, true)
	if sum.Failed != 1 || len(sum.Errors) != 1 || !strings.Contains(sum.Errors[0], "mrs") {
		t.Fatalf("mrs 拉取应明确失败：%+v", sum)
	}
	if st := m.Status(rs); st.Cached || !strings.Contains(st.LastError, "mrs") {
		t.Fatalf("mrs 不应成为可用缓存：%+v", st)
	}
	if calls := src.count(url); calls != 0 {
		t.Errorf("不支持的格式不应浪费流量下载，实际请求 %d 次", calls)
	}
	if body, ok, err := m.Content(rs); ok || err != nil || body != nil {
		t.Fatalf("mrs 不应有缓存内容：%v %v %q", ok, err, body)
	}
}

func TestRefreshCoalescesSameKeyAndDeduplicatesURL(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource()
	url := "https://example.com/shared.list"
	src.set(url, sampleList, nil)
	gate := make(chan struct{})
	src.gate = gate
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil))
	a := testRuleSet(url)
	b := a
	b.Name = "另一个名字"

	done1 := make(chan RefreshSummary, 1)
	go func() { done1 <- m.Refresh(context.Background(), []model.RuleSet{a, b}, true) }()
	<-src.hit // 第一次下载已进入 fetcher 并阻塞
	done2 := make(chan RefreshSummary, 1)
	go func() { done2 <- m.Refresh(context.Background(), []model.RuleSet{a}, true) }()
	// 给第二个请求一点时间进入等待同一调用表。
	time.Sleep(30 * time.Millisecond)
	if calls := src.count(url); calls != 1 {
		t.Fatalf("刷新期间同一键只应下载一次，实际 %d", calls)
	}
	close(gate)
	s1 := <-done1
	s2 := <-done2
	if s1.OK != 1 || s1.Total != 1 || s2.OK != 1 || src.count(url) != 1 {
		t.Fatalf("并发刷新应合并：s1=%+v s2=%+v calls=%d", s1, s2, src.count(url))
	}
	// 同一内容两个名称共享缓存。
	if bStatus := m.Status(b); !bStatus.Cached || bStatus.Key != m.Status(a).Key {
		t.Fatalf("同 URL 应共享缓存：%+v", bStatus)
	}
}

func TestCacheCorruptionHandling(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource()
	url := "https://example.com/a.list"
	src.set(url, sampleList, nil)
	rs := testRuleSet(url)
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil))
	m.Refresh(context.Background(), []model.RuleSet{rs}, true)
	st := m.Status(rs)
	path := filepath.Join(dir, st.Key+".list")
	// 同长度改写：Status 只读大小仍会认为存在，Content 必须校验出损坏。
	bad := []byte(strings.Replace(sampleList, "ads.example", "bad.example", 1))
	if len(bad) != len(sampleList) {
		t.Fatal("测试数据长度应相同")
	}
	if err := os.WriteFile(path, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := m.Content(rs); ok || err == nil {
		t.Fatalf("同长度篡改应被摘要校验发现：ok=%v err=%v", ok, err)
	}
	if st := m.Status(rs); st.Cached || !strings.Contains(st.LastError, "校验不通过") {
		t.Fatalf("状态接口也应识别损坏文件：%+v", st)
	}
	// 即使还没到更新时间，巡检发现文件损坏也会重新拉取修复。
	if sum := m.Refresh(context.Background(), []model.RuleSet{rs}, false); sum.OK != 1 || sum.Skipped != 0 {
		t.Fatalf("巡检应修复损坏文件：%+v", sum)
	}
	if body, ok, err := m.Content(rs); !ok || err != nil || string(body) != sampleList {
		t.Fatalf("修复后内容不对：%v %v %q", ok, err, body)
	}
	// 文件被删：状态立即显示未缓存，到期检查会重新下载。
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(rs); st.Cached {
		t.Fatalf("文件已删不应显示已缓存：%+v", st)
	}
	if sum := m.Refresh(context.Background(), []model.RuleSet{rs}, false); sum.OK != 1 || sum.Skipped != 0 {
		t.Fatalf("文件缺失应被巡检修复：%+v", sum)
	}
	if m2, err := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil)); err != nil || m2 == nil {
		t.Fatalf("正常索引应能重新打开：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m3, err := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil)); err == nil || m3 == nil {
		t.Fatalf("索引损坏应返回可用空实例和错误：m=%v err=%v", m3, err)
	}
}

func TestBackoffAndKeyStability(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour, time.Hour}
	for i, w := range want {
		if got := backoff(i + 1); got != w {
			t.Errorf("第 %d 次失败退避 = %v，期望 %v", i+1, got, w)
		}
	}
	a := model.RuleSet{URL: "https://example.com/a.list", Format: "text"}
	b := model.RuleSet{Name: "不同名字", URL: "https://example.com/a.list", Format: "text"}
	c := model.RuleSet{URL: "https://example.com/a.list", Format: "yaml"}
	if Key(a) != Key(b) {
		t.Error("同 URL 同格式应得同键")
	}
	if Key(a) == Key(c) {
		t.Error("格式变化应换键")
	}
	if !safeKey(Key(a)) || len(Key(a)) != 32 {
		t.Errorf("键必须是安全十六进制：%q", Key(a))
	}
}

// 验证后台 Run 会立即预热，被 Wake 后能发现新规则集。
func TestRunWarmsAndWakes(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource()
	url := "https://example.com/a.list"
	src.set(url, sampleList, nil)
	m, _ := Open(dir, WithFetcher(src.Fetch), WithPrepare(nil))
	var mu sync.Mutex
	list := []model.RuleSet{}
	targets := func() []model.RuleSet { mu.Lock(); defer mu.Unlock(); return append([]model.RuleSet(nil), list...) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx, targets); close(done) }()
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	list = []model.RuleSet{testRuleSet(url)}
	mu.Unlock()
	m.Wake()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m.Status(testRuleSet(url)).Cached {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if !m.Status(testRuleSet(url)).Cached {
		t.Fatalf("Wake 后应已预热：%+v", m.Status(testRuleSet(url)))
	}
}
