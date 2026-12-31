package model

import (
	"reflect"
	"testing"
)

func ruleIDs(rs []Rule) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

// 带序号方案：界面调整的是 Rules 切片顺序，写回时归一化 Seq，
// 导出结果必须与切片顺序一致，而不是保留旧序号。
func TestNormalizeRuleSeqFollowsSliceOrder(t *testing.T) {
	st := &State{
		Groups: []Group{{ID: "g1", Name: "A"}, {ID: "g2", Name: "B"}},
		Rules: []Rule{
			{ID: "r1", Seq: 30, Position: "g1"},
			{ID: "r2", Seq: 10, Position: "g2"},
			{ID: "r3", Seq: 20, Position: "g1"},
		},
	}
	st.NormalizeRuleSeq()
	for i, r := range st.Rules {
		if r.Seq != i+1 {
			t.Errorf("Rules[%d].Seq=%d，期望 %d", i, r.Seq, i+1)
		}
	}
	if got := ruleIDs(st.OrderedRules()); !reflect.DeepEqual(got, []string{"r1", "r2", "r3"}) {
		t.Errorf("导出顺序 = %v，期望与切片顺序一致", got)
	}
}

// 全部 Seq 为 0 的手工方案不受影响，仍按策略组顺序分桶、组内保持切片顺序。
func TestNormalizeRuleSeqLeavesManualPlanAlone(t *testing.T) {
	st := &State{
		Groups: []Group{{ID: "g1", Name: "后规则组"}, {ID: "g2", Name: "先规则组"}},
		Rules: []Rule{
			{ID: "a1", Position: "g2"},
			{ID: "a2", Position: "g2"},
			{ID: "b1", Position: "g1"},
		},
	}
	st.NormalizeRuleSeq()
	for _, r := range st.Rules {
		if r.Seq != 0 {
			t.Errorf("手工方案不应被写入 Seq：%+v", r)
		}
	}
	if got := ruleIDs(st.OrderedRules()); !reflect.DeepEqual(got, []string{"b1", "a1", "a2"}) {
		t.Errorf("手工方案导出顺序 = %v，期望按组顺序 [b1 a1 a2]", got)
	}
}
