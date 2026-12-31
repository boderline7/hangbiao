import { useEffect, useState } from 'react'

import { api } from '../api'

function formatBytes(n) {
  if (!n) return '0 B'
  if (n >= 1024 * 1024) return (n / 1024 / 1024).toFixed(1) + ' MB'
  if (n >= 1024) return (n / 1024).toFixed(1) + ' KB'
  return n + ' B'
}

function sourceLabel(mirror) {
  if (!mirror) return '直连'
  return mirror.replace(/^https:\/\//, '').replace(/\/$/, '')
}

export default function RuleSets({ state, mutate, toast }) {
  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [behavior, setBehavior] = useState('domain')
  const [format, setFormat] = useState('yaml')
  const [interval, setIntervalValue] = useState('86400')
  const [checking, setChecking] = useState(false)
  const [checks, setChecks] = useState({})
  const [cache, setCache] = useState(null)
  const [refreshingCache, setRefreshingCache] = useState(false)

  // 后台启动后会立即预热，“开启内置”或新增规则集后这里自动跟上进度。
  useEffect(() => {
    let alive = true
    const tick = () =>
      api
        .ruleCache()
        .then((res) => {
          if (alive) setCache(res)
        })
        .catch(() => {})
    tick()
    const id = window.setInterval(tick, 3000)
    return () => {
      alive = false
      window.clearInterval(id)
    }
  }, [])

  const refreshLocal = async () => {
    setRefreshingCache(true)
    try {
      const res = await api.refreshRuleSets()
      setCache(res)
      const s = res.summary || {}
      if (s.failed > 0) {
        toast(
          `更新完成：成功 ${s.ok} 条，失败 ${s.failed} 条。失败原因见下表；有上次成功内容的会继续使用，没有的暂不可用。`,
          'error',
        )
      } else {
        toast(`规则内容已更新：成功 ${s.ok} 条，全部可用`)
      }
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setRefreshingCache(false)
    }
  }

  const used = new Set()
  for (const r of state.rules) {
    if (String(r.type).toUpperCase() === 'RULE-SET') used.add(r.value)
  }

  const add = () => {
    if (!name.trim() || !url.trim()) {
      toast('名称和地址都要填', 'error')
      return
    }
    if (state.ruleSets.some((r) => r.name === name.trim())) {
      toast('同名规则集已存在', 'error')
      return
    }
    mutate((s) => {
      s.ruleSets.push({
        id: 'rs' + Math.random().toString(16).slice(2, 10),
        name: name.trim(),
        behavior,
        format,
        url: url.trim(),
        path: `./ruleset/${name.trim()}.${format}`,
        interval: Number(interval) || 86400,
      })
    })
    setName('')
    setUrl('')
  }

  const cacheByName = {}
  for (const it of (cache && cache.items) || []) cacheByName[it.name] = it

  const renderCache = (rs) => {
    const c = cacheByName[rs.name]
    if (!c) return <span className="note">读取状态中…</span>
    if (!c.inlineSupported) {
      return (
        <>
          <span className="badge danger">不支持内置</span>
          <div className="note" style={{ color: 'var(--danger)', marginTop: 3 }}>{c.inlineIssue}</div>
        </>
      )
    }
    if (c.cached) {
      return (
        <>
          <div className="pill-row">
            <span className="badge ok">已保存 {formatBytes(c.bytes)}</span>
            {c.rules > 0 && <span className="badge">{c.rules} 条规则</span>}
            {c.lastError ? (
              <span className="badge warn" title={c.lastError}>更新失败，仍用上次内容</span>
            ) : c.stale ? (
              <span className="badge warn">待更新</span>
            ) : (
              <span className="badge accent">已是最新</span>
            )}
          </div>
          <div className="note" style={{ marginTop: 3 }}>
            成功于 {c.fetchedAt || '—'} · 来源 {sourceLabel(c.mirror)}
          </div>
          {c.lastError && (
            <div className="note" style={{ color: 'var(--danger)', marginTop: 2 }}>
              {c.lastError}
              {c.nextRetryAt ? `（下次自动重试 ${c.nextRetryAt}）` : ''}
            </div>
          )}
        </>
      )
    }
    return (
      <>
        <span className="badge danger">尚未准备好</span>
        {c.lastError ? (
          <div className="note" style={{ color: 'var(--danger)', marginTop: 3 }}>
            {c.lastError}
            {c.nextRetryAt ? `（下次自动重试 ${c.nextRetryAt}）` : ''}
          </div>
        ) : (
          <div className="note" style={{ marginTop: 3 }}>等待后台取回，也可以点右上角立即更新</div>
        )}
      </>
    )
  }

  // 逐个拉取规则集，显示成功/失败与实际使用的加速源。
  const check = async () => {
    setChecking(true)
    try {
      const res = await api.checkRuleSets()
      const map = {}
      for (const it of res.items) map[it.name] = it
      setChecks(map)
      const via = res.mirror ? res.mirror.replace(/^https:\/\//, '').replace(/\/$/, '') : '直连 GitHub'
      const okAll = res.ok === res.total
      toast(
        okAll ? `拉取成功 ${res.ok}/${res.total}（${via}）` : `拉取完成：成功 ${res.ok}/${res.total}（${via}）`,
        okAll ? 'ok' : 'error'
      )
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setChecking(false)
    }
  }

  return (
    <>
      <div className="card">
        <div className="card-head">
          <h2>规则集（rule-providers）</h2>
          <span className="hint">规则里用 RULE-SET,&lt;名称&gt;,&lt;目标&gt; 引用</span>
          <button className="btn" onClick={check} disabled={checking} style={{ marginLeft: 'auto' }}>
            {checking ? '拉取检测中…' : '检测拉取'}
          </button>
          <button className="btn btn-primary" onClick={refreshLocal} disabled={refreshingCache || state.ruleSets.length === 0}>
            {refreshingCache ? '正在取回并保存…' : '立即更新本地规则'}
          </button>
        </div>

        <div className="note" style={{ marginBottom: 12 }}>
          {state.settings.inlineRules ? (
            cache && cache.allReady ? (
              <span style={{ color: 'var(--ok)' }}>
                明文内置已开启：被引用的 {cache.ready}/{cache.needed} 条规则都已准备好，生成的订阅会直接包含规则正文，不需要客户端再访问规则链接。
              </span>
            ) : (
              <span style={{ color: 'var(--warn)' }}>
                明文内置已开启：被引用的规则已准备 {cache ? `${cache.ready}/${cache.needed}` : '…'} 条。准备齐之前生成订阅会明确报错，不会偷偷改回规则链接；
                可以等待后台取回，或点「立即更新本地规则」。
              </span>
            )
          ) : (
            <>“规则直接写进订阅”当前关闭，订阅仍使用原来的规则链接。航标仍会在后台预先保存规则内容，方便你随时在「设置」里打开开关。</>
          )}
        </div>

        <div className="row" style={{ marginBottom: 14 }}>
          <input
            className="input"
            style={{ width: 150 }}
            placeholder="名称，如 anti-ad"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <input
            className="input"
            style={{ flex: 1, minWidth: 200 }}
            placeholder="规则集地址（https://…）"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
          <select className="select" value={behavior} onChange={(e) => setBehavior(e.target.value)}>
            <option value="domain">domain</option>
            <option value="ipcidr">ipcidr</option>
            <option value="classical">classical</option>
          </select>
          <select className="select" value={format} onChange={(e) => setFormat(e.target.value)}>
            <option value="yaml">yaml</option>
            <option value="text">text</option>
            <option value="mrs">mrs</option>
          </select>
          <input
            className="input"
            style={{ width: 100 }}
            value={interval}
            onChange={(e) => setIntervalValue(e.target.value)}
            title="更新间隔（秒）"
          />
          <button className="btn btn-primary" onClick={add}>
            添加
          </button>
        </div>

        {state.ruleSets.length === 0 ? (
          <div className="empty">还没有规则集。同步并载入方案后，用到的规则集会出现在这里。</div>
        ) : (
          <div style={{ overflowX: 'auto' }}>
          <table>
            <thead>
              <tr>
                <th>名称</th>
                <th>类型</th>
                <th>地址</th>
                <th>间隔</th>
                <th>使用情况</th>
                <th>本地规则内容</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {state.ruleSets.map((rs) => (
                <tr key={rs.id}>
                  <td className="mono">{rs.name}</td>
                  <td>
                    <span className="badge">
                      {rs.behavior} · {rs.format}
                    </span>
                  </td>
                  <td style={{ maxWidth: 320, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {rs.url}
                  </td>
                  <td>{Math.round((rs.interval || 0) / 60)} 分</td>
                  <td>
                    {used.has(rs.name) ? <span className="badge ok">被引用</span> : <span className="badge">未引用</span>}
                    {checks[rs.name] &&
                      (checks[rs.name].ok ? (
                        <span className="badge ok" title={checks[rs.name].mirror || '直连 GitHub'}>
                          拉取成功 {Math.round(checks[rs.name].bytes / 1024)} KB
                        </span>
                      ) : (
                        <span className="badge danger" title={checks[rs.name].error}>
                          拉取失败
                        </span>
                      ))}
                  </td>
                  <td style={{ minWidth: 220 }}>{renderCache(rs)}</td>
                  <td style={{ textAlign: 'right' }}>
                    <button
                      className="icon-btn danger"
                      onClick={() =>
                        mutate((s) => {
                          s.ruleSets = s.ruleSets.filter((x) => x.id !== rs.id)
                          s.rules = s.rules.filter((r) => !(String(r.type).toUpperCase() === 'RULE-SET' && r.value === rs.name))
                        })
                      }
                      title="删除（同时删除引用它的规则）"
                    >
                      ✕
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          </div>
        )}
      </div>

      <div className="card">
        <div className="card-head">
          <h2>说明</h2>
        </div>
        <div className="note">
          规则集只在被规则引用时才会影响生成的订阅。删掉引用它的规则，它就不会出现在配置里，也不需要为它准备内容。
          “本地规则内容”是航标自己取回来保存在数据目录里的那一份：成功取回后可以随时直接写进订阅；某次更新失败会继续保留上一份成功内容。
          开启明文内置后，<code className="mono">mrs</code> 压缩格式暂不支持，会明确标出，不会改回外链。
          加速代理可在「设置」里填写，也可以在这里点「立即更新本地规则」手动重试。
        </div>
      </div>
    </>
  )
}
