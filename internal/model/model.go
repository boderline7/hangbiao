// Package model 定义航标（hangbiao）的核心数据结构。
//
// 关键设计：策略组是一个有序列表，下标即匹配优先级。规则挂在某个策略组的
// 位置上（Rule.Position = 组 ID）。手工方案的 Rule.Seq 全为 0，导出时按组
// 的先后顺序把各组的规则依次摊平；从 ACL4SSR ini 同步来的方案带 Seq，
// 初始保留上游规则源的原始顺序，用户在界面上拖动含规则的组或调整组内
// 规则时，由 NormalizeRuleSeq 把显式优先级写回 Seq。
package model

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
	"sync"
)

func NewID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "00000000"
	}
	return hex.EncodeToString(b)
}

// Proxy 是原样透传的节点字典（来自订阅），只在需要读名字时用方法取。
type Proxy map[string]any

func (p Proxy) Name() string {
	if v, ok := p["name"].(string); ok {
		return v
	}
	return ""
}

func (p Proxy) String(key string) string {
	if v, ok := p[key].(string); ok {
		return v
	}
	return ""
}

func (p Proxy) Int(key string) int {
	switch v := p[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func (p Proxy) Bool(key string) bool {
	if v, ok := p[key].(bool); ok {
		return v
	}
	return false
}

// Group 策略组。顺序由所在切片下标决定。
type Group struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"` // select | url-test | fallback | load-balance
	Icon     string   `json:"icon,omitempty"`
	URL      string   `json:"url,omitempty"`
	Interval int      `json:"interval,omitempty"`
	Members  []string `json:"members"`
	Note     string   `json:"note,omitempty"`
	// Hidden 对应 mihomo 的 hidden: true，用于地区组的「延迟优选」等内部组。
	Hidden bool `json:"hidden,omitempty"`
	// FilterInclude / FilterExclude 是本组对节点成员的正则筛选，一行一条。
	// 包含为空表示不限制；"全部节点"展开的节点与手工加入的节点都参与筛选，
	// DIRECT/REJECT 等特殊目标与策略组名不参与。
	FilterInclude string `json:"filterInclude,omitempty"`
	FilterExclude string `json:"filterExclude,omitempty"`
}

// Rule 一条规则。Position 决定它在导出结果中的位置（哪个组的段里），
// Target 是命中后走向哪里（组名 / REJECT / DIRECT）。
// Seq 非 0 时按 Seq 排序，用于上游那种「规则按规则源顺序排列」的方案。
type Rule struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	Target   string `json:"target"`
	Position string `json:"position"`
	Params   string `json:"params,omitempty"`
	Seq      int    `json:"seq,omitempty"`
}

func (r Rule) Line() string {
	parts := []string{r.Type, r.Value, r.Target}
	if r.Params != "" {
		parts = append(parts, r.Params)
	}
	return strings.Join(parts, ",")
}

// RuleSet 对应客户端的 rule-providers。
type RuleSet struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Behavior string `json:"behavior"` // domain | ipcidr | classical
	Format   string `json:"format"`   // yaml | text | mrs
	URL      string `json:"url"`
	Path     string `json:"path"`
	Interval int    `json:"interval"`
}

type Subscription struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	Nodes       []Proxy `json:"nodes"`
	UpdatedAt   string  `json:"updatedAt"`
	Error       string  `json:"error,omitempty"`
	Traffic     string  `json:"traffic,omitempty"`
	TrafficText string  `json:"trafficText,omitempty"`
	Format      string  `json:"format,omitempty"`
	// LastRoute 记录最近一次成功拉取走的是加速代理还是直连（proxy / direct），
	// 由粘贴内容导入的订阅没有网络拉取，保持为空。
	LastRoute string `json:"lastRoute,omitempty"`
}

