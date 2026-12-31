package model

import (
	"reflect"
	"testing"
)

func TestSyncMembersAppends(t *testing.T) {
	st := &State{
		Subs: []Subscription{{Nodes: []Proxy{{"name": "旧节点A"}, {"name": "旧节点B"}}}},
		Groups: []Group{
			{Name: "节点选择", Type: "select", Members: []string{"自动", "DIRECT", "旧节点A", "旧节点B"}},
			{Name: "自动", Type: "url-test", Members: []string{"旧节点A", "旧节点B"}},
			{Name: "香港", Type: "select", Members: []string{"旧节点A"}},
		},
	}
	before := st.NodeNames()
	st.Subs = append(st.Subs, Subscription{Nodes: []Proxy{{"name": "新节点C"}}})
	st.SyncMembers(before)

	want := map[string][]string{
		"节点选择": {"自动", "DIRECT", "旧节点A", "旧节点B", "新节点C"},
		"自动":   {"旧节点A", "旧节点B", "新节点C"},
		"香港":   {"旧节点A"},
	}
	for _, g := range st.Groups {
		if !reflect.DeepEqual(g.Members, want[g.Name]) {
			t.Errorf("「%s」成员 = %v，期望 %v", g.Name, g.Members, want[g.Name])
		}
	}
}

func TestSyncMembersNoChange(t *testing.T) {
	st := &State{
		Subs:   []Subscription{{Nodes: []Proxy{{"name": "节点A"}}}},
		Groups: []Group{{Name: "节点选择", Type: "select", Members: []string{"DIRECT", "节点A"}}},
	}
	before := st.NodeNames()
	st.SyncMembers(before)
	if got := st.Groups[0].Members; !reflect.DeepEqual(got, []string{"DIRECT", "节点A"}) {
		t.Errorf("没有新节点时不该改成员，实际 %v", got)
	}
}

// 机场换名字是最常见的「节点数变了、组里没变」场景：
// 旧节点全部消失、新节点全是陌生名字，成员要跟着整体换掉。
func TestSyncMembersRenamed(t *testing.T) {
	st := &State{
		Subs: []Subscription{{Nodes: []Proxy{{"name": "旧节点A"}, {"name": "旧节点B"}}}},
		Groups: []Group{
			{Name: "节点选择", Type: "select", Members: []string{"自动选择", "旧节点A", "旧节点B"}},
			{Name: "自动选择", Type: "url-test", Members: []string{"旧节点A", "旧节点B"}},
		},
	}
	before := st.NodeNames()
	st.Subs = []Subscription{{Nodes: []Proxy{{"name": "新节点X"}, {"name": "新节点Y"}}}}
	st.SyncMembers(before)

	want := map[string][]string{
		"节点选择": {"自动选择", "新节点X", "新节点Y"},
		"自动选择": {"新节点X", "新节点Y"},
	}
	for _, g := range st.Groups {
		if !reflect.DeepEqual(g.Members, want[g.Name]) {
			t.Errorf("「%s」成员 = %v，期望 %v", g.Name, g.Members, want[g.Name])
		}
	}
}

// 带筛选的组：新节点要重新过一遍包含/不包含规则，不该被无条件塞进去。
func TestSyncMembersRespectFilter(t *testing.T) {
	st := &State{
		Subs: []Subscription{{Nodes: []Proxy{{"name": "美国01"}}}},
		Groups: []Group{
			{Name: "自动选择", Type: "url-test", Members: []string{"美国01"}, FilterExclude: "香港"},
			{Name: "国外媒体", Type: "select", Members: []string{"美国01"}},
		},
	}
	before := st.NodeNames()
	st.Subs = []Subscription{{Nodes: []Proxy{{"name": "美国01"}, {"name": "香港01"}, {"name": "日本01"}}}}
	st.SyncMembers(before)

	if got := st.Groups[0].Members; !reflect.DeepEqual(got, []string{"美国01", "日本01"}) {
		t.Errorf("带排除规则的组 = %v，期望排除香港01 后为 [美国01 日本01]", got)
	}
	if got := st.Groups[1].Members; !reflect.DeepEqual(got, []string{"美国01", "香港01", "日本01"}) {
		t.Errorf("收全节点的组 = %v，期望补上全部新节点", got)
	}
}

