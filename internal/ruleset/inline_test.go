package ruleset

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"towerdocker/internal/model"
)

func TestExpandClassicalText(t *testing.T) {
	rs := model.RuleSet{Name: "广告", Behavior: "classical", Format: "text"}
	body := "\ufeff# 注释\r\nDOMAIN-KEYWORD,admarvel\r\nDOMAIN-SUFFIX,ads.example\r\n" +
		"IP-CIDR,0.0.0.0/8,no-resolve\r\nAND,((DOMAIN,baidu.com),(NETWORK,UDP))\r\n\r\n"
	got, err := Expand(rs, []byte(body), "🛑 广告拦截", "")
	if err != nil {
		t.Fatalf("展开失败：%v", err)
	}
	want := []string{
		"DOMAIN-KEYWORD,admarvel,🛑 广告拦截",
		"DOMAIN-SUFFIX,ads.example,🛑 广告拦截",
		"IP-CIDR,0.0.0.0/8,🛑 广告拦截,no-resolve",
		"AND,((DOMAIN,baidu.com),(NETWORK,UDP)),🛑 广告拦截",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("展开结果：\n%q\n期望：\n%q", got, want)
	}

	// 原 RULE-SET 上的 no-resolve 只对目标 IP 类规则有意义，不能贴到域名规则后面。
	got, err = Expand(rs, []byte("DOMAIN,a.example\nGEOIP,CN\nIP-CIDR,10.0.0.0/8,no-resolve"), "DIRECT", "no-resolve")
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"DOMAIN,a.example,DIRECT", "GEOIP,CN,DIRECT,no-resolve", "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("附加参数处理不对：%q", got)
	}
}

func TestExpandClassicalYAML(t *testing.T) {
	rs := model.RuleSet{Behavior: "classical", Format: "yaml"}
	body := "payload:\n  - DOMAIN-SUFFIX,google.com\n  - IP-CIDR,127.0.0.0/8,no-resolve\n  - DST-PORT,80\n"
	got, err := Expand(rs, []byte(body), "Proxy", "")
	if err != nil {
		t.Fatalf("展开失败：%v", err)
	}
	want := []string{"DOMAIN-SUFFIX,google.com,Proxy", "IP-CIDR,127.0.0.0/8,Proxy,no-resolve", "DST-PORT,80,Proxy"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("YAML 展开 = %q，期望 %q", got, want)
	}
}

// domain 类的通配写法要按原意转成主规则，尤其 "*" 只能匹配一级域名。
func TestExpandDomainWildcards(t *testing.T) {
	rs := model.RuleSet{Behavior: "domain", Format: "text"}
	body := strings.Join([]string{
		"# comment",
		"books.itunes.apple.com",
		"+.google.com",
		".blogger.com",
		"*.baidu.com",
		"*.*.microsoft.com",
	}, "\n")
	got, err := Expand(rs, []byte(body), "Proxy", "")
	if err != nil {
		t.Fatalf("展开失败：%v", err)
	}
	if len(got) != 5 {
		t.Fatalf("应展开 5 条，实际 %d：%q", len(got), got)
	}
	if got[0] != "DOMAIN,books.itunes.apple.com,Proxy" {
		t.Errorf("普通域名应为精确 DOMAIN：%q", got[0])
	}
	if got[1] != "DOMAIN-SUFFIX,google.com,Proxy" {
		t.Errorf("+. 域名应为 DOMAIN-SUFFIX：%q", got[1])
	}
	check := func(line, pat string, yes, no []string) {
		t.Helper()
		parts := strings.SplitN(line, ",", 3)
		if len(parts) != 3 || parts[0] != "DOMAIN-REGEX" || parts[2] != "Proxy" {
			t.Fatalf("应输出 DOMAIN-REGEX：%q", line)
		}
		re, err := regexp.Compile(parts[1])
		if err != nil {
			t.Fatalf("生成的正则无效 %q：%v", parts[1], err)
		}
		for _, h := range yes {
			if !re.MatchString(h) {
				t.Errorf("%s 应匹配 %s", pat, h)
			}
		}
		for _, h := range no {
			if re.MatchString(h) {
				t.Errorf("%s 不应匹配 %s", pat, h)
			}
		}
	}
	check(got[2], ".blogger.com", []string{"a.blogger.com", "a.b.blogger.com"}, []string{"blogger.com", "notblogger.com"})
	check(got[3], "*.baidu.com", []string{"tieba.baidu.com"}, []string{"baidu.com", "123.tieba.baidu.com"})
	check(got[4], "*.*.microsoft.com", []string{"a.b.microsoft.com"}, []string{"microsoft.com", "a.microsoft.com", "a.b.c.microsoft.com"})

	// YAML 的 domain 同样处理。
	yg, err := Expand(model.RuleSet{Behavior: "domain", Format: "yaml"}, []byte("payload: ['+.example.com', '*.example.org']\n"), "REJECT", "")
	if err != nil || len(yg) != 2 || yg[0] != "DOMAIN-SUFFIX,example.com,REJECT" {
		t.Fatalf("YAML domain 展开不对：%v / %q", err, yg)
	}
}