type Settings struct {
	Title              string `json:"title"`
	MixedPort          int    `json:"mixedPort"`
	Mode               string `json:"mode"`
	LogLevel           string `json:"logLevel"`
	AllowLAN           bool   `json:"allowLan"`
	DisableDNS         bool   `json:"disableDns,omitempty"`
	TunEnabled         bool   `json:"tunEnabled,omitempty"`
	TailscaleDisabled  bool   `json:"tailscaleDisabled,omitempty"`
	LocalIPDisabled    bool   `json:"localIpDisabled,omitempty"`
	VerysyncDisabled   bool   `json:"verysyncDisabled,omitempty"`
	BtDisabled         bool   `json:"btDisabled,omitempty"`
	CommonOnlyDisabled bool   `json:"commonOnlyDisabled,omitempty"`
	UpdateInterval     int    `json:"updateInterval"`
	IPv6Disabled       bool   `json:"ipv6Disabled,omitempty"`
	// FilterInclude / FilterExclude 是节点名正则，一行一条；包含为空表示全收，
	// 命中去重后的节点名即生效（导出、分组、订阅分发都走这份筛选结果）。
	FilterInclude string `json:"filterInclude,omitempty"`
	FilterExclude string `json:"filterExclude,omitempty"`
	// PresetID 记录当前方案来源，例如 acl4ssr-full 或 acl4ssr-full@upstream
	// （后者表示分组/规则来自运行时同步的 ACL4SSR ini）。
	PresetID string `json:"presetId,omitempty"`
	// InlineRules 打开后把规则集内容直接展开进订阅的 rules，不再让客户端
	// 去外网下载；关闭时保持原来的 RULE-SET + rule-providers 引用方式。
	InlineRules bool `json:"inlineRules,omitempty"`
	// PullProxy 是航标服务端自己出网拉取订阅/规则时使用的加速代理，例如
	// http://192.168.1.2:7890 或 socks5://user:pass@host:1080。留空即直连。
	// 它只影响服务端拉取，不会写进生成给客户端的配置。
	PullProxy string `json:"pullProxy,omitempty"`
}

type State struct {
	Version  int            `json:"version"`
	Subs     []Subscription `json:"subs"`
	Groups   []Group        `json:"groups"`
	Rules    []Rule         `json:"rules"`
	RuleSets []RuleSet      `json:"ruleSets"`
	Settings Settings       `json:"settings"`
}

// Nodes 合并所有订阅的节点，按名字去重（后者加序号后缀），再按全局筛选规则过滤。
func (s *State) Nodes() []Proxy {
	// used 记录已经占用的最终节点名，nextSuffix 记录每个原名下一个待尝试的序号。
	// 不能只对原名计数：订阅里可能本来就有 "X 2"，重名节点 "X" 再加后缀时会撞上它，
	// 产出的 YAML 就会出现两个同名 proxy，客户端直接拒绝加载。
	used := map[string]bool{}
	nextSuffix := map[string]int{}
	out := make([]Proxy, 0, 64)
	for _, sub := range s.Subs {
		for _, p := range sub.Nodes {
			name := p.Name()
			if name == "" {
				continue
			}
			if !s.nodeAllowed(name) {
				continue
			}
			if !used[name] {
				used[name] = true
				if nextSuffix[name] == 0 {
					nextSuffix[name] = 1
				}
				out = append(out, p)
				continue
			}
			n := nextSuffix[name]
			var candidate string
			for {
				n++
				candidate = name + " " + itoa(n)
				if !used[candidate] {
					break
				}
			}
			nextSuffix[name] = n
			used[candidate] = true
			if nextSuffix[candidate] == 0 {
				nextSuffix[candidate] = 1
			}
			clone := Proxy{}
			for k, v := range p {
				clone[k] = v
			}
			clone["name"] = candidate
			out = append(out, clone)
		}
	}
	return out
}

