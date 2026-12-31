import { useEffect, useState } from 'react'

import { api } from '../api.js'

const TARGET_LABELS = {
  auto: '自动（按 UA，按 Clash 处理）',
  clash: 'Clash / mihomo',
  shadowrocket: 'Shadowrocket（小火箭）',
  passwall: 'PassWall',
}

// 每项对当前导出目标是否有效；不支持项在界面上置灰并真正禁用。
// passwall 只输出节点分享链接，除配置名 / 订阅更新间隔 / 节点筛选外全部无效。
const SUPPORT = {
  clash: {
    mixedPort: true,
    allowLan: true,
    ipv6: true,
    dns: true,
    tun: true,
    tailscale: true,
    localIp: true,
    verysync: true,
    bt: true,
    commonOnly: true,
  },
  shadowrocket: {
    mixedPort: false,
    allowLan: false,
    ipv6: true,
    dns: true,
    tun: false,
    tailscale: true,
    localIp: true,
    verysync: true,
    bt: true,
    commonOnly: true,
  },
  passwall: {},
}

function Toggle({ enabled, checked, onChange, children }) {
  return (
    <label className={'row' + (enabled ? '' : ' unsupported')} style={{ gap: 6 }}>
      <input type="checkbox" checked={checked} disabled={!enabled} onChange={onChange} />
      {children}
    </label>
  )
}

function proxyHost(raw) {
  try {
    return new URL(raw).host
  } catch {
    return ''
  }
}

// 先在页面上拦掉明显格式错误，避免乐观保存把无效地址留在界面上；最终仍由服务端校验。
function checkProxyDraft(raw) {
  if (!raw) return ''
  try {
    const u = new URL(raw)
    if (!['http:', 'https:', 'socks5:', 'socks5h:'].includes(u.protocol)) return '目前只支持 http、https、socks5、socks5h 开头的代理地址'
    if (!u.hostname) return '地址里缺少主机名或 IP'
    if ((u.pathname && u.pathname !== '/') || u.search || u.hash) return '只填到端口即可，不要带路径、参数或 # 后面的内容'
    return ''
  } catch {
    return '地址格式不对，请按 http://192.168.1.2:7890 或 socks5://用户:密码@地址:端口 填写'
  }
}

