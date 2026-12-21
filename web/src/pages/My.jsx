import { useEffect, useRef, useState } from 'react'
import { useUser, useToast, useDialog } from '../components/Layout'
import { api } from '../lib/api'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { startPoll } from '../lib/poll'
import { asArray, isAbort } from '../lib/safe'
import { DayLines, Modal, PageHead, billedBytes, fmtBytes, fmtDateShort } from '../components/ui'
import { SubPanel } from '../components/SubPanel'
import { copyText } from '../lib/copy'
import { NodePoolPicker, SelfUseEnableCard, SelfUseList, selfuseCopyText, useSelfuseData } from './SelfUse'

function sumDays(days) {
  return asArray(days).reduce((n, d) => n + (Number(d.up) || 0) + (Number(d.down) || 0), 0)
}

function sumDir(days) {
  return asArray(days).reduce((acc, d) => {
    acc.up += Number(d.up) || 0
    acc.down += Number(d.down) || 0
    return acc
  }, { up: 0, down: 0 })
}

function useRotateSub(refreshUser, toast, dialog) {
  const [rotating, setRotating] = useState(false)
  const onRotate = async () => {
    if (!(await dialog.confirm({ title: '重置订阅令牌', message: '旧订阅链接立刻失效。已经导入的节点 UUID 不变。' }))) return
    setRotating(true)
    try {
      await api.post('/me/rotate-sub')
      await refreshUser()
      toast('订阅令牌已更换')
    } catch (e) { toast(e.message, 'error') }
    finally { setRotating(false) }
  }
  return { rotating, onRotate }
}