// SyncMembers 在节点集合变化之后把策略组成员同步到最新节点：
// 已经消失的节点从成员里摘掉，新出现的节点补进「原本收全了所有节点」的组，
// 以及带正则筛选的组（新节点同样要过一遍该组的包含/不包含规则）。
// before 是变化前的节点名单（筛选之后的最终名单）。
// 手动添加节点、订阅刷新（自动或手动）都走这里，所以不用重新载入方案，
// 分组就会跟着节点数量一起变。只收部分节点的组（按地区、按关键词筛选的组）
// 不会被塞进不相关的节点。
func (s *State) SyncMembers(before []string) {
	after := s.NodeNames()
	afterSet := make(map[string]bool, len(after))
	for _, n := range after {
		afterSet[n] = true
	}
	beforeSet := make(map[string]bool, len(before))
	for _, n := range before {
		beforeSet[n] = true
	}
	groupSet := make(map[string]bool, len(s.Groups))
	for _, g := range s.Groups {
		groupSet[g.Name] = true
	}

	for i := range s.Groups {
		g := &s.Groups[i]
		switch g.Type {
		case "select", "url-test", "fallback", "load-balance":
		default:
			continue
		}

		// 是否「收全了所有节点」必须在摘除成员之前判断：节点改名或下线后，
		// 成员里会残留旧名字，先prune再判断就永远判定为「只收部分节点」，
		// 新节点再也进不来——这正是「节点数变了、组里没变」的原因。
		hasNodesSentinel := false
		for _, m := range g.Members {
			if m == "$nodes" {
				hasNodesSentinel = true
				break
			}
		}
		hadAll := len(before) > 0
		if hadAll {
			memberSet := make(map[string]bool, len(g.Members))
			for _, m := range g.Members {
				memberSet[m] = true
			}
			for _, n := range before {
				if !memberSet[n] {
					hadAll = false
					break
				}
			}
		}

		// 摘掉已经不存在的节点；特殊目标（$nodes/$groups/$regions/DIRECT/REJECT）
		// 与其他策略组名保留。这里允许成员暂时清空，等新节点补进来后再兜底。
		if len(g.Members) > 0 {
			kept := make([]string, 0, len(g.Members))
			for _, m := range g.Members {
				switch {
				case isPlaceholderMember(m) || IsBuiltinTarget(m):
					kept = append(kept, m)
				case afterSet[m] || groupSet[m]:
					kept = append(kept, m)
				}
			}
			g.Members = kept
		}

		// $nodes 是导出时动态展开的，不需要写死成员。
		if hasNodesSentinel {
			if len(g.Members) == 0 {
				g.Members = []string{"$nodes"}
			}
			continue
		}
		// 既没收全节点、也没有筛选规则的组是「手工挑选」的，不该被自动改写。
		if !hadAll && g.FilterInclude == "" && g.FilterExclude == "" {
			if len(g.Members) == 0 {
				g.Members = []string{"DIRECT"}
			}
			continue
		}

		seen := make(map[string]bool, len(g.Members)+len(after))
		for _, m := range g.Members {
			seen[m] = true
		}
		for _, n := range after {
			if seen[n] || beforeSet[n] {
				continue
			}
			if !g.AllowsNode(n) {
				continue
			}
			seen[n] = true
			g.Members = append(g.Members, n)
		}
		// 机场整批换名字时旧成员会全部被摘掉，补完新节点仍为空就兜底 DIRECT，别留空组。
		if len(g.Members) == 0 {
			g.Members = []string{"DIRECT"}
		}
	}
}

// PruneMembers 清掉成员里已经不存在的节点与策略组引用。
// 删除订阅/节点、修改节点筛选条件之后，分组成员会跟着自动消失，不留悬空 chip。
func (s *State) PruneMembers() {
	nodeSet := make(map[string]bool, len(s.Subs))
	for _, n := range s.NodeNames() {
		nodeSet[n] = true
	}
	groupSet := make(map[string]bool, len(s.Groups))
	for _, g := range s.Groups {
		groupSet[g.Name] = true
	}
	for i := range s.Groups {
		g := &s.Groups[i]
		if len(g.Members) == 0 {
			continue
		}
		kept := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			switch {
			case isPlaceholderMember(m) || IsBuiltinTarget(m):
				kept = append(kept, m)
			case nodeSet[m] || groupSet[m]:
				kept = append(kept, m)
			}
		}
		if len(kept) == 0 {
			kept = []string{"DIRECT"}
		}
		g.Members = kept
	}
}

// isPlaceholderMember 判断是否为导出时动态展开的成员占位符。
func isPlaceholderMember(m string) bool {
	switch m {
	case "$nodes", "$groups", "$regions":
		return true
	}
	return false
}

// IsBuiltinTarget 判断是否为客户端内置策略，而不是节点名或自定义策略组名。
// 这些名字不受节点增删与悬空引用清理影响，界面也允许直接把 PASS / REJECT-DROP
// 等加入策略组，所以必须和自定义成员一样保留。
func IsBuiltinTarget(m string) bool {
	switch m {
	case "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL":
		return true
	}
	return false
}

// PruneRuleTargets 移除指向已不存在策略组的规则，返回移除条数。
// 规则只能落到当前存在的策略组或内置策略；删除策略组后若只删组内规则，
// 其它组里指向它的规则仍会写进配置，导致客户端报 proxy not found。
func (s *State) PruneRuleTargets() int {
	groupSet := make(map[string]bool, len(s.Groups))
	for _, g := range s.Groups {
		groupSet[g.Name] = true
	}
	kept := make([]Rule, 0, len(s.Rules))
	removed := 0
	for _, r := range s.Rules {
		if IsBuiltinTarget(r.Target) || groupSet[r.Target] {
			kept = append(kept, r)
			continue
		}
		removed++
	}
	s.Rules = kept
	return removed
}

