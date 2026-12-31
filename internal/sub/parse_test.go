package sub

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"towerdocker/internal/model"
)

func byName(nodes []model.Proxy, name string) model.Proxy {
	for _, n := range nodes {
		if n.Name() == name {
			return n
		}
	}
	return nil
}

func TestParsePlainURIs(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"vmess-测试","add":"vm.example.com","port":"443","id":"11111111-2222-3333-4444-555555555555","aid":"0","net":"ws","path":"/ws","host":"cdn.example.com","tls":"tls"}`
	body := strings.Join([]string{
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw")) + "@ss.example.com:8388#ss-测试",
		"trojan://pw@tj.example.com:443?sni=tj.example.com&allowInsecure=1#trojan-测试",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON)),
		"vless://uuid@vl.example.com:443?security=reality&sni=www.example.com&pbk=pub&sid=abcd&type=ws&path=%2Fws#vless-测试",
		"hysteria2://pw@hy2.example.com:8443?sni=hy2.example.com&insecure=1&obfs=salamander&obfs-password=obfspw&pinSHA256=AA:BB#hy2-测试",
		"hy2://pw@hy2b.example.com:443#hy2-别名",
		"hysteria://hy1.example.com:36712?auth=hy1pw&peer=hy1.example.com&insecure=1&upmbps=20&downmbps=100#hy1-测试",
		"tuic://uuid:tuicpw@tuic.example.com:443?congestion_control=bbr&alpn=h3&sni=tuic.example.com&allow_insecure=1#tuic-测试",
		"anytls://anypw@anytls.example.com:8443?sni=anytls.example.com&insecure=1#anytls-测试",
	}, "\n")

	nodes, format, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if format != "uri" {
		t.Fatalf("格式应为 uri，实际 %q", format)
	}
	if len(nodes) != 9 {
		t.Fatalf("应解析出 9 个节点，实际 %d", len(nodes))
	}

	want := map[string]string{
		"ss-测试": "ss", "trojan-测试": "trojan", "vmess-测试": "vmess", "vless-测试": "vless",
		"hy2-测试": "hysteria2", "hy2-别名": "hysteria2", "hy1-测试": "hysteria",
		"tuic-测试": "tuic", "anytls-测试": "anytls",
	}
	for name, typ := range want {
		n := byName(nodes, name)
		if n == nil {
			t.Fatalf("缺少节点 %q", name)
		}
		if got := n.String("type"); got != typ {
			t.Errorf("%s 的 type 应为 %s，实际 %s", name, typ, got)
		}
	}

	hy2 := byName(nodes, "hy2-测试")
	if hy2.String("obfs") != "salamander" || hy2.String("obfs-password") != "obfspw" {
		t.Errorf("hysteria2 obfs 未解析：%v", hy2)
	}
	if hy2.Int("port") != 8443 || !hy2.Bool("skip-cert-verify") || hy2.String("sni") != "hy2.example.com" {
		t.Errorf("hysteria2 基础字段不对：%v", hy2)
	}
	if hy2.String("fingerprint") != "AA:BB" {
		t.Errorf("pinSHA256 未映射到 fingerprint：%v", hy2)
	}
	if alias := byName(nodes, "hy2-别名"); alias.Int("port") != 443 || alias.String("password") != "pw" {
		t.Errorf("hy2 别名解析不对：%v", alias)
	}

	hy1 := byName(nodes, "hy1-测试")
	if hy1.String("auth-str") != "hy1pw" || hy1.String("sni") != "hy1.example.com" || hy1.String("up") != "20" || hy1.String("down") != "100" {
		t.Errorf("hysteria v1 字段不对：%v", hy1)
	}

	tuic := byName(nodes, "tuic-测试")
	if tuic.String("uuid") != "uuid" || tuic.String("password") != "tuicpw" || tuic.String("congestion-controller") != "bbr" {
		t.Errorf("tuic 字段不对：%v", tuic)
	}

	any := byName(nodes, "anytls-测试")
	if any.String("password") != "anypw" || any.String("sni") != "anytls.example.com" || !any.Bool("skip-cert-verify") {
		t.Errorf("anytls 字段不对：%v", any)
	}
}

func TestParseBase64List(t *testing.T) {
	raw := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:pw")) + "@a.example.com:8388#b64-ss\n" +
		"hy2://pw@b.example.com:443#b64-hy2"
	enc := base64.StdEncoding.EncodeToString([]byte(raw))
	nodes, format, err := Parse([]byte(enc))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if format != "base64" || len(nodes) != 2 {
		t.Fatalf("期望 base64 格式 2 个节点，实际 %q / %d", format, len(nodes))
	}
}

func TestParseClashPassthrough(t *testing.T) {
	body := `proxies:
  - name: yaml-hy2
    type: hysteria2
    server: h.example.com
    port: 443
    password: pw
    obfs: salamander
    obfs-password: opw
  - name: yaml-ssr
    type: ssr
    server: s.example.com
    port: 8388
    cipher: aes-256-cfb
    password: pw
    protocol: origin
    obfs: plain
