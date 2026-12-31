import test from 'node:test'
import assert from 'node:assert/strict'

import {
  activeRuleGroups,
  flattenRulesByGroupRank,
  hasNumberedRules,
  insertNumberedRule,
  reseqRules,
} from './ruleOrder.js'

const groups = [
  { id: 'A', name: '直连' },
  { id: 'B', name: '广告' },
  { id: 'C', name: '代理' },
  { id: 'D', name: '空组' },
]

// 模拟 ACL4SSR：规则带 seq，且不同组的规则交错排列（原始优先级）。
const interleaved = () => [
  { id: 'a1', position: 'A', seq: 1 },
  { id: 'b1', position: 'B', seq: 2 },
  { id: 'a2', position: 'A', seq: 3 },
  { id: 'c1', position: 'C', seq: 4 },
  { id: 'b2', position: 'B', seq: 5 },
]

test('把承载规则的组拖到最前：按新组顺序整体重排并重写 seq，组内顺序不变', () => {
  const gs = groups.map((g) => ({ ...g }))
  const rules = interleaved()
  const before = activeRuleGroups(gs, rules)
  // 把广告组 B 从下标 1 拖到下标 0
  const [moved] = gs.splice(1, 1)
  gs.splice(0, 0, moved)
  assert.notEqual(activeRuleGroups(gs, rules), before)

  const next = flattenRulesByGroupRank(gs, rules)
  assert.notEqual(next, rules, '应返回新数组')
  assert.deepEqual(next.map((r) => r.id), ['b1', 'b2', 'a1', 'a2', 'c1'])
  assert.deepEqual(next.map((r) => r.seq), [1, 2, 3, 4, 5])
})

test('只拖动不承载规则的组时，规则优先级序列不变，不应重排规则', () => {
  const gs = groups.map((g) => ({ ...g }))
  const rules = interleaved()
  const before = activeRuleGroups(gs, rules)
  // 空组 D 从末尾拖到最前，跨过 A/B/C，但没有改变承载规则的组之间相对顺序
  const [moved] = gs.splice(3, 1)
  gs.splice(0, 0, moved)
  assert.equal(activeRuleGroups(gs, rules), before)
})

test('纯手工方案（没有 seq）不进入带序号重排流程', () => {
  const manual = [
    { id: 'r1', position: 'C' },
    { id: 'r2', position: 'A' },
  ]
  assert.equal(hasNumberedRules(manual), false)
  assert.equal(hasNumberedRules(interleaved()), true)
})

test('组内上移/下移交换数组后重写 seq，导出顺序跟随', () => {
  const rules = [
    { id: 'x1', position: 'X', seq: 1 },
    { id: 'x2', position: 'X', seq: 2 },
    { id: 'x3', position: 'X', seq: 3 },
  ]
  ;[rules[0], rules[1]] = [rules[1], rules[0]]
  reseqRules(rules)
  const exported = [...rules].sort((a, b) => a.seq - b.seq).map((r) => r.id)
  assert.deepEqual(exported, ['x2', 'x1', 'x3'])
  assert.deepEqual(rules.map((r) => r.seq), [1, 2, 3])
})

test('带序号方案新增规则：插到本组最后一条之后，而不是全局末尾', () => {
  const fresh = { id: 'a3', position: 'A' }
  const next = insertNumberedRule(groups, interleaved(), fresh)
  assert.deepEqual(next.map((r) => r.id), ['a1', 'b1', 'a2', 'a3', 'c1', 'b2'])
  assert.deepEqual(next.map((r) => r.seq), [1, 2, 3, 4, 5, 6])
})

test('带序号方案给空组新增规则：按组位置插到后面组规则之前', () => {
  const gs = [{ id: 'A' }, { id: 'E' }, { id: 'C' }]
  const rules = [
    { id: 'a1', position: 'A', seq: 1 },
    { id: 'c1', position: 'C', seq: 2 },
    { id: 'a2', position: 'A', seq: 3 },
  ]
  const next = insertNumberedRule(gs, rules, { id: 'e1', position: 'E' })
  assert.deepEqual(next.map((r) => r.id), ['a1', 'e1', 'c1', 'a2'])
  assert.deepEqual(next.map((r) => r.seq), [1, 2, 3, 4])
})

test('带序号方案给排在最后的空组新增规则：追加到末尾', () => {
  const next = insertNumberedRule(groups, interleaved(), { id: 'd1', position: 'D' })
  assert.deepEqual(next.map((r) => r.id), ['a1', 'b1', 'a2', 'c1', 'b2', 'd1'])
  assert.deepEqual(next.map((r) => r.seq), [1, 2, 3, 4, 5, 6])
})
