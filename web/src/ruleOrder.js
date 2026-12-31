// 规则排序工具（纯函数，不依赖 React，便于单独验证）。
//
// 带序号方案（ACL4SSR 载入，seq>0）：Rules 数组顺序就是显式优先级，导出按 seq
// 稳定排序；调整顺序后由 reseqRules / insertNumberedRule 同步写回 seq。
// 纯手工方案（全部 seq 为 0）：后端按策略组分桶导出，这里不需要改写序号。

export const hasNumberedRules = (rules) => rules.some((r) => (r.seq || 0) > 0)

export const reseqRules = (rules) => {
  rules.forEach((r, i) => {
    r.seq = i + 1
  })
  return rules
}

// 按策略组顺序列出「至少承载一条规则」的组，用来判断拖动是否改变了规则优先级。
export const activeRuleGroups = (groups, rules) =>
  JSON.stringify(groups.filter((g) => rules.some((r) => r.position === g.id)).map((g) => g.id))

const groupRank = (groups) => new Map(groups.map((g, i) => [g.id, i]))

// 按新的策略组顺序稳定重排全部规则：组内相对顺序不变，未知归属的规则排到最后。
export function flattenRulesByGroupRank(groups, rules) {
  const rank = groupRank(groups)
  const unknown = groups.length
  const next = rules
    .map((r, i) => ({ r, i, rank: rank.has(r.position) ? rank.get(r.position) : unknown }))
    .sort((a, b) => a.rank - b.rank || a.i - b.i)
    .map((x) => x.r)
  return reseqRules(next)
}

// 把一个新规则插进带序号方案：
// - 本组已有规则：插到本组最后一条之后，组内列表里出现在最下面；
// - 本组还没有规则：按组顺序插到后面组的规则之前；没有更靠后的组就追加到末尾。
export function insertNumberedRule(groups, rules, fresh) {
  let at = -1
  for (let i = rules.length - 1; i >= 0; i--) {
    if (rules[i].position === fresh.position) {
      at = i + 1
      break
    }
  }
  if (at < 0) {
    const rank = groupRank(groups)
    const unknown = groups.length
    const gi = rank.has(fresh.position) ? rank.get(fresh.position) : unknown
    at = rules.length
    for (let i = 0; i < rules.length; i++) {
      const ri = rank.has(rules[i].position) ? rank.get(rules[i].position) : unknown
      if (ri > gi) {
        at = i
        break
      }
    }
  }
  const next = [...rules]
  next.splice(at, 0, fresh)
  return reseqRules(next)
}