export default function SettingsPage({ state, mutate, target, toast }) {
  const s = state.settings
  const set = (key, value) =>
    mutate((next) => {
      next.settings[key] = value
    })

  const [cache, setCache] = useState(null)
  const [proxyDraft, setProxyDraft] = useState(s.pullProxy || '')
  const [proxyResult, setProxyResult] = useState(null)
  const [testingProxy, setTestingProxy] = useState(false)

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

  const savedProxy = s.pullProxy || ''
  const proxyDirty = proxyDraft.trim() !== savedProxy
  const saveProxy = () => {
    const raw = proxyDraft.trim()
    const problem = checkProxyDraft(raw)
    if (problem) {
      toast(problem, 'error')
      return
    }
    setProxyDraft(raw)
    setProxyResult(null)
    if (raw === savedProxy) return
    mutate((next) => {
      next.settings.pullProxy = raw
    })
    toast(raw ? '拉取加速代理已保存，后续拉取会优先使用它' : '已停用拉取加速代理，恢复直连')
  }

  const testProxy = async () => {
    const raw = proxyDraft.trim()
    const problem = checkProxyDraft(raw)
    if (problem) {
      setProxyResult({ ok: false, error: problem })
      return
    }
    if (!raw) {
      setProxyResult({ ok: false, error: '请先填写加速代理地址' })
      return
    }
    setTestingProxy(true)
    setProxyResult(null)
    try {
      setProxyResult(await api.testProxy(raw))
    } catch (e) {
      setProxyResult({ ok: false, error: e.message })
    } finally {
      setTestingProxy(false)
    }
  }

  const targetLabel = TARGET_LABELS[target] || TARGET_LABELS.auto
  const support = SUPPORT[target] || SUPPORT.clash
  const ok = (key) => !!support[key]
  const targetHint = ok('tun') ? `当前导出目标：${targetLabel}` : `当前导出目标：${targetLabel}，灰色项对该客户端无效`

  return (
    <>
      <div className="card">
        <div className="card-head">
          <h2>基本</h2>
          <span className="hint">{targetHint}</span>
        </div>
        <div className="grid2">
          <div className="field">
            <label>配置名</label>
            <input className="input" value={s.title} onChange={(e) => set('title', e.target.value)} />
          </div>
          <div className={'field' + (ok('mixedPort') ? '' : ' unsupported')}>
            <label>混合端口（mixed-port）</label>
            <input
              className="input"
              type="number"
              value={s.mixedPort}
              disabled={!ok('mixedPort')}
              onChange={(e) => set('mixedPort', Number(e.target.value) || 0)}
            />
          </div>
          <div className="field">
            <label>订阅更新间隔（小时）</label>
            <input
              className="input"
              type="number"
              value={s.updateInterval}
              onChange={(e) => set('updateInterval', Number(e.target.value) || 24)}
            />
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <h2>开关</h2>
          <span className="hint">{targetHint}</span>
        </div>
        <div className="row" style={{ gap: 18 }}>
          <Toggle enabled={ok('allowLan')} checked={!!s.allowLan} onChange={(e) => set('allowLan', e.target.checked)}>
            允许局域网连接
          </Toggle>
          <Toggle enabled={ok('ipv6')} checked={!s.ipv6Disabled} onChange={(e) => set('ipv6Disabled', !e.target.checked)}>
            启用 IPv6
          </Toggle>
          <Toggle enabled={ok('dns')} checked={!s.disableDns} onChange={(e) => set('disableDns', !e.target.checked)}>
            加密 DNS（DoH + fake-ip）
          </Toggle>
          <Toggle enabled={ok('tun')} checked={!!s.tunEnabled} onChange={(e) => set('tunEnabled', e.target.checked)}>
            启用 TUN
          </Toggle>
          <Toggle
            enabled={ok('tailscale')}
            checked={!s.tailscaleDisabled}
            onChange={(e) => set('tailscaleDisabled', !e.target.checked)}
          >
            Tailscale 不进 TUN / 网段直连
          </Toggle>
          <Toggle
            enabled={ok('localIp')}
            checked={!s.localIpDisabled}
            onChange={(e) => set('localIpDisabled', !e.target.checked)}
          >
            本地 IP 直连
          </Toggle>
          <Toggle
            enabled={ok('verysync')}
            checked={!s.verysyncDisabled}
            onChange={(e) => set('verysyncDisabled', !e.target.checked)}
          >
            微力同步直连
          </Toggle>
          <Toggle
            enabled={ok('bt')}
            checked={!s.btDisabled}
            onChange={(e) => set('btDisabled', !e.target.checked)}
          >
            常见 BT 下载直连（qBittorrent / Transmission 等）
          </Toggle>
          <Toggle
            enabled={ok('commonOnly')}
            checked={!s.commonOnlyDisabled}
            onChange={(e) => set('commonOnlyDisabled', !e.target.checked)}
          >
            仅代理常见端口
          </Toggle>
        </div>
        <div className="note" style={{ marginTop: 8 }}>
          TUN 默认关闭；开启后使用 system 栈并接管 DNS（dns-hijack any:53），需要容器有 NET_ADMIN 权限或直接跑在宿主机。
          直连类开关（Tailscale / 本地 IP / 微力同步 / BT 下载）会写在规则最前面；「仅代理常见端口」只让
          80 / 443 / 8080 / 8443 走分流，其余端口一律直连。关闭加密 DNS 后改用明文解析：国内
          223.5.5.5 / 119.29.29.29，国外 fallback 1.1.1.1 / 8.8.8.8。
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <h2>节点筛选</h2>
          <span className="hint">按节点名正则匹配，一行一条；导出、分组、订阅分发都按筛选后的节点</span>
        </div>
        <div className="grid2">
          <div className="field">
            <label>包含（为空表示全部保留）</label>
            <textarea
              className="input"
              style={{ minHeight: 80, resize: 'vertical' }}
              placeholder={'例如：香港|HK|HongKong\n例如：IEPL'}
              value={s.filterInclude || ''}
              onChange={(e) => set('filterInclude', e.target.value)}
            />
          </div>
          <div className="field">
            <label>不包含（命中任意一条即剔除）</label>
            <textarea
              className="input"
              style={{ minHeight: 80, resize: 'vertical' }}
              placeholder={'例如：剩余流量|套餐到期\n例如：官网|备用'}
              value={s.filterExclude || ''}
              onChange={(e) => set('filterExclude', e.target.value)}
            />
          </div>
        </div>
        <div className="note" style={{ marginTop: 6 }}>
          默认排除机场信息类节点：<code className="mono">客服|流量|到期|机场|剩余</code>（这一栏留空时会自动填回）。
          筛选后节点数见顶栏「节点」计数。正则语法与 Go 的 regexp 一致，不区分大小写可写{' '}
          <code className="mono">(?i)</code>。
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <h2>规则直接写进订阅</h2>
          <span className="hint">本功能只影响 Clash / mihomo 和小火箭；PassWall 本来就只发节点</span>
        </div>
        <div className="row" style={{ gap: 12 }}>
          <Toggle enabled checked={!!s.inlineRules} onChange={(e) => set('inlineRules', e.target.checked)}>
            把规则内容直接写进订阅（不再让客户端去规则链接下载）
          </Toggle>
        </div>
        {s.inlineRules ? (
          cache && cache.allReady ? (
            <div className="note" style={{ marginTop: 8, color: 'var(--ok)' }}>
              已准备好 {cache.ready}/{cache.needed} 条被引用的规则。现在生成的订阅会直接包含规则正文，不再依赖 GitHub、镜像或任何规则链接；
              客户端需要重新拉取订阅才能拿到更新后的内容。
            </div>
          ) : (
            <div className="note" style={{ marginTop: 8, color: 'var(--warn)' }}>
              已开启。{cache ? `被引用的规则已准备 ${cache.ready}/${cache.needed} 条，` : ''}其余正在后台取回，也可以在「规则集」页点「立即更新本地规则」。
              未全部准备好之前，生成订阅会明确报错，不会偷偷改回规则链接。
            </div>
          )
        ) : (
          <div className="note" style={{ marginTop: 8 }}>
            当前关闭，订阅仍使用原来的规则链接。打开后航标负责取回并保存规则内容，客户端不再访问规则链接；订阅文件会变大，规则随客户端下次拉取订阅而更新。
          </div>
        )}
      </div>

      <div className="card">
        <div className="card-head">
          <h2>拉取加速代理（可选）</h2>
          <span className="hint">只帮航标自己取订阅和规则，不改变你的上网线路或订阅里的节点</span>
        </div>
        <div className="row">
          <input
            className="input"
            type="password"
            autoComplete="new-password"
            style={{ flex: 1, minWidth: 260 }}
            placeholder="例如 http://192.168.1.2:7890 或 socks5://用户:密码@地址:端口"
            value={proxyDraft}
            onChange={(e) => {
              setProxyDraft(e.target.value)
              setProxyResult(null)
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') saveProxy()
            }}
          />
          <button className="btn btn-primary" onClick={saveProxy} disabled={!proxyDirty}>
            {proxyDirty ? '保存并应用' : '已应用'}
          </button>
          <button className="btn" onClick={testProxy} disabled={testingProxy || !proxyDraft.trim()}>
            {testingProxy ? '测试中…' : '测试加速代理'}
          </button>
          {!!savedProxy && (
            <button className="btn btn-danger" onClick={() => { setProxyDraft(''); setProxyResult(null); mutate((next) => { next.settings.pullProxy = '' }); toast('已停用拉取加速代理，恢复直连') }}>
              停用
            </button>
          )}
        </div>
        <div className="row" style={{ marginTop: 8, gap: 8 }}>
          {savedProxy ? <span className="badge ok">已启用 · {proxyHost(savedProxy) || '已填写'}</span> : <span className="badge">未启用 · 直连</span>}
          {proxyResult && proxyResult.ok && (
            <span className="badge ok">测试通过 · 约 {proxyResult.latencyMs ?? 0} ms</span>
          )}
          {proxyResult && !proxyResult.ok && (
            <span className="badge danger" style={{ whiteSpace: 'normal' }}>{proxyResult.error || '测试失败'}</span>
          )}
          {proxyDirty && proxyDraft.trim() !== '' && <span className="badge accent">输入有改动，点「保存并应用」后生效</span>}
        </div>
        <div className="note" style={{ marginTop: 8 }}>
          填写后，航标刷新订阅、获取规则内容、同步 ACL4SSR 时会优先走这个代理；代理这次不通会自动按原来的方式直连重试。
          支持 HTTP、HTTPS 和 SOCKS5，带账号密码时直接写在地址里（密码不会回显到下面的状态，也不会写进日志）。
          地址必须是航标容器能访问到的；写 127.0.0.1 通常指容器自己，不是你的电脑或路由器。测试按钮只验证代理通道是否通，不会保存输入。
          备份数据时这个地址会随设置文件一起保存。
        </div>
      </div>

      <div className="card">
        <div className="card-head">
          <h2>数据</h2>
        </div>
        <div className="note">
          全部状态保存在容器内 <code className="mono">/data/state.json</code>，备份就是复制这个文件。
          节点会随订阅刷新而被替换，策略组、规则、规则集不受影响。
        </div>
      </div>
    </>
  )
}