`
	nodes, format, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if format != "clash" || len(nodes) != 2 {
		t.Fatalf("期望 clash 格式 2 个节点，实际 %q / %d", format, len(nodes))
	}
}

func TestParseUnknown(t *testing.T) {
	if _, _, err := Parse([]byte("这不是订阅")); err != ErrUnknownFormat {
		t.Fatalf("应返回 ErrUnknownFormat，实际 %v", err)
	}
}

// 分享链接生成器会把 REALITY 目标写成 sni=http://example.com，剥掉协议头。
func TestParseNormalizesSNI(t *testing.T) {
	body := strings.Join([]string{
		"vless://uuid@vl.example.com:443?security=reality&sni=http://vl.example.com&pbk=pub&sid=ab&type=tcp#vl-sni",
		"trojan://pw@tj.example.com:443?sni=HTTPS://tj.example.com/#tj-sni",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"vm-sni","add":"vm.example.com","port":"443","id":"11111111-2222-3333-4444-555555555555","aid":"0","net":"tcp","tls":"tls","sni":"http://vm.example.com"}`)),
		"hysteria2://pw@hy2.example.com:8443?sni=https://hy2.example.com#hy2-sni",
		"tuic://uuid:pw@tuic.example.com:443?sni=http://tuic.example.com#tuic-sni",
		"anytls://pw@any.example.com:8443?sni=https://any.example.com#any-sni",
		"hysteria://hy1.example.com:36712?auth=pw&peer=https://hy1.example.com#hy1-sni",
	}, "\n")
	nodes, _, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	for _, want := range []string{"vl-sni", "tj-sni", "vm-sni", "hy2-sni", "tuic-sni", "any-sni", "hy1-sni"} {
		n := byName(nodes, want)
		if n == nil {
			t.Fatalf("缺少节点 %q", want)
		}
		sni := n.String("sni")
		if sni == "" {
			sni = n.String("servername")
		}
		host, _, _ := strings.Cut(want, "-")
		if sni != host+".example.com" {
			t.Errorf("%s 的 SNI 应为 %s.example.com，实际 %q", want, host, sni)
		}
	}
}

// 新版 Xray 服务端要求 X25519MLKEM768 key share：链接带参数或用 mlkem 加密时
// 写入 reality-opts.support-x25519mlkem768；encryption 原样透传。
func TestParseVlessMLKEM(t *testing.T) {
	withParam := byName(mustParse(t,
		"vless://uuid@vl.example.com:443?security=reality&sni=s.example.com&pbk=pub&sid=ab&support-x25519mlkem768=1&type=tcp#vl-param"), "vl-param")
	ro, ok := withParam["reality-opts"].(map[string]any)
	if !ok || ro["support-x25519mlkem768"] != true {
		t.Errorf("support-x25519mlkem768=1 应写入 reality-opts：%v", withParam)
	}

	withEnc := byName(mustParse(t,
		"vless://uuid@vl.example.com:443?security=reality&sni=s.example.com&pbk=pub&sid=ab&encryption=mlkem768x25519plus.native.0rtt.K1.K2&type=tcp#vl-enc"), "vl-enc")
	ro2, ok := withEnc["reality-opts"].(map[string]any)
	if !ok || ro2["support-x25519mlkem768"] != true {
		t.Errorf("mlkem768x25519plus 加密应自动打开 support-x25519mlkem768：%v", withEnc)
	}
	if withEnc.String("encryption") != "mlkem768x25519plus.native.0rtt.K1.K2" {
		t.Errorf("encryption 未透传：%v", withEnc)
	}

	plain := byName(mustParse(t,
		"vless://uuid@vl.example.com:443?security=reality&sni=s.example.com&pbk=pub&sid=ab&type=tcp#vl-plain"), "vl-plain")
	ro3, _ := plain["reality-opts"].(map[string]any)
	if ro3["support-x25519mlkem768"] == true {
		t.Errorf("普通 REALITY 链接不应带 support-x25519mlkem768：%v", plain)
	}
}

