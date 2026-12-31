package store

import (
	"path/filepath"
	"testing"

	"towerdocker/internal/model"
)

// 删除策略组后，指向它的规则必须在写盘前清理掉，不能留下会让 mihomo
// 报 proxy not found 的悬空目标；内置策略与其它组的规则不受影响。
func TestUpdatePrunesRulesTargetingRemovedGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open：%v", err)
	}
	err = s.Update(func(st *model.State) error {
		st.Groups = []model.Group{
			{ID: "g1", Name: "广告拦截", Type: "select", Members: []string{"REJECT"}},
			{ID: "g2", Name: "节点选择", Type: "select", Members: []string{"DIRECT"}},
			{ID: "g3", Name: "漏网之鱼", Type: "select", Members: []string{"DIRECT"}},
		}
		st.Rules = []model.Rule{
			{ID: "r1", Type: "RULE-SET", Value: "BanAD", Target: "广告拦截", Position: "g1"},
			{ID: "r2", Type: "DOMAIN-SUFFIX", Value: "example.com", Target: "广告拦截", Position: "g2"},
			{ID: "r3", Type: "DOMAIN-SUFFIX", Value: "direct.example", Target: "DIRECT", Position: "g2"},
			{ID: "r4", Type: "DOMAIN-SUFFIX", Value: "node.example", Target: "节点选择", Position: "g2"},
			{ID: "r5", Type: "GEOIP", Value: "CN", Target: "REJECT-DROP", Position: "g2"},
			{ID: "r6", Type: "DOMAIN-SUFFIX", Value: "final.example", Target: "漏网之鱼", Position: "g3"},
		}
		return nil
	})
	if err != nil {
		t.Fatalf("第一次 Update：%v", err)
	}

	// 模拟界面删除「广告拦截」：只把它从策略组列表移除，规则原样提交。
	if err := s.Update(func(st *model.State) error {
		st.Groups = st.Groups[1:]
		return nil
	}); err != nil {
		t.Fatalf("第二次 Update：%v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重新打开：%v", err)
	}
	got := reopened.Get()
	want := []string{"r3", "r4", "r5", "r6"}
	if len(got.Rules) != len(want) {
		t.Fatalf("剩余规则数 = %d，期望 %d：%+v", len(got.Rules), len(want), got.Rules)
	}
	for i, id := range want {
		if got.Rules[i].ID != id {
			t.Errorf("第 %d 条规则 = %s，期望 %s", i, got.Rules[i].ID, id)
		}
	}
	// 节点选择里手选的 DIRECT 也不该被清理连带误删。
	if members := got.Groups[0].Members; len(members) != 1 || members[0] != "DIRECT" {
		t.Errorf("节点选择成员 = %v", members)
	}
}

// 写入后重新打开必须仍然保留 PASS / REJECT-DROP 这类内置成员。
func TestUpdatePersistsBuiltinMembers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open：%v", err)
	}
	if err := s.Update(func(st *model.State) error {
		st.Subs = []model.Subscription{{ID: "s1", Nodes: []model.Proxy{{"name": "节点A"}}}}
		st.Groups = []model.Group{{
			ID: "g1", Name: "出口", Type: "select",
			Members: []string{"节点A", "PASS", "REJECT-DROP"},
		}}
		return nil
	}); err != nil {
		t.Fatalf("Update：%v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重新打开：%v", err)
	}
	got := reopened.Get().Groups[0].Members
	if len(got) != 3 || got[0] != "节点A" || got[1] != "PASS" || got[2] != "REJECT-DROP" {
		t.Fatalf("重新打开后成员 = %v，期望保留 PASS / REJECT-DROP", got)
	}
}

// 带序号方案经界面换序后提交，服务端按数组顺序重写 Seq 并落盘，
// 这样导出（按 Seq 排序）才会反映用户刚做的调整。
func TestUpdateRenumbersNumberedRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open：%v", err)
	}
	if err := s.Update(func(st *model.State) error {
		st.Groups = []model.Group{{ID: "g1", Name: "节点选择", Type: "select", Members: []string{"DIRECT"}}}
		st.Rules = []model.Rule{
			{ID: "a", Type: "DOMAIN-SUFFIX", Value: "a.example", Target: "节点选择", Position: "g1", Seq: 30},
			{ID: "b", Type: "DOMAIN-SUFFIX", Value: "b.example", Target: "节点选择", Position: "g1", Seq: 10},
			{ID: "c", Type: "DOMAIN-SUFFIX", Value: "c.example", Target: "节点选择", Position: "g1", Seq: 20},
		}
		return nil
	}); err != nil {
		t.Fatalf("写入：%v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重新打开：%v", err)
	}
	got := reopened.Get()
	for i, r := range got.Rules {
		if r.Seq != i+1 {
			t.Errorf("Rules[%d] id=%s Seq=%d，期望 %d", i, r.ID, r.Seq, i+1)
		}
	}
	if ids := got.OrderedRules(); ids[0].ID != "a" || ids[1].ID != "b" || ids[2].ID != "c" {
		t.Errorf("导出顺序不对：%+v", ids)
	}
}
