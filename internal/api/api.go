// Package api 提供 REST 接口、订阅分发入口和前端静态文件。
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"towerdocker/internal/exporter"
	"towerdocker/internal/model"
	"towerdocker/internal/outbound"
	"towerdocker/internal/ruleset"
	"towerdocker/internal/scheme"
	"towerdocker/internal/store"
	"towerdocker/internal/sub"
)

type Server struct {
	st     *store.Store
	static fs.FS
	rules  *ruleset.Manager
}

func New(st *store.Store, static fs.FS, rules *ruleset.Manager) *Server {
	return &Server{st: st, static: static, rules: rules}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/api/"):
		s.handleAPI(w, r)
	case p == "/sub" || strings.HasPrefix(p, "/sub/"):
		s.handleSub(w, r)
	case strings.HasPrefix(p, "/ruleset/"):
		s.handleRuleProvider(w, r)
	default:
		s.handleStatic(w, r)
	}
}

// ---------- 通用 ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// stateResp 在状态外层补上筛选后的节点统计，前端顶栏与分组成员列表都用它。
type stateResp struct {
	*model.State
	NodeCount int      `json:"nodeCount"`
	NodeNames []string `json:"nodeNames"`
}

func writeState(w http.ResponseWriter, st *model.State) {
	writeJSON(w, 200, stateResp{State: st, NodeCount: len(st.Nodes()), NodeNames: st.NodeNames()})
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// ---------- API ----------

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimPrefix(r.URL.Path, "/api/")
	switch {
	case route == "state":
		s.handleState(w, r)
	case route == "presets":
		if r.Method != http.MethodGet {
			fail(w, 405, "method not allowed")
			return
		}
		s.handlePresets(w)
	case route == "presets/sync":
		if r.Method != http.MethodPost {
			fail(w, 405, "method not allowed")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		res, err := scheme.Sync(ctx)
		if err != nil {
			fail(w, 502, "同步失败："+err.Error())
			return
		}
		writeJSON(w, 200, res)
	case strings.HasPrefix(route, "presets/") && strings.HasSuffix(route, "/apply"):
		s.handleApplyPreset(w, r, strings.TrimSuffix(strings.TrimPrefix(route, "presets/"), "/apply"))
	case route == "subs" && r.Method == http.MethodPost:
		s.handleAddSub(w, r)
	case route == "subs/refresh" && r.Method == http.MethodPost:
		s.refreshAllSubs()
		writeState(w, s.st.Get())
	case route == "rulesets/check" && r.Method == http.MethodPost:
		writeJSON(w, 200, s.checkRuleSets(r.Context()))
	case route == "rulesets/cache":
		if r.Method != http.MethodGet {
			fail(w, 405, "method not allowed")
			return
		}
		s.handleRulesCache(w)
	case route == "rulesets/refresh" && r.Method == http.MethodPost:
		s.handleRulesRefresh(w, r)
	case route == "proxy/test":
		if r.Method != http.MethodPost {
			fail(w, 405, "method not allowed")
			return
		}
		s.handleProxyTest(w, r)
	case strings.HasPrefix(route, "subs/"):
		s.handleSubAction(w, r, strings.TrimPrefix(route, "subs/"))
	case route == "export":
		s.handleExport(w, r)
	case route == "health":
		writeJSON(w, 200, map[string]any{
			"ok":              true,
			"time":            time.Now().Format(time.RFC3339),
			"acl4ssrRevision": scheme.Revision(),
			"ruleSource":      sub.Mirror(),
		})
	default:
		fail(w, 404, "not found")
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeState(w, s.st.Get())
	case http.MethodPut:
		var incoming model.State
		if err := readJSON(r, &incoming); err != nil {
			fail(w, 400, "状态解析失败："+err.Error())
			return
		}
		if _, err := outbound.ParseProxy(incoming.Settings.PullProxy); err != nil {
			fail(w, 400, "加速代理设置无效："+err.Error())
			return
		}
		err := s.st.Update(func(cur *model.State) error {
			cur.Groups = incoming.Groups
			cur.Rules = incoming.Rules
			cur.RuleSets = incoming.RuleSets
			cur.Settings = incoming.Settings
			return nil
		})
		if err != nil {
			fail(w, 400, "保存失败："+err.Error())
			return
		}
		// 校验已在写盘前完成；这里切换后续拉取使用的出站配置，无需重启。
		_ = outbound.Configure(incoming.Settings.PullProxy)
		if s.rules != nil {
			s.rules.Wake()
		}
		writeState(w, s.st.Get())
	default:
		fail(w, 405, "method not allowed")
	}
}

func (s *Server) handlePresets(w http.ResponseWriter) {
	out := scheme.Catalog()
	for i := range out {
		probe := &model.State{}
		if err := scheme.Apply(probe, out[i].ID); err == nil {
			out[i].Groups = len(probe.Groups)
			out[i].Rules = len(probe.Rules)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleApplyPreset(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		fail(w, 405, "method not allowed")
		return
	}
	err := s.st.Update(func(st *model.State) error {
		return scheme.Apply(st, id)
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if s.rules != nil {
		s.rules.Wake()
	}
	writeState(w, s.st.Get())
}

type subRequest struct {
	URL     string `json:"url"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

func (s *Server) handleAddSub(w http.ResponseWriter, r *http.Request) {
	var req subRequest
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "请求解析失败："+err.Error())
		return
	}
	nodes, format, traffic, trafficText, route, err := loadSubWithRoute(req.URL, req.Content)
	if err != nil {
		fail(w, 400, "订阅读取失败："+err.Error())
		return
	}
	item := model.Subscription{
		ID:          model.NewID(),
		Name:        firstNonEmpty(req.Name, hostOf(req.URL), "订阅"),
		URL:         req.URL,
		Nodes:       nodes,
		UpdatedAt:   store.Now(),
		Format:      format,
		Traffic:     traffic,
		TrafficText: trafficText,
		LastRoute:   route,
	}
	beforeNames := s.st.Get().NodeNames()
	if err := s.st.Update(func(st *model.State) error {
		st.Subs = append(st.Subs, item)
		st.SyncMembers(beforeNames)
		return nil
	}); err != nil {
		fail(w, 500, err.Error())
		return
	}
	writeState(w, s.st.Get())
}

// ---------- 订阅刷新 ----------

// 自动刷新的两个节拍：启动后稍等一会儿先巡检一次，之后每 5 分钟核对是否到期。
// 不能用「睡满间隔再刷」的写法——容器或机器重启会把计时清零，进程活不满一个
// 间隔就永远等不到那次刷新，看起来就像自动更新从来没生效过。
const (
	autoRefreshStartDelay = 30 * time.Second
	autoRefreshTick       = 5 * time.Minute
)

// AutoRefresh 按设置里的「订阅更新间隔」自动刷新订阅；间隔为 0 时按 24 小时。
// 到期与否看每个订阅自己的 updatedAt，所以重启既不会重复拉取，也不会漏掉一次刷新。
func (s *Server) AutoRefresh() {
	timer := time.NewTimer(autoRefreshStartDelay)
	defer timer.Stop()
	<-timer.C
	if total, failed := s.refreshDueSubs(); total > 0 {
		log.Printf("启动巡检：刷新到期订阅 %d 个，失败 %d 个", total, failed)
	}
	ticker := time.NewTicker(autoRefreshTick)
	defer ticker.Stop()
	for range ticker.C {
		if total, failed := s.refreshDueSubs(); total > 0 {
			log.Printf("自动刷新订阅：%d 个，失败 %d 个", total, failed)
		}
	}
}

// refreshDueSubs 只刷新已经超过更新间隔（或从未成功更新过）的订阅。
func (s *Server) refreshDueSubs() (int, int) {
	due := dueSubIDs(s.st.Get(), time.Now())
	if len(due) == 0 {
		return 0, 0
	}
	return s.refreshSubs(func(sb model.Subscription) bool { return due[sb.ID] })
}

// dueSubIDs 挑出到期需要刷新的订阅：updatedAt 早于「现在 - 更新间隔」的，
// 以及 updatedAt 解析不出来（从未成功更新过）的。没有 URL 的订阅不参与自动刷新。
func dueSubIDs(st *model.State, now time.Time) map[string]bool {
	hours := st.Settings.UpdateInterval
	if hours <= 0 {
		hours = 24
	}
	deadline := now.Add(-time.Duration(hours) * time.Hour)
	due := make(map[string]bool, len(st.Subs))
	for _, sb := range st.Subs {
		if sb.URL == "" {
			continue
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", sb.UpdatedAt, time.Local)
		if err != nil || at.Before(deadline) {
			due[sb.ID] = true
		}
	}
	return due
}

// refreshAllSubs 刷新全部带 URL 的订阅。
func (s *Server) refreshAllSubs() (int, int) {
	return s.refreshSubs(func(model.Subscription) bool { return true })
}

// refreshSubs 逐个拉取符合条件的订阅，最后一次性写回状态，并让策略组成员跟随节点变化。
func (s *Server) refreshSubs(pick func(model.Subscription) bool) (int, int) {
	type fetched struct {
		id                         string
		name                       string
		nodes                      []model.Proxy
		format, traffic, trafficTx string
		route                      string
		err                        error
	}
	cur := s.st.Get()
	items := make([]fetched, 0, len(cur.Subs))
	for _, sb := range cur.Subs {
		if sb.URL == "" || !pick(sb) {
			continue
		}
		nodes, format, traffic, trafficText, route, err := loadSubWithRoute(sb.URL, "")
		if err != nil {
			log.Printf("订阅刷新失败：%s（%s）：%v", sb.Name, sb.URL, err)
		} else {
			log.Printf("订阅刷新成功：%s（%s）", sb.Name, outbound.RouteLabel(route))
		}
		items = append(items, fetched{sb.ID, sb.Name, nodes, format, traffic, trafficText, route, err})
	}
	if len(items) == 0 {
		return 0, 0
	}
	failed := 0
	for _, it := range items {
		if it.err != nil {
			failed++
		}
	}
	now := store.Now()
	beforeNames := cur.NodeNames()
	_ = s.st.Update(func(st *model.State) error {
		for _, it := range items {
			for i := range st.Subs {
				if st.Subs[i].ID != it.id {
					continue
				}
				st.Subs[i].UpdatedAt = now
				if it.err != nil {
					st.Subs[i].Error = it.err.Error()
					continue
				}
				st.Subs[i].Nodes = it.nodes
				st.Subs[i].Format = it.format
				st.Subs[i].Traffic = it.traffic
				st.Subs[i].TrafficText = it.trafficTx
				st.Subs[i].LastRoute = it.route
				st.Subs[i].Error = ""
			}
		}
		st.SyncMembers(beforeNames)
		return nil
	})
	return len(items), failed
}

type ruleSetCheckItem struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Bytes  int    `json:"bytes"`
	Mirror string `json:"mirror,omitempty"`
	Error  string `json:"error,omitempty"`
}

type ruleSetCheckResp struct {
	Mirror string             `json:"mirror"`
	Total  int                `json:"total"`
	OK     int                `json:"ok"`
	Items  []ruleSetCheckItem `json:"items"`
}

// checkRuleSets 逐个拉取规则集，返回每个规则集的可用性和实际使用的加速源。
func (s *Server) checkRuleSets(ctx context.Context) ruleSetCheckResp {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	st := s.st.Get()
	res := ruleSetCheckResp{Mirror: sub.Detect(ctx), Total: len(st.RuleSets)}
	res.Items = make([]ruleSetCheckItem, 0, len(st.RuleSets))
	for _, rs := range st.RuleSets {
		body, mirror, err := sub.Fetch(ctx, rs.URL)
		item := ruleSetCheckItem{Name: rs.Name, OK: err == nil, Bytes: len(body), Mirror: mirror}
		if err != nil {
			item.Error = err.Error()
		} else {
			res.OK++
			if mirror != "" {
				res.Mirror = mirror
			}
		}
		res.Items = append(res.Items, item)
	}
	return res
}

type rulesCacheResp struct {
	Items  []ruleset.Status `json:"items"`
	Total  int              `json:"total"`
	Cached int              `json:"cached"`
	Needed int              `json:"needed"`
	Ready  int              `json:"ready"`
	AllOK  bool             `json:"allReady"`
}

// rulesCacheState 汇总当前配置的每条规则集缓存情况。AllOK 只看真正被规则
// 引用的规则集：它们全部有可读且受支持的缓存，订阅才能成功生成内置版本。
func (s *Server) rulesCacheState(st *model.State) rulesCacheResp {
	resp := rulesCacheResp{Items: []ruleset.Status{}, Total: len(st.RuleSets), AllOK: true}
	if s.rules == nil {
		resp.AllOK = false
		return resp
	}
	resp.Items = s.rules.Statuses(st.RuleSets)
	used := st.UsedRuleSets()
	for i, rs := range st.RuleSets {
		stt := resp.Items[i]
		if stt.Cached {
			resp.Cached++
		}
		if used[rs.Name] {
			resp.Needed++
			if stt.Cached && stt.InlineSupported {
				resp.Ready++
			}
		}
	}
	resp.AllOK = resp.Ready == resp.Needed
	return resp
}

func (s *Server) handleRulesCache(w http.ResponseWriter) {
	if s.rules == nil {
		fail(w, 503, "规则缓存尚未初始化")
		return
	}
	writeJSON(w, 200, s.rulesCacheState(s.st.Get()))
}

func (s *Server) handleRulesRefresh(w http.ResponseWriter, r *http.Request) {
	if s.rules == nil {
		fail(w, 503, "规则缓存尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	st := s.st.Get()
	sum := s.rules.Refresh(ctx, st.RuleSets, true)
	log.Printf("手动更新规则内容：成功 %d 个，失败 %d 个", sum.OK, sum.Failed)
	state := s.rulesCacheState(s.st.Get())
	writeJSON(w, 200, struct {
		rulesCacheResp
		Summary ruleset.RefreshSummary `json:"summary"`
	}{state, sum})
}

func (s *Server) handleProxyTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Proxy string `json:"proxy"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "请求解析失败："+err.Error())
		return
	}
	if _, err := outbound.ParseProxy(req.Proxy); err != nil {
		fail(w, 400, err.Error())
		return
	}
	res := outbound.TestProxy(r.Context(), req.Proxy, "", 8*time.Second)
	log.Printf("测试拉取加速代理：%s → ok=%v", res.Host, res.OK)
	writeJSON(w, 200, res)
}

func (s *Server) handleSubAction(w http.ResponseWriter, r *http.Request, rest string) {
	id, action, _ := strings.Cut(rest, "/")
	if id == "" {
		fail(w, 404, "not found")
		return
	}
	switch {
	case action == "" && r.Method == http.MethodDelete:
		err := s.st.Update(func(st *model.State) error {
			kept := st.Subs[:0]
			for _, sb := range st.Subs {
				if sb.ID != id {
					kept = append(kept, sb)
				}
			}
			st.Subs = kept
			return nil
		})
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		writeState(w, s.st.Get())
	case action == "refresh" && r.Method == http.MethodPost:
		cur := s.st.Get()
		var target *model.Subscription
		for i := range cur.Subs {
			if cur.Subs[i].ID == id {
				target = &cur.Subs[i]
			}
		}
		if target == nil {
			fail(w, 404, "订阅不存在")
			return
		}
		// 粘贴原文导入的订阅没有 URL，既不能自动刷新也不能手动刷新；
		// 直接拦下，别把它误标成网络失败，更不能拿空地址去请求上游。
		if strings.TrimSpace(target.URL) == "" {
			fail(w, 400, "该订阅是通过粘贴原文添加的，没有订阅地址，无法刷新；请删除后重新粘贴")
			return
		}
		nodes, format, traffic, trafficText, route, err := loadSubWithRoute(target.URL, "")
		if err != nil {
			_ = s.st.Update(func(st *model.State) error {
				for i := range st.Subs {
					if st.Subs[i].ID == id {
						st.Subs[i].Error = err.Error()
						st.Subs[i].UpdatedAt = store.Now()
					}
				}
				return nil
			})
			fail(w, 502, "刷新失败："+err.Error())
			return
		}
		beforeNames := cur.NodeNames()
		err = s.st.Update(func(st *model.State) error {
			for i := range st.Subs {
				if st.Subs[i].ID == id {
					st.Subs[i].Nodes = nodes
					st.Subs[i].Format = format
					st.Subs[i].Traffic = traffic
					st.Subs[i].TrafficText = trafficText
					st.Subs[i].LastRoute = route
					st.Subs[i].Error = ""
					st.Subs[i].UpdatedAt = store.Now()
				}
			}
			st.SyncMembers(beforeNames)
			return nil
		})
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		writeState(w, s.st.Get())
	default:
		fail(w, 404, "not found")
	}
}

func (s *Server) exportOptions(st *model.State, compat, providerBase string) exporter.Options {
	return exporter.Options{
		InlineRules:  st.Settings.InlineRules,
		Rules:        s.rules,
		Compat:       compat,
		ProviderBase: providerBase,
	}
}

// requestBaseURL 用于把过滤版 rule-provider 指回航标自己；客户端请求订阅时
// 使用的 Host（含端口）就是它稍后拉规则时应访问的地址。
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	st := s.st.Get()
	compat, err := ruleset.NormalizeCompat(r.URL.Query().Get("compat"))
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	res, err := exporter.BuildWithOptions(st, format, s.exportOptions(st, compat, requestBaseURL(r)))
	if err != nil {
		if errors.Is(err, exporter.ErrRulesUnavailable) {
			fail(w, 503, err.Error())
			return
		}
		fail(w, 400, err.Error())
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Type", "application/octet-stream")
		setAttachment(w, res.Filename)
		w.Write(res.Body)
		return
	}
	writeJSON(w, 200, map[string]any{
		"body":         string(res.Body),
		"filename":     res.Filename,
		"warnings":     res.Warnings,
		"bytes":        len(res.Body),
		"inlineRules":  st.Settings.InlineRules && format != "passwall" && format != "pw",
		"pullProxySet": strings.TrimSpace(st.Settings.PullProxy) != "",
		"compat":       compat,
	})
}

// ---------- 订阅分发 ----------

func (s *Server) handleSub(w http.ResponseWriter, r *http.Request) {
	st := s.st.Get()
	target := strings.ToLower(r.URL.Query().Get("target"))
	compat, err := ruleset.NormalizeCompat(r.URL.Query().Get("compat"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	log.Printf("订阅请求 target=%q compat=%q ua=%q", target, compat, r.UserAgent())
	format := target
	if format == "" || format == "auto" {
		format = detectFormat(r.UserAgent())
	}
	res, err := exporter.BuildWithOptions(st, format, s.exportOptions(st, compat, requestBaseURL(r)))
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, exporter.ErrRulesUnavailable) {
			code = http.StatusServiceUnavailable
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	setAttachment(w, res.Filename)
	w.Header().Set("Profile-Update-Interval", strconv.Itoa(st.Settings.UpdateInterval))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Hangbiao-Compat", compat)
	if info := trafficHeader(st); info != "" {
		w.Header().Set("Subscription-Userinfo", info)
	}
	w.Write(res.Body)
}

func detectFormat(ua string) string {
	u := strings.ToLower(ua)
	if strings.Contains(u, "passwall") {
		return "passwall"
	}
	if strings.Contains(u, "shadowrocket") {
		return "shadowrocket"
	}
	return "clash"
}

func trafficHeader(st *model.State) string {
	for _, sb := range st.Subs {
		if sb.Traffic != "" {
			return sb.Traffic
		}
	}
	return ""
}

// handleRuleProvider 分发 mihomo 兼容的过滤版规则集内容。原始缓存带摘要校验
// 且每日覆盖，这里只即时生成过滤后的输出，不改写磁盘上的原文。
func (s *Server) handleRuleProvider(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.rules == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/ruleset/")
	if name == "" || strings.ContainsAny(name, "/\\") {
		http.NotFound(w, r)
		return
	}
	key, ext, _ := strings.Cut(name, ".")
	body, err := s.rules.FilteredProvider(key)
	if err != nil {
		if errors.Is(err, ruleset.ErrProviderNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "规则集缓存暂时不可用："+err.Error(), http.StatusServiceUnavailable)
		return
	}
	etag := ruleset.FilteredProviderETag(body)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	switch strings.ToLower(ext) {
	case "yaml", "yml":
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	case "mrs", "dat":
		w.Header().Set("Content-Type", "application/octet-stream")
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(body)
}

// setAttachment 用 ASCII 兜底文件名 + RFC 5987 的 UTF-8 文件名，避免中文在 HTTP 头里乱码。
func setAttachment(w http.ResponseWriter, filename string) {
	var b strings.Builder
	for _, r := range filename {
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		}
	}
	ascii := strings.TrimSpace(b.String())
	if ascii == "" {
		ascii = "hangbiao.yaml"
	}
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", ascii, url.PathEscape(filename)))
}

// ---------- 静态文件 ----------

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(s.static, name)
	if err != nil {
		b, err = fs.ReadFile(s.static, "index.html")
		if err != nil {
			http.Error(w, "前端未构建", http.StatusNotFound)
			return
		}
		name = "index.html"
	}
	ctype := mime.TypeByExtension(filepath.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	w.Header().Set("Content-Type", ctype)
	w.Write(b)
}

// ---------- 内部工具 ----------

func loadSub(rawURL, content string) ([]model.Proxy, string, string, string, error) {
	nodes, format, traffic, trafficText, _, err := loadSubWithRoute(rawURL, content)
	return nodes, format, traffic, trafficText, err
}

// loadSubWithRoute 与 loadSub 相同，并额外返回本次网络拉取实际走的路线
// （由 outbound 定义：proxy / direct）。直接解析粘贴内容时路线为空。
func loadSubWithRoute(rawURL, content string) ([]model.Proxy, string, string, string, string, error) {
	rawURL = strings.TrimSpace(rawURL)
	// 地址栏里填的是明文链接或整段订阅内容时，直接按内容解析，
	// 否则 http.NewRequest 会报 unsupported protocol scheme "hysteria2"
	if content == "" && rawURL != "" && !isHTTPURL(rawURL) {
		content, rawURL = rawURL, ""
	}
	body := []byte(content)
	traffic, trafficText := "", ""
	if len(body) == 0 {
		if rawURL == "" {
			return nil, "", "", "", "", fmt.Errorf("缺少订阅地址或订阅内容")
		}
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, "", "", "", "", err
		}
		req.Header.Set("User-Agent", "clash.meta/1.18.0 hangbiao")
		req.Header.Set("Accept", "*/*")
		resp, route, err := outbound.Do(context.Background(), 45*time.Second, req)
		if err != nil {
			return nil, "", "", "", "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, "", "", "", "", fmt.Errorf("上游返回 HTTP %d", resp.StatusCode)
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if err != nil {
			return nil, "", "", "", "", err
		}
		traffic, trafficText = humanTraffic(resp.Header.Get("Subscription-Userinfo"))
		nodes, format, err := sub.Parse(body)
		if err != nil {
			return nil, "", "", "", "", err
		}
		return nodes, format, traffic, trafficText, route, nil
	}
	nodes, format, err := sub.Parse(body)
	if err != nil {
		return nil, "", "", "", "", err
	}
	return nodes, format, traffic, trafficText, "", nil
}

func humanTraffic(h string) (string, string) {
	if strings.TrimSpace(h) == "" {
		return "", ""
	}
	vals := map[string]float64{}
	for _, part := range strings.Split(h, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil {
			vals[strings.ToLower(k)] = f
		}
	}
	gb := func(b float64) string { return fmt.Sprintf("%.1f GB", b/(1024*1024*1024)) }
	used := vals["upload"] + vals["download"]
	desc := fmt.Sprintf("已用 %s", gb(used))
	if vals["total"] > 0 {
		desc += fmt.Sprintf(" / 共 %s", gb(vals["total"]))
	}
	if exp := vals["expire"]; exp > 100000 {
		desc += "，到期 " + time.Unix(int64(exp), 0).Format("2006-01-02")
	}
	return h, desc
}

func isHTTPURL(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

func hostOf(rawURL string) string {
	s := rawURL
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.Index(s, ":"); i >= 0 {
		s = s[:i]
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