// 明文 trojan（security=none）导入后永远连不上，直接拒绝。
func TestParseRejectsPlaintextTrojan(t *testing.T) {
	base := "trojan://pw@tj.example.com:24132?type=grpc&serviceName=svc"
	nodes := mustParse(t, strings.Join([]string{
		base + "&security=none#明文",
		base + "&security=NONE#大写",
		base + "#默认TLS",
		base + "&security=tls#显式TLS",
	}, "\n"))
	if len(nodes) != 2 {
		t.Fatalf("明文 trojan 应被拒绝，只留 2 个 TLS 节点，实际 %d", len(nodes))
	}
	for _, n := range nodes {
		name := n.Name()
		if name != "默认TLS" && name != "显式TLS" {
			t.Errorf("留下的应是 TLS 节点，实际 %q", name)
		}
	}
}

// SIP002 常见写法：Base64 凭据后跟 host:port/，查询串里带 SIP003 插件参数。
// 路径斜杠不能导致节点被丢弃，插件参数也不能丢，否则客户端握手失败。
func TestParseSSSIP002PluginAndPath(t *testing.T) {
	cred := base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:p@ss:word"))
	obfs := "ss://" + cred + "@ss.example.com:8388/?plugin=" +
		url.QueryEscape("obfs-local;obfs=http;obfs-host=cdn.example.com") + "#obfs"
	// 百分号转义过的 Base64 填充，以及 IPv6 主机。
	encoded := base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pw"))
	padding := len(encoded) - len(strings.TrimRight(encoded, "="))
	padded := strings.TrimRight(encoded, "=") + strings.Repeat("%3D", padding)
	v2ray := "ss://" + padded + "@[2001:db8::1]:443/?plugin=" +
		url.QueryEscape("v2ray-plugin;mode=websocket;tls;host=cdn.example.com;path=/ws") + "#v2ray"
	// 有些生成器不转义分号：url.ParseQuery 会整项丢弃，这里必须也能读出来。
	rawSemi := "ss://" + cred + "@raw.example.com:8388/?plugin=simple-obfs;obfs=tls;obfs-host=raw.example.com#raw-obfs"
	nodes := mustParse(t, strings.Join([]string{obfs, v2ray, rawSemi}, "\n"))
	if len(nodes) != 3 {
		t.Fatalf("应解析出 3 个 SS 节点，实际 %d：%v", len(nodes), nodes)
	}

	a := byName(nodes, "obfs")
	if a == nil {
		t.Fatal("缺少 obfs 节点")
	}
	if a.String("server") != "ss.example.com" || a.Int("port") != 8388 ||
		a.String("cipher") != "chacha20-ietf-poly1305" || a.String("password") != "p@ss:word" {
		t.Errorf("obfs 节点基础字段不对：%v", a)
	}
	if a.String("plugin") != "obfs" {
		t.Errorf("obfs 插件名 = %q", a.String("plugin"))
	}
	ao, _ := a["plugin-opts"].(map[string]any)
	if ao["mode"] != "http" || ao["host"] != "cdn.example.com" {
		t.Errorf("obfs 插件参数不对：%v", ao)
	}

	b := byName(nodes, "v2ray")
	if b == nil {
		t.Fatal("缺少 v2ray-plugin 节点（尾斜杠 / 填充 / IPv6 解析失败）")
	}
	if b.String("server") != "2001:db8::1" || b.Int("port") != 443 ||
		b.String("cipher") != "aes-128-gcm" || b.String("password") != "pw" {
		t.Errorf("v2ray 节点基础字段不对：%v", b)
	}
	if b.String("plugin") != "v2ray-plugin" {
		t.Errorf("v2ray 插件名 = %q", b.String("plugin"))
	}
	bo, _ := b["plugin-opts"].(map[string]any)
	if bo["mode"] != "websocket" || bo["host"] != "cdn.example.com" || bo["path"] != "/ws" || bo["tls"] != true {
		t.Errorf("v2ray-plugin 参数不对：%v", bo)
	}

	c := byName(nodes, "raw-obfs")
	if c == nil {
		t.Fatal("未转义分号的插件参数解析失败")
	}
	co, _ := c["plugin-opts"].(map[string]any)
	if c.String("plugin") != "obfs" || co["mode"] != "tls" || co["host"] != "raw.example.com" {
		t.Errorf("simple-obfs 参数不对：plugin=%q opts=%v", c.String("plugin"), co)
	}
}

func mustParse(t *testing.T, body string) []model.Proxy {
	t.Helper()
	nodes, _, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	return nodes
}
