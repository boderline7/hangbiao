package ruleset

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"towerdocker/internal/model"
)

// Expand 把一份规则集内容按默认 mihomo 兼容策略展开成订阅 rules: 的规则行。
// 不支持的类型（如 URL-REGEX）会被跳过；需要原样保留时使用
// ExpandWithOptions 并指定 CompatClashPremium。
func Expand(rs model.RuleSet, body []byte, target, outerParams string) ([]string, error) {
	return ExpandWithOptions(rs, body, target, outerParams, ExpandOptions{})
}

// ExpandWithOptions 把一份规则集内容展开成可以直接写进订阅 rules: 的规则行。
// target 是原 RULE-SET 规则命中的策略，outerParams 是原规则上的附加参数。
//
// 支持 classical / domain / ipcidr 的 text 与 yaml；mrs 是压缩二进制格式，
// 第一版明确拒绝而不猜测内容。mihomo 模式下不支持的类型跳过并回调通知；
// 其它无法解析的写法报错，不静默丢弃。
func ExpandWithOptions(rs model.RuleSet, body []byte, target, outerParams string, opts ExpandOptions) ([]string, error) {
	compat := strings.ToLower(strings.TrimSpace(opts.Compat))
	if compat == "" {
		compat = CompatMihomo
	}
	if compat != CompatMihomo && compat != CompatClashPremium {
		return nil, fmt.Errorf("不支持的兼容模式 %q", opts.Compat)
	}
	if strings.TrimSpace(target) == "" {
		return nil, errors.New("规则目标为空")
	}
	format := strings.ToLower(strings.TrimSpace(rs.Format))
	if format == "" {
		format = "text"
	}
	if format == "mrs" {
		return nil, errors.New("这是 mrs 压缩格式，第一版不支持直接写进订阅")
	}
	if format != "text" && format != "yaml" && format != "yml" {
		return nil, fmt.Errorf("不支持的规则格式 %q", rs.Format)
	}

	payload, err := readPayload(format, body)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, errors.New("内容里没有任何规则")
	}

	behavior := strings.ToLower(strings.TrimSpace(rs.Behavior))
	if behavior == "" {
		behavior = "classical"
	}
	outer, err := parseOuterParams(outerParams)
	if err != nil {
		return nil, err
	}

	out := make([]string, 0, len(payload))
	skipped := 0
	for i, raw := range payload {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		// 过滤发生在展开的输出层：原始缓存正文不改，URL-REGEX 等 mihomo
		// 不支持的类型不进入订阅，并记录具体规则集、行号和原文。
		if behavior == "classical" && compat == CompatMihomo {
			typ := RuleTypeOf(line)
			if !IsMihomoRuleType(typ) {
				skipped++
				if opts.OnSkip != nil {
					opts.OnSkip(SkippedRule{RuleSet: rs.Name, Line: i + 1, Type: typ, Text: line})
				}
				continue
			}
		}
		var rule string
		switch behavior {
		case "classical":
			rule, err = expandClassical(line, target, outer)
		case "domain":
			rule, err = expandDomain(line, target, outer)
		case "ipcidr":
			rule, err = expandIPCIDR(line, target, outer)
		default:
			return nil, fmt.Errorf("不支持的行为类型 %q", rs.Behavior)
		}
		if err != nil {
			return nil, fmt.Errorf("第 %d 行：%w", i+1, err)
		}
		out = append(out, rule)
	}
	if len(out) == 0 {
		if skipped > 0 {
			return out, nil
		}
		return nil, errors.New("内容里只有注释或空行，没有可用规则")
	}
	return out, nil
}

func readPayload(format string, body []byte) ([]string, error) {
	switch format {
	case "text":
		text := strings.TrimPrefix(string(body), "\ufeff")
		// 常见错误页/误配 YAML 被当成明文列表：在缓存时就要识别出来。
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "<") {
			return nil, errors.New("返回的是 HTML/XML 而不是规则文本")
		}
		return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), nil
	case "yaml", "yml":
		text := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
		if strings.HasPrefix(text, "<") {
			return nil, errors.New("返回的是 HTML/XML 而不是 YAML 规则")
		}
		var doc struct {
			Payload []string `yaml:"payload"`
		}
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			return nil, fmt.Errorf("YAML 解析失败：%v", err)
		}
		if doc.Payload == nil {
			return nil, errors.New("YAML 里缺少 payload 列表")
		}
		return doc.Payload, nil
	}
	return nil, fmt.Errorf("不支持的规则格式 %q", format)
}