// Tailscale 卡片（v0.15.0）：自带数据，控制端未配置或用户既无权限
// 又无设备时整卡不渲染。桌面端走预授权密钥命令，移动端走 auth-id
// 批准——两条路径、设备列表、出口列表都以服务端状态为准。
function TailscaleCard() {
  const toast = useToast()
  const dialog = useDialog()
  const [ts, setTs] = useState(null)
  const [cmd, setCmd] = useState('')
  const [authID, setAuthID] = useState('')
  const [busy, setBusy] = useState('')
  const [editID, setEditID] = useState(0)
  const [editName, setEditName] = useState('')

  const load = () => api.get('/me/tailscale').then(d => setTs(d)).catch(() => {})
  useEffect(() => {
    load()
    const t = setInterval(load, 30000)
    return () => clearInterval(t)
  }, [])

  if (!ts || !ts.configured) return null
  const devices = asArray(ts.devices)
  if (!ts.entitled && !devices.length) return null
  const exits = asArray(ts.exits)
  const canRegister = ts.entitled && ts.enabled

  const getCmd = async () => {
    setBusy('cmd')
    try {
      const d = await api.post('/me/tailscale/desktop-key', {})
      setCmd(d.command || '')
      // Refresh the payload so key_set (and with it the key note
      // and the reset button) shows immediately, not at the next
      // 30s poll.
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy('') }
  }
  const copyCmd = async () => {
    try { await copyText(cmd); toast('已复制命令') } catch { toast('复制失败，请手动选中复制', 'error') }
  }
  const approve = async () => {
    const v = authID.trim()
    if (!v) { toast('先把 App 里显示的注册码粘贴进来', 'error'); return }
    setBusy('reg')
    try {
      await api.post('/me/tailscale/register', { auth_id: v })
      setAuthID('')
      toast('已批准，设备马上会出现在列表里')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy('') }
  }
  const rename = async (d) => {
    const name = editName.trim()
    if (!name) { toast('名字不能为空', 'error'); return }
    setBusy('ren')
    try {
      await api.put(`/me/tailscale/devices/${d.id}`, { name })
      setEditID(0)
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy('') }
  }
  const resetKey = async () => {
    if (!(await dialog.confirm({
      title: '重置桌面密钥',
      message: '旧的连接命令会立刻作废，不能再用它注册新设备。已经注册好的设备不受影响、会继续在线；要踢掉某台已注册的设备，在下方设备列表里删掉它。重置后回到这里重新获取一条新命令即可。',
      okText: '重置密钥',
      danger: true,
    }))) return
    setBusy('resetkey')
    try {
      await api.post('/me/tailscale/desktop-key/reset', {})
      setCmd('')
      toast('桌面密钥已重置，旧命令已作废')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy('') }
  }
  const del = async (d) => {
    if (!(await dialog.confirm({ title: '删除设备', message: `删除「${d.name}」？这台设备会立刻断开，需要重新注册才能再连。`, okText: '删除' }))) return
    setBusy('del')
    try {
      await api.del(`/me/tailscale/devices/${d.id}`)
      toast('设备已删除')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy('') }
  }

  return (
    <div className="mp-card p-5 mb-4">
      <div className="mp-chart-head">
        <span className="mp-chart-title">Tailscale 出口</span>
        <span className="mp-chart-sum">用官方 Tailscale App 连接，流量从所选出口出网</span>
      </div>
      {ts.notice ? <div className="alert-row is-warn mb-3">{ts.notice}</div> : null}
      {!ts.entitled ? (
        <p className="text-[13px] text-ink-soft leading-relaxed">你的套餐当前不可用（已停用、到期或流量用完），设备已被断开。<b>续费恢复后需要重新注册设备</b>，旧设备不会自动回来。</p>
      ) : !ts.enabled ? (
        <p className="text-[13px] text-ink-soft leading-relaxed">Tailscale 新注册已暂停，已注册的设备不受影响。</p>
      ) : (
        <div className="flex flex-col gap-4">
          <div>
            <div className="text-[13px] font-medium mb-1">电脑（Windows / macOS / Linux）</div>
            <p className="text-[12px] text-ink-mut leading-relaxed mb-2">装好官方 Tailscale 后，在终端运行下面这条命令就会自动登录并注册这台电脑。连上后点系统托盘里的 Tailscale 图标，在「Exit Node / 出口节点」里手动选一个出口。</p>
            {cmd ? (
              <div className="flex items-start gap-2">
                <pre className="modal-code flex-1" style={{ margin: 0 }}><code>{cmd}</code></pre>
                <button type="button" className="mp-copy shrink-0" onClick={copyCmd}>复制</button>
              </div>
            ) : (
              <button type="button" className="btn-ghost h-9" disabled={busy === 'cmd'} onClick={getCmd}>{busy === 'cmd' ? '生成中…' : '获取连接命令'}</button>
            )}
            {ts.key_set ? (
              <div className="flex flex-wrap items-center gap-2 mt-1.5">
                <p className="text-[12px] text-ink-mut">注册密钥已生成，{ts.key_exp ? `到期 ${fmtDateShort(ts.key_exp)}，` : ''}过期后重新点一次获取即可。命令要是发给了别人，点重置立刻作废。</p>
                <button type="button" className="btn-danger h-8 shrink-0" disabled={busy === 'resetkey'} onClick={resetKey}>{busy === 'resetkey' ? '重置中…' : '重置桌面密钥'}</button>
              </div>
            ) : null}
          </div>
          <div>
            <div className="text-[13px] font-medium mb-1">手机（iOS / Android）</div>
            <p className="text-[12px] text-ink-mut leading-relaxed mb-2">打开 Tailscale App（版本需 ≥ 1.80），在登录页选择「使用自定义控制服务器 / Use alternate server」，填 <span className="font-mono">{ts.login_server}</span>，App 会显示一串注册码；把注册码粘到这里批准，手机就完成注册。连上后在 App 里手动选出口节点。iOS 上设备名会先显示为 localhost，注册后可以在下方改名。</p>
            <div className="flex items-center gap-2">
              <input className="input font-mono" style={{ maxWidth: 320 }} value={authID} onChange={e => setAuthID(e.target.value)} placeholder="粘贴 App 显示的注册码" />
              <button type="button" className="btn-primary h-10 shrink-0" disabled={busy === 'reg'} onClick={approve}>{busy === 'reg' ? '批准中…' : '批准注册'}</button>
            </div>
          </div>
        </div>
      )}
      <div className="mt-4">
        <div className="text-[13px] font-medium mb-1.5">我的设备 <span className="text-[12px] text-ink-mut font-normal">已用 {devices.length} / 上限 {ts.device_limit || 3} 台</span></div>
        {devices.length ? (
          <div className="flex flex-col gap-2">
            {devices.map(d => (
              <div key={d.id} className="flex flex-wrap items-center gap-2">
                <span className={`lk-dot ${d.expired ? 'is-bad' : d.online ? 'is-ok is-live' : 'is-off'}`} />
                {editID === d.id ? (
                  <>
                    <input className="input" style={{ maxWidth: 220 }} value={editName} onChange={e => setEditName(e.target.value)} autoFocus />
                    <button type="button" className="mp-copy" disabled={busy === 'ren'} onClick={() => rename(d)}>保存</button>
                    <button type="button" className="mp-copy" onClick={() => setEditID(0)}>取消</button>
                  </>
                ) : (
                  <>
                    <span className="text-[13px] font-medium min-w-0 flex-1 truncate" title={d.name}>{d.name}</span>
                    <span className="text-[12px] text-ink-mut font-mono">{d.tailnet_ip || '—'}</span>
                    <span className="text-[12px] text-ink-mut">{d.expired ? '已断开' : d.online ? '在线' : `离线${d.last_seen ? ` · ${fmtDateShort(d.last_seen)}` : ''}`}</span>
                    <button type="button" className="mp-copy" onClick={() => { setEditID(d.id); setEditName(d.name) }}>改名</button>
                    <button type="button" className="mp-copy" disabled={busy === 'del'} onClick={() => del(d)}>删除</button>
                  </>
                )}
              </div>
            ))}
          </div>
        ) : (
          <p className="text-[12px] text-ink-mut">还没有设备，按上面任一方式注册第一台。</p>
        )}
      </div>
      <div className="mt-4">
        <div className="text-[13px] font-medium mb-1.5">可用出口</div>
        {exits.length ? (
          <div className="flex flex-wrap gap-2">
            {exits.map(x => (
              <span key={x.id} className="lk-pill" title={x.hostname}>{x.name} · {x.online ? '在线' : x.joined ? '离线' : '等待加入'}</span>
            ))}
          </div>
        ) : (
          <p className="text-[12px] text-ink-mut">暂无出口节点。</p>
        )}
        <p className="text-[12px] text-ink-mut mt-2 leading-relaxed">出口要在 App 里手动选，面板不能替你切换。设备之间互相不可见、不能互访。流量按设备汇总计入你的套餐。</p>
      </div>
    </div>
  )
}