// filterCache 缓存已编译的正则，避免每次导出都重新 Compile。
var filterCache sync.Map

func compilePatterns(raw string) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if v, ok := filterCache.Load(line); ok {
			out = append(out, v.(*regexp.Regexp))
			continue
		}
		re, err := regexp.Compile(line)
		if err != nil {
			continue
		}
		filterCache.Store(line, re)
		out = append(out, re)
	}
	return out
}

// nodeAllowed：包含列表非空时必须命中其一，随后任一排除规则命中即丢弃。
func (s *State) nodeAllowed(name string) bool {
	if inc := compilePatterns(s.Settings.FilterInclude); len(inc) > 0 {
		matched := false
		for _, re := range inc {
			if re.MatchString(name) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, re := range compilePatterns(s.Settings.FilterExclude) {
		if re.MatchString(name) {
			return false
		}
	}
	return true
}

// AllowsNode 判断节点名是否通过本组的包含/排除筛选，规则与全局筛选一致。
func (g Group) AllowsNode(name string) bool {
	if inc := compilePatterns(g.FilterInclude); len(inc) > 0 {
		matched := false
		for _, re := range inc {
			if re.MatchString(name) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, re := range compilePatterns(g.FilterExclude) {
		if re.MatchString(name) {
			return false
		}
	}
	return true
}

// NodeNames 返回去重后的节点名清单。
func (s *State) NodeNames() []string {
	ns := s.Nodes()
	out := make([]string, 0, len(ns))
	for _, p := range ns {
		out = append(out, p.Name())
	}
	return out
}

func (s *State) GroupIndex() map[string]int {
	idx := make(map[string]int, len(s.Groups))
	for i, g := range s.Groups {
		idx[g.ID] = i
	}
	return idx
}

// RulesByGroup 把规则按 Position 分桶，桶内保持原有相对顺序。
func (s *State) RulesByGroup() map[string][]Rule {
	out := make(map[string][]Rule, len(s.Groups))
	for _, r := range s.Rules {
		out[r.Position] = append(out[r.Position], r)
	}
	return out
}

// OrderedRules 摊平所有规则。规则带 Seq 时按 Seq 排（上游方案按规则源顺序），
// Seq 为 0 的规则（旧数据或手工新增）排在带 Seq 的后面，仍按组顺序。
func (s *State) OrderedRules() []Rule {
	numbered := false
	for _, r := range s.Rules {
		if r.Seq > 0 {
			numbered = true
			break
		}
	}
	fallback := s.rulesByGroupOrder()
	if !numbered {
		return fallback
	}
	head, tail := make([]Rule, 0, len(s.Rules)), make([]Rule, 0, len(s.Rules))
	for _, r := range fallback {
		if r.Seq > 0 {
			head = append(head, r)
		} else {
			tail = append(tail, r)
		}
	}
	sort.SliceStable(head, func(i, j int) bool { return head[i].Seq < head[j].Seq })
	return append(head, tail...)
}

// NormalizeRuleSeq 把带序号方案（ACL4SSR 同步来的、Seq>0）的 Seq 按当前
// Rules 切片顺序重排为 1..N。带序号方案的 Rules 顺序就是显式优先级：
// 界面的组内上移/下移、拖动含规则的策略组都会直接调整这个顺序，再由这里
// 写回 Seq，导出时按 Seq 排序的结果才和界面上的顺序一致。
// 全部 Seq 为 0 的手工方案保持不变，仍由策略组顺序决定优先级。
func (s *State) NormalizeRuleSeq() {
	numbered := false
	for _, r := range s.Rules {
		if r.Seq > 0 {
			numbered = true
			break
		}
	}
	if !numbered {
		return
	}
	for i := range s.Rules {
		s.Rules[i].Seq = i + 1
	}
}

func (s *State) rulesByGroupOrder() []Rule {
	buckets := s.RulesByGroup()
	out := make([]Rule, 0, len(s.Rules))
	for _, g := range s.Groups {
		out = append(out, buckets[g.ID]...)
		delete(buckets, g.ID)
	}
	orphan := make([]Rule, 0)
	for _, rs := range buckets {
		orphan = append(orphan, rs...)
	}
	return append(out, orphan...)
}

// DefaultFilterExclude 是默认排除的机场信息类节点名
// （客服 / 流量 / 到期 / 机场 / 剩余 / 建议 / 重启 / 网络 / 支持）。
const DefaultFilterExclude = `客服|流量|到期|机场|剩余|建议|重启|网络|支持`

// FinalTarget 返回 MATCH 的落点：始终是最后一个策略组，不再单独维护一个设置项。
func (s *State) FinalTarget() string {
	if len(s.Groups) > 0 {
		return s.Groups[len(s.Groups)-1].Name
	}
	return "DIRECT"
}

func (s *State) GroupByName(name string) *Group {
	for i := range s.Groups {
		if s.Groups[i].Name == name {
			return &s.Groups[i]
		}
	}
	return nil
}

func (s *State) RuleSetByID(id string) *RuleSet {
	for i := range s.RuleSets {
		if s.RuleSets[i].ID == id {
			return &s.RuleSets[i]
		}
	}
	return nil
}

// UsedRuleSets 返回被规则实际引用的规则集名字。
func (s *State) UsedRuleSets() map[string]bool {
	used := map[string]bool{}
	for _, r := range s.Rules {
		if strings.EqualFold(r.Type, "RULE-SET") {
			used[r.Value] = true
		}
	}
	return used
}

// Normalize 补齐缺失的 ID 与默认值，保证任何一次保存后状态自洽。
func (s *State) Normalize() {
	if s.Version == 0 {
		s.Version = 1
	}
	// 空切片不能留 nil：JSON 会序列化成 null，前端按数组遍历会直接报错
	if s.Subs == nil {
		s.Subs = []Subscription{}
	}
	if s.Groups == nil {
		s.Groups = []Group{}
	}
	if s.Rules == nil {
		s.Rules = []Rule{}
	}
	if s.RuleSets == nil {
		s.RuleSets = []RuleSet{}
	}
	for i := range s.Groups {
		if s.Groups[i].ID == "" {
			s.Groups[i].ID = NewID()
		}
		if s.Groups[i].Type == "" {
			s.Groups[i].Type = "select"
		}
		if s.Groups[i].Members == nil {
			s.Groups[i].Members = []string{}
		}
	}
	for i := range s.Rules {
		if s.Rules[i].ID == "" {
			s.Rules[i].ID = NewID()
		}
		if s.Rules[i].Params == "" && needsNoResolve(s.Rules[i].Type) {
			s.Rules[i].Params = "no-resolve"
		}
	}
	for i := range s.RuleSets {
		if s.RuleSets[i].ID == "" {
			s.RuleSets[i].ID = NewID()
		}
		if s.RuleSets[i].Behavior == "" {
			s.RuleSets[i].Behavior = "domain"
		}
		// ACL4SSR 的 .list 都是纯文本规则行，按 yaml 解析会报 payload 缺失。
		if s.RuleSets[i].Format == "yaml" && strings.HasSuffix(s.RuleSets[i].URL, ".list") {
			s.RuleSets[i].Format = "text"
		}
		if s.RuleSets[i].Format == "" {
			s.RuleSets[i].Format = "text"
		}
		if s.RuleSets[i].Interval == 0 {
			s.RuleSets[i].Interval = 86400
		}
		if s.RuleSets[i].Path == "" {
			s.RuleSets[i].Path = "./ruleset/" + s.RuleSets[i].Name + "." + s.RuleSets[i].Format
		}
	}
	if s.Settings.MixedPort == 0 {
		s.Settings.MixedPort = 7890
	}
	if s.Settings.Mode == "" {
		s.Settings.Mode = "rule"
	}
	if s.Settings.LogLevel == "" {
		s.Settings.LogLevel = "info"
	}
	if s.Settings.UpdateInterval == 0 {
		s.Settings.UpdateInterval = 24
	}
	if s.Settings.Title == "" || s.Settings.Title == "塔台-docker" {
		s.Settings.Title = "航标"
	}
	// 机场信息类节点（客服、流量、到期、机场、剩余）默认不参与导出。
	if strings.TrimSpace(s.Settings.FilterExclude) == "" {
		s.Settings.FilterExclude = DefaultFilterExclude
	}
}

func needsNoResolve(t string) bool {
	switch strings.ToUpper(t) {
	case "IP-CIDR", "IP-CIDR6", "IP6-CIDR", "GEOIP":
		return true
	}
	return false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := make([]byte, 0, 4)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	if neg {
		return "-" + string(buf)
	}
	return string(buf)
}

// SortRuleSetsByName 供界面稳定展示。
func (s *State) SortRuleSetsByName() {
	sort.SliceStable(s.RuleSets, func(i, j int) bool {
		return s.RuleSets[i].Name < s.RuleSets[j].Name
	})
}