// splitTopLevel 按不在括号内的逗号切分，逻辑规则 AND/OR/NOT 的 payload 里
// 还有逗号，不能简单地 strings.Split。
func splitTopLevel(line string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range line {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(line[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(line[start:]))
	return out
}

func parseOuterParams(raw string) ([]string, error) {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if p != "no-resolve" && p != "src" {
			return nil, fmt.Errorf("原 RULE-SET 带有不认识的附加参数 %q", p)
		}
		out = append(out, p)
	}
	return out, nil
}

func validRuleType(t string) bool {
	if t == "" || t == "MATCH" || t == "RULE-SET" || t == "SUB-RULE" {
		return false
	}
	for i, r := range t {
		if i == 0 && !unicode.IsUpper(r) {
			return false
		}
		if unicode.IsUpper(r) || unicode.IsDigit(r) || r == '-' {
			continue
		}
		return false
	}
	return true
}

// destinationIPRule 判断规则是否属于「目标 IP」类：只有这类规则才接受
// no-resolve / src，其它规则附加它们会被客户端判为无效。
func destinationIPRule(typ string) bool {
	switch typ {
	case "IP-CIDR", "IP-CIDR6", "IP-SUFFIX", "IP-ASN", "GEOIP":
		return true
	}
	return false
}

func joinRule(typ, value, target string, inner, outer []string) string {
	parts := []string{typ, value, target}
	seen := map[string]bool{}
	for _, m := range inner {
		if !seen[m] {
			seen[m] = true
			parts = append(parts, m)
		}
	}
	if destinationIPRule(typ) {
		for _, m := range outer {
			if !seen[m] {
				seen[m] = true
				parts = append(parts, m)
			}
		}
	}
	return strings.Join(parts, ",")
}

func expandClassical(line, target string, outer []string) (string, error) {
	fields := splitTopLevel(line)
	if len(fields) < 2 {
		return "", fmt.Errorf("无法识别的规则 %q", truncate(line, 80))
	}
	typ := strings.ToUpper(fields[0])
	value := fields[1]
	if !validRuleType(typ) || value == "" {
		return "", fmt.Errorf("无法识别或不适合展开的规则 %q", truncate(line, 80))
	}
	var inner []string
	for _, raw := range fields[2:] {
		m := strings.ToLower(strings.TrimSpace(raw))
		if m != "no-resolve" && m != "src" {
			return "", fmt.Errorf("规则带有不认识的附加参数 %q：%s", truncate(raw, 40), truncate(line, 80))
		}
		inner = append(inner, m)
	}
	return joinRule(typ, value, target, inner, outer), nil
}

func expandIPCIDR(line, target string, outer []string) (string, error) {
	raw := strings.TrimSpace(line)
	if raw == "" {
		return "", errors.New("IP 规则为空")
	}
	var prefix netip.Prefix
	if p, err := netip.ParsePrefix(raw); err == nil {
		prefix = p
	} else if addr, err := netip.ParseAddr(raw); err == nil {
		bits := 128
		if addr.Is4() {
			bits = 32
		}
		prefix = netip.PrefixFrom(addr, bits)
	} else {
		return "", fmt.Errorf("不是合法的 IP 或网段 %q", truncate(raw, 80))
	}
	// mihomo 的 IP-CIDR 同时接受 IPv4 / IPv6，这里统一成同一种主规则。
	return joinRule("IP-CIDR", prefix.Masked().String(), target, nil, outer), nil
}

// expandDomain 把 domain 类规则集里的 Clash 域名通配写法翻成等价的主规则：
// 普通域名是精确 DOMAIN，+.example.com 是 DOMAIN-SUFFIX，.example.com 与
// 含整段 * 的模式用锚定正则表达，保证 "一根 * 只匹配一级" 的语义不变。
func expandDomain(line, target string, outer []string) (string, error) {
	raw := strings.TrimSpace(line)
	if raw == "" {
		return "", errors.New("域名为空")
	}
	lower := strings.ToLower(raw)
	if strings.ContainsAny(lower, "/ \t") || strings.Contains(lower, "..") || strings.HasSuffix(lower, ".") {
		return "", fmt.Errorf("不是合法的域名规则 %q", truncate(raw, 80))
	}
	if strings.HasPrefix(lower, "+.") {
		base := lower[2:]
		if base == "" || strings.ContainsAny(base, "+*") || strings.HasPrefix(base, ".") {
			return "", fmt.Errorf("不支持的通配域名规则 %q", truncate(raw, 80))
		}
		if err := validateDomainLabels(strings.Split(base, ".")); err != nil {
			return "", err
		}
		return joinRule("DOMAIN-SUFFIX", base, target, nil, outer), nil
	}
	parts := strings.Split(lower, ".")
	leadingDot := parts[0] == ""
	if leadingDot {
		if len(parts) < 2 {
			return "", fmt.Errorf("不是合法的域名规则 %q", truncate(raw, 80))
		}
		// 开头的 "." 表示子域名（不包含根域），等价于第一段为 *。
		parts[0] = "*"
	}
	hasWildcard := leadingDot
	for _, p := range parts {
		if p == "" {
			return "", fmt.Errorf("域名里有空标签 %q", truncate(raw, 80))
		}
		if strings.ContainsAny(p, "+") {
			return "", fmt.Errorf("通配符 + 只能写成开头的 +.：%q", truncate(raw, 80))
		}
		if strings.Contains(p, "*") {
			if p != "*" {
				return "", fmt.Errorf("通配符 * 必须独占一级域名：%q", truncate(raw, 80))
			}
			hasWildcard = true
		}
	}
	if !hasWildcard {
		return joinRule("DOMAIN", lower, target, nil, outer), nil
	}
	// 前导点 .example.com 可匹配任意层级的子域名，用 .+ 跨点匹配；
	// 显式 * 只能匹配一级（不含点），用 [^.]+。
	pieces := make([]string, 0, len(parts))
	for i, p := range parts {
		switch {
		case p == "*" && i == 0 && leadingDot:
			pieces = append(pieces, ".+")
		case p == "*":
			pieces = append(pieces, "[^.]+")
		default:
			pieces = append(pieces, regexp.QuoteMeta(p))
		}
	}
	pattern := "^" + strings.Join(pieces, `\.`) + "$"
	return joinRule("DOMAIN-REGEX", pattern, target, nil, outer), nil
}

func validateDomainLabels(parts []string) error {
	for _, p := range parts {
		if p == "" || strings.ContainsAny(p, "*+/ \t") {
			return fmt.Errorf("不是合法的域名 %q", strings.Join(parts, "."))
		}
	}
	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