// 管理员自用（v0.12.0）：管理员的 /my 不再是全节点仪表盘，而是个人
// 清单工作台——订阅获取 + 他拉进清单的节点（本地 + kids 外部）。
function AdminMy() {
  const { user, sub, refreshUser } = useUser()
  const toast = useToast()
  const dialog = useDialog()
  const { rotating, onRotate } = useRotateSub(refreshUser, toast, dialog)
  const { payload, setPayload, ready, error } = useSelfuseData()
  const [pickerOpen, setPickerOpen] = useState(false)
  const [enabling, setEnabling] = useState(false)
  const [syncing, setSyncing] = useState(false)

  useEffect(() => { refreshUser() }, [refreshUser])

  const mode = !!payload?.mode
  const counts = payload?.counts || {}

  const enable = async () => {
    setEnabling(true)
    try {
      const d = await api.post('/me/selfuse/enable')
      setPayload(d)
      toast(`已开启个人清单，导入了 ${d.counts?.list ?? 0} 个节点`)
    } catch (e) { toast(e.message, 'error') }
    finally { setEnabling(false) }
  }

  // Weekly scan 2026-12-21: list writes are serialized through a
  // chain and each computes its entries from the latest payload, so
  // two quick clicks (e.g. removing two rows) cannot resurrect the
  // first change with a stale whole-list PUT.
  const payloadRef = useRef(payload)
  useEffect(() => { payloadRef.current = payload }, [payload])
  const putChainRef = useRef(Promise.resolve())
  const putEntries = (makeEntries, okMsg) => {
    const run = async () => {
      const keys = asArray(payloadRef.current?.list).map(r => r.key)
      try {
        const d = await api.put('/me/selfuse/list', { entries: makeEntries(keys) })
        payloadRef.current = d
        setPayload(d)
        if (okMsg) toast(okMsg)
        return d
      } catch (e) {
        toast(e.message, 'error')
        return null
      }
    }
    const p = putChainRef.current.then(run, run)
    putChainRef.current = p
    return p
  }

  const removeRow = async (row) => {
    await putEntries(keys => keys.filter(k => k !== row.key), `已移出「${row.name}」`)
  }

  const joinPicked = async (keys) => {
    const d = await putEntries(cur => [...cur, ...keys], `已加入 ${keys.length} 个节点`)
    if (d) setPickerOpen(false)
  }

  const syncKids = async () => {
    setSyncing(true)
    try {
      const d = await api.post('/me/selfuse/kids-sync')
      setPayload(d)
      toast(d.pool?.kids?.status?.ok ? 'kids 节点池已同步' : (d.pool?.kids?.status?.error || 'kids 同步失败'))
    } catch (e) { toast(e.message, 'error') }
    finally { setSyncing(false) }
  }

  const copyRow = async (row) => {
    const text = selfuseCopyText(row)
    if (!text) {
      toast('这个节点还没有分享链接', 'error')
      return
    }
    try {
      await copyText(text)
      toast(row.profile === 'wireguard' ? '已复制 WireGuard 配置' : '已复制节点链接')
    } catch {
      toast('浏览器不允许自动复制', 'error')
    }
  }

  const inSubRows = asArray(payload?.list).filter(r => r.available)
  const copyAll = async () => {
    const texts = inSubRows.map(selfuseCopyText).filter(Boolean)
    if (!texts.length) {
      toast('订阅里暂时没有可复制的节点', 'error')
      return
    }
    try {
      await copyText(texts.join('\n'))
      toast(`已复制 ${texts.length} 条节点链接`)
    } catch {
      toast('浏览器不允许自动复制', 'error')
    }
  }

  return (
    <div>
      <PageHead
        title="管理员自用"
        desc="我个人自用的订阅：只放我拉进来的节点，本地库和 kids 外部节点都在这一份清单里。用本人身份导入，不占用用户额度。"
        actions={mode ? (
          <div className="su-meta">
            个人清单 <b>{counts.list ?? '—'}</b> 个节点（本地 {counts.local ?? 0} · kids {counts.kids ?? 0}）<br />
            当前可进订阅 <b>{counts.in_sub ?? '—'}</b> 个
          </div>
        ) : null}
      />
      {error ? <div className="alert-row is-warn mb-4">{error}</div> : null}
      {mode ? (
        <div className="su-semantics">
          <span aria-hidden="true">📌</span>
          <div>
            <b>订阅内容 = 个人清单。</b>清单里有几个节点，订阅里就有几个；没拉进来的不会出现在这页、也不进订阅。
            带 <span className="su-srcbadge" style={{ verticalAlign: -3 }}><i />kids</span> 的是 kids 的外部节点（kids 独立运行，liking 只拉它的订阅）——kids 挂了只影响那几条，本地节点照常。
            <b>不可用的节点会把原因直接写在行上</b>，暂时不进订阅，恢复后自动回来，不会静默消失。
          </div>
        </div>
      ) : null}

      <div className="su-sec-t">
        <h2>订阅获取</h2>
        <span className="su-cnt">选客户端 → 复制或扫码，完事</span>
      </div>
      {sub && user?.sub_token ? (
        <div className="mp-card mp-subcard p-5 mb-4">
          <SubPanel
            token={user.sub_token}
            rotating={rotating}
            onCopied={(msg, kind) => toast(msg, kind)}
            onRotate={onRotate}
          />
          {mode ? (
            <div className="mt-3 flex flex-wrap gap-2">
              <button type="button" className="btn-ghost h-9" onClick={copyAll}>
                复制全部节点链接（{inSubRows.length} 条）
              </button>
            </div>
          ) : null}
        </div>
      ) : null}

      <TailscaleCard />

      {!ready ? (
        <div className="card overflow-hidden p-4"><div className="skeleton h-9" /></div>
      ) : !mode ? (
        <SelfUseEnableCard onEnable={enable} busy={enabling} />
      ) : (
        <SelfUseList payload={payload} onRemove={removeRow} onPull={() => setPickerOpen(true)} onCopy={copyRow} />
      )}

      <NodePoolPicker
        open={pickerOpen && mode}
        payload={payload}
        onClose={() => setPickerOpen(false)}
        onJoin={joinPicked}
        onSyncKids={syncKids}
        syncing={syncing}
      />
    </div>
  )
}