// $nodes 是导出时动态展开的占位符，不需要写死成员。
func TestSyncMembersSkipsNodesSentinel(t *testing.T) {
	st := &State{
		Subs:   []Subscription{{Nodes: []Proxy{{"name": "节点A"}}}},
		Groups: []Group{{Name: "自动选择", Type: "url-test", Members: []string{"$nodes"}}},
	}
	before := st.NodeNames()
	st.Subs = []Subscription{{Nodes: []Proxy{{"name": "节点A"}, {"name": "节点B"}}}}
	st.SyncMembers(before)
	if got := st.Groups[0].Members; !reflect.DeepEqual(got, []string{"$nodes"}) {
		t.Errorf("$nodes 组不该被展开成具体成员，实际 %v", got)
	}
}

func TestPruneMembers(t *testing.T) {
	st := &State{
		Subs: []Subscription{{Nodes: []Proxy{{"name": "节点A"}, {"name": "节点B"}}}},
		Groups: []Group{
			{Name: "节点选择", Type: "select", Members: []string{"自动选择", "DIRECT", "节点A", "节点B"}},
			{Name: "自动选择", Type: "url-test", Members: []string{"节点A", "节点B"}},
		},
	}
	// 模拟删除单节点：订阅里只剩节点A
	st.Subs = []Subscription{{Nodes: []Proxy{{"name": "节点A"}}}}
	st.PruneMembers()

	if got := st.Groups[0].Members; !reflect.DeepEqual(got, []string{"自动选择", "DIRECT", "节点A"}) {
		t.Errorf("节点选择成员 = %v，期望删掉已不存在的节点B", got)
	}
	if got := st.Groups[1].Members; !reflect.DeepEqual(got, []string{"节点A"}) {
		t.Errorf("自动选择成员 = %v，期望只剩节点A", got)
	}

	// 全部节点被删掉时，组不能空着
	st.Subs = []Subscription{}
	st.PruneMembers()
	if got := st.Groups[1].Members; !reflect.DeepEqual(got, []string{"DIRECT"}) {
		t.Errorf("节点全删后应兜底 DIRECT，实际 %v", got)
	}
}

// 界面允许把 PASS / REJECT-DROP 等内置策略加进组，它们不是节点也不是自定义组，
// 但清理悬空引用与同步新节点时必须原样保留，不能让保存后成员凭空消失。
func TestBuiltinTargetsSurviveMemberSync(t *testing.T) {
	builtins := []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL"}
	st := &State{
		Subs: []Subscription{{Nodes: []Proxy{{"name": "节点A"}}}},
		Groups: []Group{{
			Name:    "出口",
			Type:    "select",
			Members: append([]string{"节点A"}, builtins...),
		}},
	}
	before := st.NodeNames()
	st.Subs[0].Nodes = append(st.Subs[0].Nodes, Proxy{"name": "节点B"})
	st.SyncMembers(before)

	want := append([]string{"节点A"}, builtins...)
	want = append(want, "节点B")
	if got := st.Groups[0].Members; !reflect.DeepEqual(got, want) {
		t.Fatalf("SyncMembers 后成员 = %v，期望 %v", got, want)
	}

	st.PruneMembers()
	if got := st.Groups[0].Members; !reflect.DeepEqual(got, want) {
		t.Fatalf("PruneMembers 后成员 = %v，期望 %v", got, want)
	}
}

// 组里只有内置策略时，清理不能把整个组改写成只剩 DIRECT。
func TestPruneMembersKeepsOnlyBuiltinTargets(t *testing.T) {
	st := &State{
		Groups: []Group{
			{Name: "拦截", Type: "select", Members: []string{"REJECT-DROP", "REJECT"}},
			{Name: "兜底", Type: "select", Members: []string{"PASS", "GLOBAL"}},
		},
	}
	st.PruneMembers()
	if got := st.Groups[0].Members; !reflect.DeepEqual(got, []string{"REJECT-DROP", "REJECT"}) {
		t.Errorf("拦截组成员 = %v", got)
	}
	if got := st.Groups[1].Members; !reflect.DeepEqual(got, []string{"PASS", "GLOBAL"}) {
		t.Errorf("兜底组成员 = %v", got)
	}
}
