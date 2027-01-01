import { useEffect, useRef, useState } from 'react'
import { api } from '../api.js'

const FORMATS = [
  ['auto', '自动（按 UA）'],
  ['clash', 'Clash / mihomo'],
  ['shadowrocket', 'Shadowrocket（小火箭）'],
  ['passwall', 'PassWall'],
]

const SHARE_FORMATS = new Set(['passwall'])

function formatBytes(n) {
  if (!n) return '0 B'
  if (n >= 1024 * 1024) return (n / 1024 / 1024).toFixed(2) + ' MB'
  if (n >= 1024) return (n / 1024).toFixed(1) + ' KB'
  return n + ' B'
}

async function copyText(text) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // 走下面的兜底
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

export default function ExportPage({ state, target, setTarget }) {
  const format = target
  const setFormat = setTarget
  const [data, setData] = useState(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [retry, setRetry] = useState(0)
  const [base, setBase] = useState(() => localStorage.getItem('td-base') || window.location.origin)
  const [copied, setCopied] = useState('')
  const urlRef = useRef(null)

  useEffect(() => {
    let alive = true
    setLoading(true)
    setError('')
    setData(null)
    api
      .exportConfig(format)
      .then((res) => {
        if (alive) setData(res)
      })
      .catch((e) => {
        if (alive) setError(e.message)
      })
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [format, state.groups, state.rules, state.ruleSets, state.settings, retry])

  // 订阅地址跟着当前客户端格式走；默认 auto，由服务器按 UA 判断。
  const subURL = `${base.replace(/\/$/, '')}/sub?target=${format}`

  const copy = async (text, tag) => {
    const ok = await copyText(text)
    setCopied(ok ? tag : 'fail')
    window.setTimeout(() => setCopied(''), 2600)
    return ok
  }

  // Base64 链接订阅直接看原文没意义，预览里给解码后的链接列表。
  let preview = data ? data.body : ''
  if (data && SHARE_FORMATS.has(format)) {
    try {
      preview = atob(data.body.replace(/\s/g, ''))
    } catch {
      preview = data.body
    }
  }

  return (
    <>
      <div className="card">
        <div className="card-head">
          <h2>订阅地址</h2>
          <span className="hint">地址会跟着下面切换的客户端改后缀；默认 auto，由服务器按 UA 判断格式</span>
        </div>
        <div className="row">
          <input
            className="input"
            style={{ flex: 1, minWidth: 220 }}
            value={base}
            onChange={(e) => {
              setBase(e.target.value)
              localStorage.setItem('td-base', e.target.value)
            }}
            title="如果客户端走的是别的域名或外网地址，在这里改"
          />
          <input
            ref={urlRef}
            className="input link"
            style={{ flexBasis: '100%' }}
            value={subURL}
            readOnly
            onClick={(e) => e.currentTarget.select()}
            title="点击即全选"
          />
          <button
            className="btn"
            onClick={async () => {
              const ok = await copy(subURL, 'sub')
              if (!ok && urlRef.current) {
                urlRef.current.focus()
                urlRef.current.select()
              }
            }}
          >
            {copied === 'sub' ? '已复制' : copied === 'fail' ? '复制失败，地址已全选' : '复制订阅地址'}
          </button>
          {copied === 'fail' && <span className="note">浏览器不允许自动复制，按 Ctrl+C / ⌘C 即可</span>}
          <span className="note">
            可选后缀：auto / clash / shadowrocket / passwall，例如 ?target=shadowrocket
          </span>
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <h2>导出配置</h2>
          <div className="spacer" />
          <div className="seg">
            {FORMATS.map(([id, label]) => (
              <button key={id} className={format === id ? 'active' : ''} onClick={() => setFormat(id)}>
                {label}
              </button>
            ))}
          </div>
          <a className="btn" href={api.downloadUrl(format)}>
            下载文件
          </a>
        </div>

        <div className="row" style={{ marginBottom: 12 }}>
          {format === 'passwall' ? (
            <span className="badge">PassWall 只发节点，不使用规则内置或拉取加速代理</span>
          ) : !state.settings.inlineRules ? (
            <span className="badge">规则方式：引用规则链接（客户端需自行能访问这些链接）</span>
          ) : data && data.inlineRules ? (
            <>
              <span className="badge ok">规则方式：已直接内置到订阅</span>
              <span className="badge">当前约 {formatBytes(data.bytes)}</span>
              <span className="note">客户端只拉这一份订阅即可，不再访问规则链接；规则内容更新后需要重新拉取订阅</span>
            </>
          ) : (
            <span className="badge accent">规则方式：直接内置（正在准备或生成中…）</span>
          )}
          {!!state.settings.pullProxy && format !== 'passwall' && state.settings.inlineRules && (
            <span className="badge">规则由航标服务端取回</span>
          )}
          {data && format !== 'passwall' && data.compat === 'mihomo' && (
            <span className="badge ok">mihomo 兼容：不支持的规则类型已过滤</span>
          )}
          {data && format !== 'passwall' && data.compat === 'clash-premium' && (
            <span className="badge warn">原始规则模式（clash-premium）</span>
          )}
        </div>

        {loading && <div className="empty">生成中…</div>}
        {error && (
          <div className="row" style={{ alignItems: 'flex-start' }}>
            <span className="note" style={{ color: 'var(--danger)', flex: 1, minWidth: 220 }}>{error}</span>
            <button className="btn btn-sm" onClick={() => setRetry((n) => n + 1)}>重新生成</button>
          </div>
        )}

        {!loading && data && (
          <>
            {data.warnings && data.warnings.length > 0 && (
              <div className="card" style={{ background: 'var(--panel-2)', marginBottom: 12 }}>
                <div className="card-head">
                  <h2>有 {data.warnings.length} 条提示</h2>
                </div>
                <ul className="warn-list">
                  {data.warnings.slice(0, 20).map((w, i) => (
                    <li key={i}>{w}</li>
                  ))}
                  {data.warnings.length > 20 && <li>还有 {data.warnings.length - 20} 条…</li>}
                </ul>
              </div>
            )}
            <pre>{preview}</pre>
            <div className="row" style={{ marginTop: 10 }}>
              <span className="note">
                {data.filename}
                {SHARE_FORMATS.has(format) ? ' · 预览是 Base64 解码后的链接列表，下载/复制全文仍是 Base64 原文' : ''}
              </span>
              <div className="spacer" />
              <button className="btn btn-sm" onClick={() => copy(data.body, 'body')}>
                {copied === 'body' ? '已复制' : copied === 'fail' ? '复制失败' : '复制全文'}
              </button>
            </div>
          </>
        )}
      </div>

      <div className="card">
        <div className="card-head">
          <h2>关于规则顺序</h2>
        </div>
        <div className="note">
          上面这份配置里，<code className="mono">rules:</code> 的先后完全由「分组」页的策略组顺序决定，
          最后一条固定是{' '}
          <code className="mono">
            MATCH,{state.groups.length ? state.groups[state.groups.length - 1].name : 'DIRECT'}
          </code>
          （即列表里最后一个策略组）。想确认位置对不对，直接在预览里搜关键词即可，不用再去猜。
        </div>
      </div>
    </>
  )
}
