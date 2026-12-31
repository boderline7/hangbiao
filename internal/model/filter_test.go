package model

import "testing"

func names(ps []Proxy) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Name())
	}
	return out
}

func TestNodeFilter(t *testing.T) {
	st := &State{
		Subs: []Subscription{{
			Nodes: []Proxy{
				{"name": "🇭🇰 香港 01", "type": "ss", "server": "a", "port": 1},
				{"name": "🇯🇵 日本 01", "type": "ss", "server": "b", "port": 1},
				{"name": "剩余流量：100 GB", "type": "ss", "server": "c", "port": 1},
			},
		}},
		Settings: Settings{FilterInclude: "香港|HK", FilterExclude: "剩余流量|套餐"},
	}
	if got := names(st.Nodes()); len(got) != 1 || got[0] != "🇭🇰 香港 01" {
		t.Errorf("筛选结果不对：%v", got)
	}

	// 只排除、包含留空 → 其余全部保留
	st.Settings.FilterInclude = ""
	st.Settings.FilterExclude = "剩余流量"
	if got := names(st.Nodes()); len(got) != 2 {
		t.Errorf("只排除时应保留 2 个，实际 %v", got)
	}

	// 非法正则忽略，不影响其它规则
	st.Settings.FilterInclude = ""
	st.Settings.FilterExclude = "["
	if got := names(st.Nodes()); len(got) != 3 {
		t.Errorf("非法正则应被忽略，实际 %v", got)
	}
}

// 重名节点加序号后缀时不能和本来就叫「X 2」的节点撞名，否则导出的 proxies
// 出现重复 name，mihomo 会直接判定配置无效。
func TestNodesDeduplicateWithoutNameCollision(t *testing.T) {
	st := &State{
		Subs: []Subscription{
			{Nodes: []Proxy{{"name": "节点A"}, {"name": "节点A"}, {"name": "节点A 2"}}},
			{Nodes: []Proxy{{"name": "节点A"}, {"name": "节点B"}, {"name": "节点B"}}},
		},
	}
	got := names(st.Nodes())
	want := []string{"节点A", "节点A 2", "节点A 2 2", "节点A 3", "节点B", "节点B 2"}
	if len(got) != len(want) {
		t.Fatalf("节点数 = %d，期望 %d：%v", len(got), len(want), got)
	}
	seen := map[string]bool{}
	for i, name := range got {
		if name != want[i] {
			t.Errorf("第 %d 个节点 = %q，期望 %q（全部：%v）", i+1, name, want[i], got)
		}
		if seen[name] {
			t.Errorf("节点名重复：%q", name)
		}
		seen[name] = true
	}
	// 只改副本的名字，原始订阅里的第一个节点不能被连带改名。
	if st.Subs[0].Nodes[0].Name() != "节点A" {
		t.Errorf("原始节点被改动：%q", st.Subs[0].Nodes[0].Name())
	}
}
