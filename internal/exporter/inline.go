package exporter

import (
	"errors"
	"fmt"
	"strings"

	"towerdocker/internal/model"
	"towerdocker/internal/ruleset"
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
}

// ErrRulesUnavailable 表示开启内置后仍有规则集没有可用的已保存内容。
// API 据此返回 503（需要先准备规则），而不是 400 参数错误。
var ErrRulesUnavailable = errors.New("规则内容还没准备好")

type inlineRenderer struct {
	opts   Options
	bodies map[string][]byte
}

func newInlineRenderer(opts Options) *inlineRenderer {
	return &inlineRenderer{opts: opts, bodies: map[string][]byte{}}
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
	if r.opts.Rules == nil {
		return nil, fmt.Errorf("%w：规则集「%s」没有可用的缓存管理器", ErrRulesUnavailable, rs.Name)
	}
	body, ok := r.bodies[rs.Name]
	if !ok {
		b, cached, err := r.opts.Rules.Content(*rs)
		if err != nil {
			return nil, fmt.Errorf("%w：规则集「%s」%v", ErrRulesUnavailable, rs.Name, err)
		}
		if !cached {
			return nil, fmt.Errorf("%w：规则集「%s」尚未取回或从未成功保存，请先在规则集页更新", ErrRulesUnavailable, rs.Name)
		}
		body = b
		r.bodies[rs.Name] = b
	}
	lines, err := ruleset.Expand(*rs, body, rule.Target, rule.Params)
	if err != nil {
		return nil, fmt.Errorf("规则集「%s」无法写进订阅：%v", rs.Name, err)
	}
	return lines, nil
}
