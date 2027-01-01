package exporter

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
	"towerdocker/internal/ruleset"
	"towerdocker/internal/sub"
)

// RuleCache 提供最近一次成功保存的规则集原文；由 ruleset.Manager 实现。
// 导出器只读已经准备好的内容，不在生成订阅的请求里临时下载。
type RuleCache interface {
	Content(rs model.RuleSet) ([]byte, bool, error)
}

// Options 控制同一份状态如何渲染给客户端。
type Options struct {
	// InlineRules 为 true 时把 RULE-SET 展开成实际规则行，并完全不输出
	// rule-providers；缺内容或格式不支持时返回错误，不退回外链。
	InlineRules bool
	Rules       RuleCache
	// Compat 为空保持旧库调用行为（原样输出）；服务端生成订阅时默认传入
	// ruleset.CompatMihomo，clash-premium 则保留 URL-REGEX 等原始类型。
	Compat string
	// ProviderBase 是过滤版 rule-provider 的本地基址，例如
	// http://192.168.2.1:8630；仅 mihomo 兼容的非内置模式使用。
	ProviderBase string
}

// ErrRulesUnavailable 表示开启内置后仍有规则集没有可用的已保存内容。
// API 据此返回 503（需要先准备规则），而不是 400 参数错误。
var ErrRulesUnavailable = errors.New("规则内容还没准备好")

type inlineRenderer struct {
	opts   Options
	bodies map[string][]byte
	warns  []string
	seen   map[string]bool
}

func newInlineRenderer(opts Options) *inlineRenderer {
	return &inlineRenderer{opts: opts, bodies: map[string][]byte{}, seen: map[string]bool{}}
}

func (r *inlineRenderer) mihomoCompat() bool {
	return r.opts.Compat == ruleset.CompatMihomo
}

// bodyOf 读取原始缓存正文（同一规则集只读一次），供内联展开与过滤版
// provider 共用；原始正文不会被修改。
func (r *inlineRenderer) bodyOf(rs *model.RuleSet) ([]byte, error) {
	if body, ok := r.bodies[rs.Name]; ok {
		return body, nil
	}
	if r.opts.Rules == nil {
		return nil, fmt.Errorf("%w：规则集「%s」没有可用的缓存管理器", ErrRulesUnavailable, rs.Name)
	}
	b, cached, err := r.opts.Rules.Content(*rs)
	if err != nil {
		return nil, fmt.Errorf("%w：规则集「%s」%v", ErrRulesUnavailable, rs.Name, err)
	}
	if !cached {
		return nil, fmt.Errorf("%w：规则集「%s」尚未取回或从未成功保存，请先在规则集页更新", ErrRulesUnavailable, rs.Name)
	}
	r.bodies[rs.Name] = b
	return b, nil
}

func (r *inlineRenderer) noteSkip(skipped ruleset.SkippedRule) {
	msg := skipped.CompatWarning()
	// 同一规则集可能被多个策略组引用；同一条被跳过的规则只提示/记日志一次。
	if r.seen[msg] {
		return
	}
	r.seen[msg] = true
	r.warns = append(r.warns, msg)
	log.Printf("[compat][warn] %s", msg)
}

// appendPolicyRule 对所有写出到兼容模式的规则做统一把关，不只是规则集内联。
// 手工规则或预设里的非 mihomo 类型同样跳过并告警，保证最终订阅不含禁用类型。
func (r *inlineRenderer) appendPolicyRule(dst *yaml.Node, line, source string, lineNo int) bool {
	if !r.mihomoCompat() {
		dst.Content = append(dst.Content, scalar(line))
		return true
	}
	typ := ruleset.RuleTypeOf(line)
	if ruleset.IsMihomoRuleType(typ) {
		dst.Content = append(dst.Content, scalar(line))
		return true
	}
	r.noteSkip(ruleset.SkippedRule{RuleSet: source, Line: lineNo, Type: typ, Text: strings.TrimSpace(line)})
	return false
}

func findRuleSet(st *model.State, name string) *model.RuleSet {
	for i := range st.RuleSets {
		if st.RuleSets[i].Name == name {
			return &st.RuleSets[i]
		}
	}
	return nil
}

// expand 把一条 RULE-SET 引用换成实际规则行。同一规则集被多处引用时正文只读一次。
func (r *inlineRenderer) expand(st *model.State, rule model.Rule) ([]string, error) {
	rs := findRuleSet(st, rule.Value)
	if rs == nil {
		return nil, fmt.Errorf("%w：规则引用了不存在的规则集「%s」", ErrRulesUnavailable, rule.Value)
	}
	format := strings.ToLower(strings.TrimSpace(rs.Format))
	if format == "mrs" {
		return nil, fmt.Errorf("规则集「%s」是 mrs 压缩格式，第一版不支持直接写进订阅；请改用明文/YAML 规则集，或关闭“规则直接写进订阅”", rs.Name)
	}
	body, err := r.bodyOf(rs)
	if err != nil {
		return nil, err
	}
	opts := ruleset.ExpandOptions{OnSkip: r.noteSkip}
	if r.mihomoCompat() {
		opts.Compat = ruleset.CompatMihomo
	} else {
		opts.Compat = ruleset.CompatClashPremium
	}
	lines, err := ruleset.ExpandWithOptions(*rs, body, rule.Target, rule.Params, opts)
	if err != nil {
		return nil, fmt.Errorf("规则集「%s」无法写进订阅：%v", rs.Name, err)
	}
	return lines, nil
}

// providerURL 返回非内置模式下该规则集的 URL。mihomo 兼容模式对 classical
// 明文/YAML 规则集返回本机过滤版地址（原文保持不动）；其它情况沿用原逻辑。
func (r *inlineRenderer) providerURL(rs model.RuleSet) (string, error) {
	if !r.mihomoCompat() || !ruleset.RequiresProviderFiltering(rs, ruleset.CompatMihomo) {
		return sub.RewriteURL(rs.URL), nil
	}
	body, err := r.bodyOf(&rs)
	if err != nil {
		return "", err
	}
	if _, err := ruleset.FilterProvider(rs, body, ruleset.CompatMihomo, r.noteSkip); err != nil {
		return "", fmt.Errorf("规则集「%s」生成 mihomo 兼容内容失败：%v", rs.Name, err)
	}
	base := strings.TrimRight(strings.TrimSpace(r.opts.ProviderBase), "/")
	if base == "" {
		return "", fmt.Errorf("%w：规则集「%s」缺少本地分发地址", ErrRulesUnavailable, rs.Name)
	}
	return base + "/ruleset/" + ruleset.ProviderFileName(rs), nil
}