func TestExpandIPCIDR(t *testing.T) {
	rs := model.RuleSet{Behavior: "ipcidr", Format: "text"}
	got, err := Expand(rs, []byte("192.168.1.0/24\n8.8.8.8\n2001:db8::1\n2001:db8:1::/48\n"), "DIRECT", "no-resolve")
	if err != nil {
		t.Fatalf("展开失败：%v", err)
	}
	want := []string{
		"IP-CIDR,192.168.1.0/24,DIRECT,no-resolve",
		"IP-CIDR,8.8.8.8/32,DIRECT,no-resolve",
		"IP-CIDR,2001:db8::1/128,DIRECT,no-resolve",
		"IP-CIDR,2001:db8:1::/48,DIRECT,no-resolve",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("IP 展开 = %q，期望 %q", got, want)
	}
	if _, err := Expand(rs, []byte("not-an-ip\n"), "DIRECT", ""); err == nil {
		t.Error("非法网段应报错")
	}
}

func TestExpandRejectsBadContent(t *testing.T) {
	cases := []struct {
		name string
		rs   model.RuleSet
		body string
		want string
	}{
		{"mrs", model.RuleSet{Behavior: "classical", Format: "mrs"}, "\x00\x01binary", "mrs"},
		{"html伪装text", model.RuleSet{Behavior: "classical", Format: "text"}, "<!DOCTYPE html><html>bad gateway</html>", "HTML"},
		{"html伪装yaml", model.RuleSet{Behavior: "classical", Format: "yaml"}, "<html>oops</html>", "HTML"},
		{"空内容", model.RuleSet{Behavior: "classical", Format: "text"}, "# only comments\n\n", "没有可用规则"},
		{"yaml无payload", model.RuleSet{Behavior: "classical", Format: "yaml"}, "proxies: []", "缺少 payload"},
		{"坏yaml", model.RuleSet{Behavior: "classical", Format: "yaml"}, "payload: [unterminated", "YAML"},
		{"classical不支持MATCH", model.RuleSet{Behavior: "classical", Format: "text"}, "MATCH,DIRECT", "第 1 行"},
		{"classical不支持RULE-SET", model.RuleSet{Behavior: "classical", Format: "text"}, "RULE-SET,other,DIRECT", "第 1 行"},
		{"未知附加参数", model.RuleSet{Behavior: "classical", Format: "text"}, "DOMAIN,a.example,weird", "不认识的附加参数"},
		{"坏domain", model.RuleSet{Behavior: "domain", Format: "text"}, "bad/path.com", "不是合法"},
		{"domain缺星号一级", model.RuleSet{Behavior: "domain", Format: "text"}, "a*b.example.com", "独占一级"},
		{"未知行为", model.RuleSet{Behavior: "weird", Format: "text"}, "DOMAIN,a.example", "不支持的行为"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Expand(tc.rs, []byte(tc.body), "DIRECT", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望包含 %q 的错误，实际 %v", tc.want, err)
			}
		})
	}
	if _, err := Expand(model.RuleSet{Behavior: "classical", Format: "text"}, []byte("DOMAIN,a.example"), "", ""); err == nil {
		t.Error("空目标应报错")
	}
}
