package api

import (
	"testing"
	"time"

	"towerdocker/internal/model"
)

func TestLoadSubAcceptsPlainLinkInURLField(t *testing.T) {
	link := "hysteria2://test-pw@hy2.example.com:8443/?sni=addons.mozilla.org&insecure=1#Hysteria2-测试"
	nodes, format, _, _, err := loadSub(link, "")
	if err != nil {
		t.Fatalf("地址栏填明文链接应能解析，实际报错：%v", err)
	}
	if format != "uri" || len(nodes) != 1 {
		t.Fatalf("期望 uri 格式 1 个节点，实际 %q / %d", format, len(nodes))
	}
	n := nodes[0]
	if n.String("type") != "hysteria2" || n.String("server") != "hy2.example.com" || n.Int("port") != 8443 {
		t.Errorf("节点基础字段不对：%v", n)
	}
	if n.String("password") != "test-pw" || n.String("sni") != "addons.mozilla.org" || !n.Bool("skip-cert-verify") {
		t.Errorf("节点鉴权字段不对：%v", n)
	}
}

func TestLoadSubRejectsEmpty(t *testing.T) {
	if _, _, _, _, err := loadSub("  ", ""); err == nil {
		t.Fatal("空地址与空内容应报错")
	}
}

func TestDetectFormat(t *testing.T) {
	cases := map[string]string{
		"PassWall/1.0":       "passwall",
		"Shadowrocket/2.2.9": "shadowrocket",
		"clash.meta/1.18.0":  "clash",
		"":                   "clash",
	}
	for ua, want := range cases {
		if got := detectFormat(ua); got != want {
			t.Errorf("detectFormat(%q)=%q，期望 %q", ua, got, want)
		}
	}
}

func TestIsHTTPURL(t *testing.T) {
	cases := map[string]bool{
		"https://example.com/sub": true,
		"HTTP://example.com":      true,
		"hysteria2://a@b:443":     false,
		"ss://xxx":                false,
		"clash://install-config":  false,
	}
	for in, want := range cases {
		if got := isHTTPURL(in); got != want {
			t.Errorf("isHTTPURL(%q)=%v，期望 %v", in, got, want)
		}
	}
}

func TestDueSubIDs(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	st := &model.State{
		Settings: model.Settings{UpdateInterval: 24},
		Subs: []model.Subscription{
			{ID: "fresh", URL: "https://a/sub", UpdatedAt: now.Add(-1 * time.Hour).Format("2006-01-02 15:04:05")},
			{ID: "stale", URL: "https://b/sub", UpdatedAt: now.Add(-25 * time.Hour).Format("2006-01-02 15:04:05")},
			{ID: "never", URL: "https://c/sub", UpdatedAt: ""},
			{ID: "manual", URL: "", UpdatedAt: ""},
		},
	}
	due := dueSubIDs(st, now)
	if due["fresh"] {
		t.Errorf("1 小时前更新过的订阅不该被判为到期")
	}
	if !due["stale"] || !due["never"] {
		t.Errorf("超过 24 小时与从未更新过的订阅都要判为到期，实际 %v", due)
	}
	if due["manual"] {
		t.Errorf("没有 URL 的订阅不参与自动刷新")
	}

	// 间隔为 0 时按 24 小时兜底
	st.Settings.UpdateInterval = 0
	if !dueSubIDs(st, now)["stale"] {
		t.Errorf("更新间隔为 0 时应回退到 24 小时")
	}
	// 间隔改成 48 小时后，25 小时前的订阅不再到期
	st.Settings.UpdateInterval = 48
	if dueSubIDs(st, now)["stale"] {
		t.Errorf("更新间隔为 48 小时时，25 小时前的订阅不该到期")
	}
}
