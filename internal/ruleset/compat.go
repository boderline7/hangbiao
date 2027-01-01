package ruleset

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
)

const (
	// CompatMihomo 按 mihomo / OpenClash 实际支持的类型生成订阅，默认值。
	CompatMihomo = "mihomo"
	// CompatClashPremium 保留原始规则（例如 URL-REGEX），供支持它的客户端使用。
	CompatClashPremium = "clash-premium"
)

// NormalizeCompat 解析 /sub 的 compat 参数；空值按默认 mihomo 处理。
func NormalizeCompat(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", CompatMihomo:
		return CompatMihomo, nil
	case CompatClashPremium:
		return CompatClashPremium, nil
	default:
		return "", fmt.Errorf("不支持的兼容模式 %q（可选 mihomo 或 clash-premium）", raw)
	}
}

// mihomoRuleTypes 对齐 mihomo constant/rule.go 中的 RuleType 以及常用的
// IP-CIDR6 别名。URL-REGEX 是 Clash Premium 专有写法，mihomo 会直接拒绝
// 整份配置，因此不在白名单里。通配符类规则（DOMAIN-WILDCARD、
// PROCESS-NAME-WILDCARD 等）由 mihomo 源码确认支持，不能误删。
var mihomoRuleTypes = map[string]bool{
	"DOMAIN":                true,
	"DOMAIN-SUFFIX":         true,
	"DOMAIN-KEYWORD":        true,
	"DOMAIN-REGEX":          true,
	"DOMAIN-WILDCARD":       true,
	"GEOSITE":               true,
	"IP-CIDR":               true,
	"IP-CIDR6":              true,
	"IP-SUFFIX":             true,
	"IP-ASN":                true,
	"GEOIP":                 true,
	"SRC-GEOIP":             true,
	"SRC-IP-ASN":            true,
	"SRC-IP-CIDR":           true,
	"SRC-IP-SUFFIX":         true,
	"DST-PORT":              true,
	"SRC-PORT":              true,
	"IN-PORT":               true,
	"IN-TYPE":               true,
	"IN-USER":               true,
	"IN-NAME":               true,
	"REMATCH-NAME":          true,
	"PROCESS-NAME":          true,
	"PROCESS-NAME-REGEX":    true,
	"PROCESS-NAME-WILDCARD": true,
	"PROCESS-PATH":          true,
	"PROCESS-PATH-REGEX":    true,
	"PROCESS-PATH-WILDCARD": true,
	"UID":                   true,
	"NETWORK":               true,
	"DSCP":                  true,
	"RULE-SET":              true,
	"SUB-RULE":              true,
	"MATCH":                 true,
	"AND":                   true,
	"OR":                    true,
	"NOT":                   true,
}

// IsMihomoRuleType 判断类型名是否被 mihomo 支持（大小写不敏感）。
func IsMihomoRuleType(typ string) bool {
	return mihomoRuleTypes[strings.ToUpper(strings.TrimSpace(typ))]
}

// RuleTypeOf 取一行规则的首字段并转大写。
func RuleTypeOf(line string) string {
	typ, _, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(line, "\ufeff")), ",")
	return strings.ToUpper(strings.TrimSpace(typ))
}

// SkippedRule 记录一条因客户端不兼容而没有写入输出的规则。
type SkippedRule struct {
	RuleSet string
	Line    int
	Type    string
	Text    string
}

// CompatWarning 是写进导出提示与日志的统一可读描述。
func (s SkippedRule) CompatWarning() string {
	return fmt.Sprintf("mihomo 不支持规则类型 %s，已跳过：规则集「%s」第 %d 行：%s", s.Type, s.RuleSet, s.Line, s.Text)
}

// ExpandOptions 控制规则内容展开时的兼容策略与跳过回调。
type ExpandOptions struct {
	// Compat 为空按 mihomo 处理；clash-premium 保留全部原始规则类型。
	Compat string
	OnSkip func(SkippedRule)
}

