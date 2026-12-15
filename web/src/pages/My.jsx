import { useEffect, useState } from 'react'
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

  const putEntries = async (entries, okMsg) => {
    try {
      const d = await api.put('/me/selfuse/list', { entries })
      setPayload(d)
      if (okMsg) toast(okMsg)
      return d
    } catch (e) {
      toast(e.message, 'error')
      return null
    }
  }

  const removeRow = async (row) => {
    const entries = asArray(payload.list).map(r => r.key).filter(k => k !== row.key)
    await putEntries(entries, `已移出「${row.name}」`)
  }

  const joinPicked = async (keys) => {
    const entries = [...asArray(payload.list).map(r => r.key), ...keys]
    const d = await putEntries(entries, `已加入 ${keys.length} 个节点`)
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