export default function My() {
  const { user, sub, refreshUser } = useUser()
  const toast = useToast()
  const dialog = useDialog()
  const { rotating, onRotate } = useRotateSub(refreshUser, toast, dialog)
  const cached = peekList('me-nodes')
  const [traffic, setTraffic] = useState(null)
  const [payload, setPayload] = useState(() => cached ?? { nodes: [], hidden: [] })
  const [ready, setReady] = useState(() => cached !== undefined)
  const [error, setError] = useState('')
  const [shareText, setShareText] = useState('')
  const [dialNode, setDialNode] = useState(null)
  const [dialValue, setDialValue] = useState('')
  const [dialBusy, setDialBusy] = useState(false)
  const isAdmin = user?.role === 'admin'

  const reloadNodes = async () => {
    try {
      const d = await api.get('/me/nodes')
      const g = cacheGen()
      setPayload(putList('me-nodes', {
        nodes: asArray(d.nodes),
        hidden: asArray(d.hidden),
        starred: asArray(d.starred),
        announce: d.announce || '',
        package_name: d.package_name || '',
        package_guide: d.package_guide || '',
      }, g))
    } catch { /* the 15s poll will catch up */ }
  }

  const saveDial = async () => {
    if (!dialNode) return
    setDialBusy(true)
    try {
      await api.put(`/me/nodes/${dialNode.id}/dial-host`, { wg_dial_host: dialValue.trim() })
      toast(dialValue.trim() ? '前置地址已保存，订阅已用新地址' : '已清空，恢复默认地址')
      setDialNode(null)
      reloadNodes()
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setDialBusy(false)
    }
  }

  const copyWGConf = async (n) => {
    if (!n?.conf) {
      toast('这个节点还没有配置', 'error')
      return
    }
    setShareText(n.conf)
    try { await copyText(n.conf); toast('已复制 WireGuard 配置') }
    catch { toast('请从窗口里复制配置', 'error') }
  }

  useEffect(() => { refreshUser() }, [refreshUser])
  useEffect(() => {
    if (isAdmin) return
    return startPoll(async (signal) => {
      try {
        const [t, d] = await Promise.all([
          api.get('/me/traffic?days=14', signal),
          api.get('/me/nodes', signal),
        ])
        setTraffic(t)
        const g = cacheGen()
        const next = {
          nodes: asArray(d.nodes),
          hidden: asArray(d.hidden),
          starred: asArray(d.starred),
          announce: d.announce || '',
          package_name: d.package_name || '',
          package_guide: d.package_guide || '',
        }
        setPayload(putList('me-nodes', next, g))
        setError('')
      } catch (e) {
        if (isAbort(e)) return
        setError(e.message || '加载失败')
        setReady(true)
        throw e
      }
      setReady(true)
    }, 15000)
  }, [isAdmin])

  if (isAdmin) return <AdminMy />
  if (user === undefined) return null

  const used = traffic ? (Number(traffic.billed_bytes) || 0) : billedBytes(user)
  const cap = traffic ? (Number(traffic.traffic_cap) || 0) : (user?.traffic_cap || 0)
  const ratio = cap > 0 ? Math.min(100, Math.round(used * 100 / cap)) : 0
  const period = sumDays(traffic?.days)
  const dir = sumDir(traffic?.days)
  const rawUsed = (Number(user?.used_up) || 0) + (Number(user?.used_down) || 0)
  const wgNodes = asArray(payload?.nodes).filter(n => n.profile === 'wireguard')

  return (
    <div>
      <PageHead
        title="我的订阅"
        desc="把链接导入 Clash Meta、sing-box、小火箭或 v2rayN，也可以扫码。流量按 G（1024³ 字节）计。"
      />
      <div className="mp-grid3 mb-5">
        <div className="mp-card mp-ocard">
          <div className="mp-k">账号</div>
          <div className="mp-v">{user?.username}</div>
          <div className="mp-s">
            {user?.package_name || '未绑定套餐'}{user?.direction === 'twoway' ? ' · 双向计费' : user?.direction === 'oneway' ? ' · 单向计费' : ''}
          </div>
        </div>
        <div className="mp-card mp-ocard">
          <div className="mp-k">流量（计费）</div>
          <div className="mp-v">{fmtBytes(used)}{cap > 0 ? <small>/ {fmtBytes(cap)}</small> : null}</div>
          <div className="mp-meter"><i style={{ width: `${cap > 0 ? ratio : 0}%` }} /></div>
          <div className="mp-s">{cap > 0 ? `已用 ${ratio}% · ` : ''}原始流量 {fmtBytes(rawUsed)}</div>
          {ratio >= 80 ? (
            <div className="text-[12px] mt-1.5" style={{ color: ratio >= 100 ? 'var(--color-danger)' : 'var(--color-warn)' }}>
              {ratio >= 100 ? '已用尽，节点已从订阅摘掉' : `已用 ${ratio}%，接近上限`}
            </div>
          ) : null}
        </div>
        <div className="mp-card mp-ocard">
          <div className="mp-k">到期</div>
          <div className="mp-v">{user?.expires_at ? fmtDateShort(user.expires_at) : '不限期'}</div>
          {user?.expires_at && user.expires_at * 1000 < Date.now() ? (
            <div className="mp-s" style={{ color: 'var(--color-danger)' }}>已到期，节点已从订阅摘掉</div>
          ) : user?.expires_at ? (
            <div className="mp-s" style={{ color: user.expires_at * 1000 < Date.now() + 7 * 86400 * 1000 ? { color: 'var(--color-warn)' } : undefined }}>
              还剩 {Math.max(0, Math.ceil((user.expires_at * 1000 - Date.now()) / 86400000))} 天{user.expires_at * 1000 < Date.now() + 7 * 86400 * 1000 ? '，即将到期' : ''}
            </div>
          ) : null}
        </div>
      </div>
      {!user?.package_id && (
        <div className="alert-row is-warn mb-4">还没有套餐，订阅里不会有节点。请联系管理员绑定。</div>
      )}
      {error ? <div className="alert-row is-warn mb-4">{error}</div> : null}

      {sub && user?.sub_token ? (
        <div className="mp-card mp-subcard p-5 mb-4">
          <SubPanel
            token={user.sub_token}
            rotating={rotating}
            onCopied={(msg, kind) => toast(msg, kind)}
            onRotate={onRotate}
          />
        </div>
      ) : null}

      {user?.package_guide ? (
        <div className="mp-card p-5 mb-4">
          <div className="mp-chart-head">
            <span className="mp-chart-title">使用说明</span>
            <span className="mp-chart-sum">{user?.package_name || '当前套餐'}</span>
          </div>
          <p className="whitespace-pre-wrap text-[13px] leading-relaxed">{user.package_guide}</p>
        </div>
      ) : null}

      {wgNodes.length ? (
        <div className="mp-card p-5 mb-4">
          <div className="mp-chart-head">
            <span className="mp-chart-title">WireGuard 节点</span>
            <span className="mp-chart-sum">复制配置导入客户端；自备前置的在这里改连接地址</span>
          </div>
          <div className="flex flex-col gap-2">
            {wgNodes.map(n => (
              <div key={n.id} className="flex flex-wrap items-center gap-2">
                <span className="text-[13px] font-medium min-w-0 flex-1 truncate" title={n.name}>{n.name}</span>
                <span className="text-[12px] text-ink-mut font-mono">{n.wg_dial_host || (n.host ? `${n.host}:${n.port}` : '暂无地址')}</span>
                <button type="button" className="mp-copy" onClick={() => { setDialNode(n); setDialValue(n.wg_dial_host || '') }}>
                  {n.wg_dial_host ? '改前置' : '前置地址'}
                </button>
                <button type="button" className="mp-copy" disabled={!n.conf} onClick={() => copyWGConf(n)}>复制配置</button>
              </div>
            ))}
          </div>
        </div>
      ) : null}

      <TailscaleCard />

      {asArray(traffic?.days).length ? (
        <div className="mp-card p-5 mb-4">
          <div className="mp-chart-head">
            <span className="mp-chart-title">近 14 日</span>
            <span className="mp-chart-sum">上行 {fmtBytes(dir.up)} · 下行 {fmtBytes(dir.down)}（原始）</span>
          </div>
          <DayLines days={asArray(traffic.days)} />
        </div>
      ) : null}

      <Modal open={shareText !== ''} title="WireGuard 配置" onClose={() => setShareText('')} wide
        footer={<>
          <button className="btn" onClick={() => setShareText('')}>关闭</button>
          <button className="btn btn-primary" onClick={async () => { try { await copyText(shareText); toast('已复制到剪贴板') } catch { toast('复制失败', 'error') } }}>复制</button>
        </>}>
        <p className="text-[12px] text-ink-mut mb-2">把下面的内容保存成 .conf 文件，在 WireGuard 客户端里导入。</p>
        <pre className="modal-code"><code>{shareText}</code></pre>
      </Modal>

      <Modal open={!!dialNode} title={dialNode ? `前置地址 · ${dialNode.name}` : ''} onClose={() => setDialNode(null)}
        footer={<>
          <button className="btn" onClick={() => setDialNode(null)}>取消</button>
          <button className="btn btn-primary" disabled={dialBusy} onClick={saveDial}>{dialBusy ? '保存中…' : '保存'}</button>
        </>}>
        <p className="text-[12px] text-ink-mut mb-2">
          用你自己的服务器中转这个节点时填这里，客户端就改连你的服务器。填主机名或 IP，
          也可以带端口（如 your-server.com:443）；不带端口时用节点自己的端口。留空保存 = 恢复默认地址。
          改完订阅里的地址立刻生效，刷新订阅不会被冲掉。
        </p>
        <input className="input font-mono" value={dialValue} onChange={e => setDialValue(e.target.value)}
          placeholder={dialNode?.host ? `${dialNode.host}:${dialNode.port}` : '如 your-server.com:443'} />
      </Modal>
    </div>
  )
}