// RequiresProviderFiltering 判断某个规则集在 mihomo 兼容模式下是否必须
// 由服务端提供过滤后的内容。domain / ipcidr 和 mrs 不需要改正文。
func RequiresProviderFiltering(rs model.RuleSet, compat string) bool {
	if compat != CompatMihomo {
		return false
	}
	format := normalizeFormat(rs.Format)
	if format == "mrs" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(rs.Behavior)) {
	case "", "classical":
		return true
	}
	return false
}

// ProviderFileName 是过滤版 rule-provider 在 /ruleset/ 下的公开文件名。
// 键只由原始 URL 与格式决定，与原始缓存相同，但磁盘上的原文不会被改动。
func ProviderFileName(rs model.RuleSet) string {
	return Key(rs) + extFor(rs.Format)
}

// FilterProvider 生成供 mihomo 客户端下载的过滤版 rule-provider 内容。
// 原始缓存文件保持原样（并有 SHA-256 校验），过滤只发生在输出层。
func FilterProvider(rs model.RuleSet, body []byte, compat string, onSkip func(SkippedRule)) ([]byte, error) {
	if strings.TrimSpace(compat) == "" {
		compat = CompatMihomo
	}
	if !RequiresProviderFiltering(rs, compat) {
		return append([]byte(nil), body...), nil
	}
	format := normalizeFormat(rs.Format)
	payload, err := readPayload(format, body)
	if err != nil {
		return nil, err
	}
	if format == "text" {
		kept := make([]string, 0, len(payload))
		for i, raw := range payload {
			line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
				kept = append(kept, raw)
				continue
			}
			typ := RuleTypeOf(line)
			if !IsMihomoRuleType(typ) {
				if onSkip != nil {
					onSkip(SkippedRule{RuleSet: rs.Name, Line: i + 1, Type: typ, Text: line})
				}
				continue
			}
			kept = append(kept, raw)
		}
		return []byte(strings.Join(kept, "\n")), nil
	}
	// YAML：重新输出仅含受支持 payload 的文档；注释与原始排版不要求保留。
	kept := make([]string, 0, len(payload))
	for i, raw := range payload {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		typ := RuleTypeOf(line)
		if !IsMihomoRuleType(typ) {
			if onSkip != nil {
				onSkip(SkippedRule{RuleSet: rs.Name, Line: i + 1, Type: typ, Text: line})
			}
			continue
		}
		kept = append(kept, raw)
	}
	out, err := yaml.Marshal(struct {
		Payload []string `yaml:"payload"`
	}{Payload: kept})
	if err != nil {
		return nil, fmt.Errorf("生成过滤后的 YAML 失败：%w", err)
	}
	return out, nil
}

// ErrProviderNotFound 表示请求的过滤版 provider 没有对应的合法缓存。
var ErrProviderNotFound = errors.New("规则集缓存不存在")

// FilteredProvider 按缓存键返回过滤后的 rule-provider 正文，用于本地分发。
// 只读原始缓存并即时过滤，不写回、不改动原始缓存与索引。
func (m *Manager) FilteredProvider(key string) ([]byte, error) {
	if !safeKey(key) {
		return nil, ErrProviderNotFound
	}
	m.mu.RLock()
	e, ok := m.entries[key]
	m.mu.RUnlock()
	if !ok || e.SHA256 == "" {
		return nil, ErrProviderNotFound
	}
	body, err := os.ReadFile(m.contentPath(e.Key, e.Format))
	if os.IsNotExist(err) {
		return nil, ErrProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := checkBytes(e, body); err != nil {
		return nil, errors.New("已保存的规则文件校验不通过，等待重新拉取")
	}
	rs := model.RuleSet{URL: e.URL, Format: e.Format, Behavior: e.Behavior}
	return FilterProvider(rs, body, CompatMihomo, nil)
}

// FilteredProviderETag 返回过滤版正文的强 ETag。
func FilteredProviderETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}
