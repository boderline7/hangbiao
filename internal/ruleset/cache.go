// Package ruleset 负责航标服务端自己取回、保存规则集内容，并在生成订阅时
// 把内容展开成实际的 rules。它不发链接给客户端，也不依赖客户端能访问外网。
package ruleset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"towerdocker/internal/model"
	"towerdocker/internal/outbound"
	"towerdocker/internal/sub"
)

const (
	indexVersion    = 1
	indexFileName   = "index.json"
	defaultInterval = 86400 * time.Second
	refreshWorkers  = 4
)

// Fetcher 拉取原始规则内容并返回实际使用的镜像前缀；生产环境用 sub.Fetch。
type Fetcher func(ctx context.Context, rawURL string) (body []byte, mirror string, err error)

// Entry 是一条规则集最近一次尝试的持久化记录。即使从未成功过也会留下
// CheckedAt / LastError / NextRetryAt，供界面展示和退避。
type Entry struct {
	Key         string    `json:"key"`
	URL         string    `json:"url"`
	Format      string    `json:"format"`
	Behavior    string    `json:"behavior"`
	SHA256      string    `json:"sha256,omitempty"`
	Bytes       int       `json:"bytes,omitempty"`
	Rules       int       `json:"rules,omitempty"`
	Mirror      string    `json:"mirror,omitempty"`
	FetchedAt   time.Time `json:"fetchedAt,omitempty"`
	CheckedAt   time.Time `json:"checkedAt,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
	Failures    int       `json:"failures,omitempty"`
	NextRetryAt time.Time `json:"nextRetryAt,omitempty"`
}

type indexFile struct {
	Version int              `json:"version"`
	Entries map[string]Entry `json:"entries"`
}

// Status 是给界面看的单条规则集状态（不含任何凭据）。
type Status struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	Format          string `json:"format"`
	Behavior        string `json:"behavior"`
	Key             string `json:"key"`
	Cached          bool   `json:"cached"`
	Stale           bool   `json:"stale"`
	InlineSupported bool   `json:"inlineSupported"`
	InlineIssue     string `json:"inlineIssue,omitempty"`
	Bytes           int    `json:"bytes"`
	Rules           int    `json:"rules"`
	SHA256          string `json:"sha256,omitempty"`
	FetchedAt       string `json:"fetchedAt,omitempty"`
	CheckedAt       string `json:"checkedAt,omitempty"`
	Mirror          string `json:"mirror,omitempty"`
	LastError       string `json:"lastError,omitempty"`
	NextRetryAt     string `json:"nextRetryAt,omitempty"`
}

// RefreshSummary 是一次批量刷新的结果计数。
type RefreshSummary struct {
	Total     int      `json:"total"`
	Attempted int      `json:"attempted"`
	OK        int      `json:"ok"`
	Failed    int      `json:"failed"`
	Skipped   int      `json:"skipped"`
	Errors    []string `json:"errors,omitempty"`
}

// Manager 管理一个数据目录下的规则缓存。可安全并发使用。
type Manager struct {
	dir     string
	fetcher Fetcher
	prepare func(context.Context)
	now     func() time.Time

	mu      sync.RWMutex
	entries map[string]Entry
	saveMu  sync.Mutex

	callsMu sync.Mutex
	calls   map[string]*fetchCall

	wake chan struct{}
}

type fetchCall struct {
	done      chan struct{}
	attempted bool
	err       error
}

// Option 定制 Manager 的抓取、探测和时钟（测试用）。
type Option func(*Manager)

func WithFetcher(f Fetcher) Option               { return func(m *Manager) { m.fetcher = f } }
func WithPrepare(p func(context.Context)) Option { return func(m *Manager) { m.prepare = p } }
func WithClock(now func() time.Time) Option      { return func(m *Manager) { m.now = now } }

// Open 创建缓存管理器并恢复上次索引。索引不存在是正常情况；损坏时返回
// 一个空的可用管理器和错误，由调用方记录日志，后续刷新会重建。
func Open(dir string, opts ...Option) (*Manager, error) {
	m := &Manager{
		dir:     dir,
		fetcher: sub.Fetch,
		prepare: func(ctx context.Context) { sub.Detect(ctx) },
		now:     time.Now,
		entries: map[string]Entry{},
		calls:   map[string]*fetchCall{},
		wake:    make(chan struct{}, 1),
	}
	for _, o := range opts {
		o(m)
	}
	if m.dir == "" {
		return m, errors.New("规则缓存目录为空")
	}
	if m.fetcher == nil || m.now == nil {
		return m, errors.New("规则缓存初始化参数为空")
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return m, fmt.Errorf("创建规则缓存目录：%w", err)
	}
	b, err := os.ReadFile(filepath.Join(m.dir, indexFileName))
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return m, fmt.Errorf("读取规则缓存索引：%w", err)
	}
	var idx indexFile
	if err := json.Unmarshal(b, &idx); err != nil {
		return m, fmt.Errorf("规则缓存索引损坏：%w", err)
	}
	if idx.Version != indexVersion || idx.Entries == nil {
		return m, fmt.Errorf("规则缓存索引版本不支持：%d", idx.Version)
	}
	for k, e := range idx.Entries {
		if k == "" || e.Key != k || !safeKey(k) {
			return m, errors.New("规则缓存索引里有非法条目")
		}
		m.entries[k] = e
	}
	return m, nil
}

func normalizeFormat(format string) string {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		return "text"
	}
	if f == "yml" {
		return "yaml"
	}
	return f
}

func extFor(format string) string {
	switch normalizeFormat(format) {
	case "text":
		return ".list"
	case "yaml":
		return ".yaml"
	case "mrs":
		return ".mrs"
	default:
		return ".dat"
	}
}

// Key 由原始上游地址与格式确定性计算，不含规则集名称，可安全用作文件名。
func Key(rs model.RuleSet) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rs.URL) + "\n" + normalizeFormat(rs.Format)))
	return hex.EncodeToString(sum[:16])
}

func safeKey(k string) bool {
	if len(k) != 32 {
		return false
	}
	for _, r := range k {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (m *Manager) contentPath(key, format string) string {
	return filepath.Join(m.dir, key+extFor(format))
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func intervalOf(rs model.RuleSet) time.Duration {
	if rs.Interval <= 0 {
		return defaultInterval
	}
	return time.Duration(rs.Interval) * time.Second
}

func inlineSupport(rs model.RuleSet) (bool, string) {
	if normalizeFormat(rs.Format) == "mrs" {
		return false, "mrs 是压缩规则格式，第一版不支持直接写进订阅"
	}
	switch strings.ToLower(strings.TrimSpace(rs.Behavior)) {
	case "", "classical", "domain", "ipcidr":
	default:
		return false, fmt.Sprintf("不支持的规则类型 %q", rs.Behavior)
	}
	if normalizeFormat(rs.Format) != "text" && normalizeFormat(rs.Format) != "yaml" {
		return false, fmt.Sprintf("不支持的规则格式 %q", rs.Format)
	}
	return true, ""
}

// Status 返回某条规则集当前对外的缓存状态。它只读索引和文件大小，不联网。
func (m *Manager) Status(rs model.RuleSet) Status {
	key := Key(rs)
	m.mu.RLock()
	e, ok := m.entries[key]
	m.mu.RUnlock()
	supported, issue := inlineSupport(rs)
	st := Status{
		Name: rs.Name, URL: rs.URL, Format: normalizeFormat(rs.Format), Behavior: rs.Behavior,
		Key: key, InlineSupported: supported, InlineIssue: issue,
	}
	if !ok {
		return st
	}
	st.CheckedAt = formatTime(e.CheckedAt)
	st.LastError = e.LastError
	st.NextRetryAt = formatTime(e.NextRetryAt)
	if e.SHA256 == "" {
		return st
	}
	// 文件被外部删改或摘要对不上时不能声称已有可用缓存。
	if err := m.verifyFile(e); err != nil {
		if !os.IsNotExist(err) {
			st.LastError = "已保存的规则文件校验不通过，需要重新更新"
		}
		return st
	}
	st.Cached = true
	st.Bytes = e.Bytes
	st.Rules = e.Rules
	st.SHA256 = e.SHA256
	st.Mirror = e.Mirror
	st.FetchedAt = formatTime(e.FetchedAt)
	st.Stale = m.now().Sub(e.FetchedAt) >= intervalOf(rs)
	return st
}

// Statuses 按传入顺序返回每条规则集的状态。
func (m *Manager) Statuses(list []model.RuleSet) []Status {
	out := make([]Status, 0, len(list))
	for _, rs := range list {
		out = append(out, m.Status(rs))
	}
	return out
}

// Content 返回最近一次成功保存的原始内容（即使已陈旧也返回），并校验长度和
// 摘要。没有可用缓存返回 (nil,false,nil)；文件损坏返回明确错误。
func (m *Manager) Content(rs model.RuleSet) ([]byte, bool, error) {
	key := Key(rs)
	m.mu.RLock()
	e, ok := m.entries[key]
	m.mu.RUnlock()
	if !ok || e.SHA256 == "" {
		return nil, false, nil
	}
	b, err := os.ReadFile(m.contentPath(e.Key, e.Format))
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("读取已保存的规则失败：%w", err)
	}
	if err := checkBytes(e, b); err != nil {
		return nil, false, errors.New("已保存的规则文件校验不通过，等待重新拉取")
	}
	return b, true, nil
}

func checkBytes(e Entry, b []byte) error {
	sum := sha256.Sum256(b)
	if len(b) != e.Bytes || hex.EncodeToString(sum[:]) != e.SHA256 {
		return errors.New("checksum mismatch")
	}
	return nil
}

// verifyFile 确认索引对应的正文仍然存在且摘要一致。
func (m *Manager) verifyFile(e Entry) error {
	b, err := os.ReadFile(m.contentPath(e.Key, e.Format))
	if err != nil {
		return err
	}
	return checkBytes(e, b)
}

func (m *Manager) due(rs model.RuleSet) bool {
	key := Key(rs)
	now := m.now()
	m.mu.RLock()
	e, ok := m.entries[key]
	m.mu.RUnlock()
	if ok && !e.NextRetryAt.IsZero() && now.Before(e.NextRetryAt) {
		return false
	}
	if !ok || e.SHA256 == "" || e.FetchedAt.IsZero() {
		return true
	}
	if err := m.verifyFile(e); err != nil {
		return true
	}
	return now.Sub(e.FetchedAt) >= intervalOf(rs)
}

func backoff(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	d := 5 * time.Minute
	for i := 1; i < failures && d < time.Hour; i++ {
		d *= 2
	}
	if d > time.Hour {
		d = time.Hour
	}
	return d
}

func (m *Manager) saveIndex() error {
	m.mu.RLock()
	idx := indexFile{Version: indexVersion, Entries: make(map[string]Entry, len(m.entries))}
	for k, v := range m.entries {
		idx.Entries[k] = v
	}
	m.mu.RUnlock()
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(m.dir, indexFileName+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(m.dir, indexFileName)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeAtomic(dir, path string, data []byte) error {
	f, err := os.CreateTemp(dir, ".rules-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// refreshOne 用调用表合并同一键的并发刷新：同时有多个请求时只真正下载一次。
func (m *Manager) refreshOne(ctx context.Context, rs model.RuleSet, force bool) (attempted bool, err error) {
	key := Key(rs)
	m.callsMu.Lock()
	if c := m.calls[key]; c != nil {
		m.callsMu.Unlock()
		select {
		case <-c.done:
			return c.attempted, c.err
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	if !force && !m.due(rs) {
		m.callsMu.Unlock()
		return false, nil
	}
	c := &fetchCall{done: make(chan struct{})}
	m.calls[key] = c
	m.callsMu.Unlock()

	c.attempted = true
	c.err = m.fetchAndStore(ctx, rs)
	close(c.done)
	m.callsMu.Lock()
	delete(m.calls, key)
	m.callsMu.Unlock()
	return c.attempted, c.err
}

func (m *Manager) fetchAndStore(ctx context.Context, rs model.RuleSet) error {
	now := m.now()
	key := Key(rs)
	base := Entry{Key: key, URL: rs.URL, Format: normalizeFormat(rs.Format), Behavior: rs.Behavior}
	fail := func(cause error) error {
		msg := outbound.Redact(cause.Error())
		m.mu.Lock()
		e := base
		if old, ok := m.entries[key]; ok {
			e = old
			e.URL, e.Format, e.Behavior = base.URL, base.Format, base.Behavior
		}
		e.CheckedAt = now
		e.LastError = msg
		e.Failures++
		e.NextRetryAt = now.Add(backoff(e.Failures))
		m.entries[key] = e
		m.mu.Unlock()
		_ = m.saveIndex()
		return errors.New(msg)
	}

	if ok, issue := inlineSupport(rs); !ok {
		// mrs 等第一版不能直接写进订阅的格式不必浪费流量下载。
		return fail(errors.New(issue))
	}
	body, mirror, err := m.fetcher(ctx, rs.URL)
	if err != nil {
		return fail(err)
	}
	// 缓存保存并校验原始规则内容，不在这里过滤客户端兼容性；原始正文要
	// 同时供 mihomo（生成时过滤）与 clash-premium（原样）使用。
	expanded, err := ExpandWithOptions(rs, body, "DIRECT", "", ExpandOptions{Compat: CompatClashPremium})
	if err != nil {
		return fail(fmt.Errorf("拉取到的内容不能用：%w", err))
	}
	sum := sha256.Sum256(body)
	e := base
	e.SHA256 = hex.EncodeToString(sum[:])
	e.Bytes = len(body)
	e.Rules = len(expanded)
	e.Mirror = mirror
	e.FetchedAt = now
	e.CheckedAt = now

	// 内容未变且旧文件校验通过时无需重写磁盘，只更新成功时间。
	m.mu.RLock()
	old, had := m.entries[key]
	m.mu.RUnlock()
	needWrite := true
	if had && old.SHA256 == e.SHA256 && old.Bytes == e.Bytes {
		if b, err := os.ReadFile(m.contentPath(key, e.Format)); err == nil {
			oldSum := sha256.Sum256(b)
			needWrite = hex.EncodeToString(oldSum[:]) != e.SHA256
		}
	}
	if needWrite {
		if err := writeAtomic(m.dir, m.contentPath(key, e.Format), body); err != nil {
			return fail(fmt.Errorf("保存规则内容失败：%w", err))
		}
	}
	m.mu.Lock()
	m.entries[key] = e
	m.mu.Unlock()
	if err := m.saveIndex(); err != nil {
		return fail(fmt.Errorf("写入规则缓存索引失败：%w", err))
	}
	return nil
}

// Refresh 刷新给定规则集。force=false 时只处理到期/缺失/待重试的条目，
// force=true 时忽略退避立即更新。单个失败不影响其它条目，旧的成功内容保留。
func (m *Manager) Refresh(ctx context.Context, targets []model.RuleSet, force bool) RefreshSummary {
	// 同一 URL+格式只下载一次；保留第一个名称用于错误提示。
	seen := map[string]bool{}
	uniq := make([]model.RuleSet, 0, len(targets))
	for _, rs := range targets {
		k := Key(rs)
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, rs)
	}
	summary := RefreshSummary{Total: len(uniq)}
	if len(uniq) == 0 {
		return summary
	}
	if m.prepare != nil {
		m.prepare(ctx)
	}
	if ctx.Err() != nil {
		summary.Failed = len(uniq)
		return summary
	}
	type outcome struct {
		rs        model.RuleSet
		attempted bool
		err       error
	}
	jobs := make(chan model.RuleSet)
	results := make(chan outcome, len(uniq))
	workers := refreshWorkers
	if len(uniq) < workers {
		workers = len(uniq)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rs := range jobs {
				attempted, err := m.refreshOne(ctx, rs, force)
				results <- outcome{rs, attempted, err}
			}
		}()
	}
	go func() {
		for _, rs := range uniq {
			select {
			case jobs <- rs:
			case <-ctx.Done():
			}
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	done := 0
	for o := range results {
		done++
		if !o.attempted {
			summary.Skipped++
			continue
		}
		summary.Attempted++
		if o.err != nil {
			summary.Failed++
			summary.Errors = append(summary.Errors, o.rs.Name+"："+outbound.Redact(o.err.Error()))
		} else {
			summary.OK++
		}
	}
	summary.Skipped += len(uniq) - done
	return summary
}

// Wake 通知后台巡检立即检查一次（例如开关打开或规则集刚改动），不阻塞。
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run 在后台维护规则缓存：启动立即巡检一次，之后定期检查到期与重试时间。
// targets 每次动态读取最新状态，因此载入方案或增删规则集后无需重启。
func (m *Manager) Run(ctx context.Context, targets func() []model.RuleSet) {
	refresh := func(trigger string) {
		list := targets()
		if len(list) == 0 {
			return
		}
		sum := m.Refresh(ctx, list, false)
		if sum.Attempted > 0 {
			log.Printf("规则缓存%s：成功 %d 个，失败 %d 个，未到期跳过 %d 个", trigger, sum.OK, sum.Failed, sum.Skipped)
			for _, msg := range sum.Errors {
				log.Printf("规则缓存失败：%s", msg)
			}
		}
	}
	refresh("启动巡检")
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			refresh("变更检查")
		case <-ticker.C:
			refresh("定时巡检")
		}
	}
}
