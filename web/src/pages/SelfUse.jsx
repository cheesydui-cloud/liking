import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../lib/api'
import { asArray } from '../lib/safe'
import { Modal } from '../components/ui'
import Flag, { regionOf } from '../components/Flag'
import { protoShort } from '../lib/forwards'

// 管理员自用（v0.12.0）：个人清单 = 订阅内容。这页只列管理员拉进清单的
// 节点（本地节点池 + kids 外部节点），其余节点不出现。不可用节点把原因
// 直接写在行上，暂时不进订阅、恢复后自动回来，不静默消失。

const KIDS_PROTO = {
  vless: 'VLESS', ss: 'SS', trojan: 'Trojan', vmess: 'VMess',
  hysteria2: 'Hysteria2', tuic: 'TUIC', socks5: 'SOCKS5', socks: 'SOCKS5',
}

function protoLabel(row) {
  if (row.kind === 'kids') return KIDS_PROTO[row.profile] || String(row.profile || '').toUpperCase()
  return protoShort(row.profile)
}

function agoText(ts) {
  if (!ts) return '还没同步过'
  const sec = Math.max(0, Math.floor(Date.now() / 1000) - Number(ts))
  if (sec < 60) return '刚刚同步'
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前同步`
  if (sec < 86400) return `${Math.floor(sec / 3600)} 小时前同步`
  return `${Math.floor(sec / 86400)} 天前同步`
}

function LatencyPill({ row }) {
  if (row.kind === 'kids') return null // 外部节点不显示延迟：订阅 URL 里没有延迟数据，liking 也不替 kids 测
  if (row.note) return <span className="su-pill lat-none">{row.note}</span>
  if (row.state === 'ok') {
    const ms = Number(row.latency_ms) || 0
    return <span className={`su-pill ${ms >= 120 ? 'lat-mid' : 'lat-ok'}`}>{ms} ms</span>
  }
  return <span className="su-pill lat-none">未测</span>
}

function StatusPill({ row }) {
  if (row.kind === 'kids') {
    return row.available
      ? <span className="su-pill ok"><i />在线</span>
      : <span className="su-pill off"><i />不可用</span>
  }
  if (row.reason === '实例离线') return <span className="su-pill off"><i />离线</span>
  if (!row.available) return <span className="su-pill off"><i />不可用</span>
  if (row.state === 'down') return <span className="su-pill warn"><i />不通</span>
  if (row.state === 'ok') return <span className="su-pill ok"><i />在线</span>
  return <span className="su-pill off"><i />未测</span>
}

function NodeTags({ row }) {
  return (
    <span className="su-tags">
      {row.kind === 'kids' ? <span className={`su-srcbadge${row.available ? '' : ' off'}`}><i />kids</span> : null}
      <StatusPill row={row} />
      <span className="su-pill proto">{protoLabel(row)}</span>
      {row.line_kind === 'chain' ? <span className="su-pill relay">中转</span> : null}
      <LatencyPill row={row} />
    </span>
  )
}

function srcLine(row) {
  if (row.kind === 'kids') return 'kids 订阅 · 外部节点'
  if (row.owned) return `${row.server_name || ''} · 自建中转`
  return row.server_name || ''
}

export function SelfUseList({ payload, onRemove, onPull, onCopy }) {
  const rows = asArray(payload?.list)
  const counts = payload?.counts || {}
  return (
    <div>
      <div className="su-sec-t">
        <h2>我的节点</h2>
        <span className="su-cnt">个人清单 · 需要哪个去节点池里拉，拉进来才进订阅</span>
        <span className="flex-1" />
        <button type="button" className="btn-primary su-pull" onClick={onPull}>＋ 从节点池拉取</button>
      </div>
      {rows.length === 0 ? (
        <div className="su-rows">
          <div className="su-empty">
            <div className="text-[14px] font-medium">清单是空的，订阅也是空的</div>
            <p className="text-[13px] text-ink-mut mt-1">点「从节点池拉取」，把你要用的节点勾进来。</p>
          </div>
        </div>
      ) : (
        <div className="su-rows">
          {rows.map(row => (
            <div key={row.key} className={`su-row${row.available ? '' : ' is-na'}`}>
              <div className="su-who">
                <span className="su-nm">{row.name}</span>
                <span className="su-src">{srcLine(row)}</span>
                {!row.available && row.reason ? (
                  <span className={`su-reason${row.reason === '实例离线' || row.reason === '节点已删除' ? ' bad' : ''}`}>{row.reason} · 暂时不进订阅</span>
                ) : null}
              </div>
              <NodeTags row={row} />
              <span className="su-addr">{row.host}{row.port ? `:${row.port}` : ''}</span>
              <button type="button" className="su-copy" onClick={() => onCopy(row)}>复制</button>
              <button type="button" className="su-remove" onClick={() => onRemove(row)}>移出</button>
            </div>
          ))}
        </div>
      )}
      <p className="su-foot">
        口径：这页只列个人清单里的节点（当前 {counts.list || 0} 个：本地 {counts.local || 0} · kids {counts.kids || 0}），
        其中 {counts.in_sub || 0} 个当前可进订阅。移出 = 从清单移除、订阅随之少一个，节点本身不受影响。
        本地节点延迟 = 后台自动探测实测值，无样本显示「未测」；kids 外部节点只同步状态，不显示延迟，流量也不计入 liking。
      </p>
    </div>
  )
}

export function NodePoolPicker({ open, payload, onClose, onJoin, onSyncKids, syncing }) {
  const [query, setQuery] = useState('')
  const [picked, setPicked] = useState(() => new Set())
  useEffect(() => { if (open) setPicked(new Set()) }, [open ])

  const groups = asArray(payload?.pool?.groups)
  const kids = payload?.pool?.kids || {}
  const kidsStatus = kids.status || {}
  const listCount = Number(payload?.counts?.list) || 0

  const match = (row, extra) => {
    const q = query.trim().toLowerCase()
    if (!q) return true
    return [row.name, row.host, row.server_name, extra].join(' ').toLowerCase().includes(q)
  }

  const toggle = (key) => {
    setPicked(prev => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  const pickedLocal = useMemo(() => {
    let n = 0
    for (const g of groups) for (const row of asArray(g.nodes)) if (picked.has(row.key)) n++
    return n
  }, [groups, picked])
  const pickedKids = useMemo(() => {
    let n = 0
    for (const row of asArray(kids.nodes)) if (picked.has(row.key)) n++
    return n
  }, [kids, picked])

  const poolRow = (row) => {
    const inList = !!row.in_list
    const isPicked = picked.has(row.key)
    const na = !row.available
    return (
      <div key={row.key} className={`su-prow${inList ? ' inlist' : ''}${isPicked ? ' picked' : ''}${na && !inList ? ' na' : ''}`}>
        <button
          type="button"
          className={`su-cb${inList ? ' lock' : isPicked ? ' on' : na ? ' dis' : ''}`}
          disabled={inList || na}
          onClick={() => toggle(row.key)}
          aria-label={inList ? '已加入' : na ? '不可用' : isPicked ? '取消选择' : '选择'}
        >{inList || isPicked ? '✓' : na ? '✕' : ''}</button>
        <span className="su-nm" style={{ fontWeight: 650 }}>{row.name}</span>
        <span className="su-tags">
          {row.kind === 'kids' ? <span className="su-srcbadge"><i />kids</span> : null}
          <StatusPill row={row} />
          <span className="su-pill proto">{protoLabel(row)}</span>
          {row.line_kind === 'chain' ? <span className="su-pill relay">中转</span> : null}
          <LatencyPill row={row} />
          {na && !inList ? <span className="su-pill reason-b">{row.reason} · 不能加入</span> : null}
        </span>
        <span className="su-addr" style={{ flex: 1 }}>{row.host}{row.port ? `:${row.port}` : ''}</span>
        {inList ? <span className="su-pill added">已加入</span> : null}
      </div>
    )
  }

  const totalPicked = pickedLocal + pickedKids

  return (
    <Modal
      open={open}
      title="从节点池拉取"
      wide
      onClose={onClose}
      footer={
        <>
          <span className="su-sel">已新选 <b>{totalPicked}</b> 个（本地 {pickedLocal} · kids {pickedKids}）· 加入后个人清单变 {listCount + totalPicked} 个</span>
          <span className="flex-1" />
          <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
          <button type="button" className="btn-primary" disabled={totalPicked === 0} onClick={() => onJoin([...picked])}>
            加入个人清单{totalPicked ? `（${totalPicked}）` : ''}
          </button>
        </>
      }
    >
      <div className="text-[12.5px] text-ink-mut leading-relaxed">
        节点池 = liking 本地节点库 + kids 外部节点池。<b>不可用的节点也列出来，原因直接标在行上，不能勾</b>——不用勾完才发现用不了。勾选后点「加入个人清单」，订阅随之更新。
      </div>
      <div className="su-search">
        <input className="input-field" placeholder="搜索名称 / 实例 / 地址 / 来源" value={query} onChange={e => setQuery(e.target.value)} />
      </div>
      <div className="su-pool">
        {groups.map(g => {
          const rows = asArray(g.nodes).filter(r => match(r, g.server_name))
          if (!rows.length) return null
          const region = regionOf(g)
          const inCount = asArray(g.nodes).filter(r => r.in_list).length
          return (
            <div key={g.server_id}>
              <div className="su-pghead">
                <Flag code={region.code} source={region.source} flat />
                <span className="su-gname">{g.server_name}</span>
                <span className={`su-pill ${g.online ? 'ok' : 'off'}`}><i />{g.online ? '在线' : '离线'}</span>
                <span className="su-gcnt">{asArray(g.nodes).length} 个节点 · 已加入 {inCount}</span>
              </div>
              <div className="su-prows">{rows.map(poolRow)}</div>
            </div>
          )
        })}
        <div className="su-srcghead">
          <span className="su-srcbadge"><i />kids</span>
          <span className="su-gname">kids 外部节点池</span>
          <span className="su-gcnt">
            {kidsStatus.configured
              ? `${asArray(kids.nodes).length} 个节点 · 经 kids 订阅 URL 拉取（kids 独立运行）`
              : '还没配置 kids 订阅 URL'}
          </span>
          <span className="su-sync">
            {kidsStatus.configured ? (
              <>
                <i style={{ background: kidsStatus.ok ? '#257A47' : '#C04545' }} />
                {kidsStatus.ok ? agoText(kidsStatus.last_ok_at) : `同步失败${kidsStatus.error ? `：${kidsStatus.error}` : ''}`}
                <button type="button" className="su-syncbtn" disabled={syncing} onClick={onSyncKids}>{syncing ? '同步中…' : '立即同步'}</button>
              </>
            ) : (
              <Link to="/settings" className="linkish">去设置里填 kids 订阅 URL</Link>
            )}
          </span>
        </div>
        {kidsStatus.configured ? (
          <div className="su-prows">{asArray(kids.nodes).filter(r => match(r, 'kids')).map(poolRow)}</div>
        ) : null}
      </div>
    </Modal>
  )
}

export function useSelfuseData() {
  const [payload, setPayload] = useState(null)
  const [ready, setReady] = useState(false)
  const [error, setError] = useState('')
  const load = async () => {
    try {
      const d = await api.get('/me/selfuse')
      setPayload(d)
      setError('')
    } catch (e) {
      setError(e.message || '加载失败')
    } finally {
      setReady(true)
    }
  }
  useEffect(() => { load() }, [])
  return { payload, setPayload, ready, error, reload: load }
}

export function SelfUseEnableCard({ onEnable, busy }) {
  return (
    <div className="su-enable">
      <div className="text-[15px] font-semibold">开启个人清单模式</div>
      <p className="text-[13px] text-ink-soft mt-1.5 leading-relaxed">
        开启后，这页只显示你从节点池拉进来的节点，订阅内容 = 个人清单：清单里有几个，订阅里就有几个；清单清空，订阅就是空的。
        现在的标星规则（不标 = 全部进）只对你这个管理员账号被个人清单取代，普通用户不受影响。
      </p>
      <p className="text-[13px] text-ink-soft mt-1.5 leading-relaxed">
        切换时会自动把<b>当前正在进你订阅的节点原样导入清单</b>，订阅内容一个不变，之后你再慢慢往外移。
      </p>
      <button type="button" className="btn-primary mt-3" disabled={busy} onClick={onEnable}>
        {busy ? '切换中…' : '开启个人清单模式（导入当前订阅节点）'}
      </button>
    </div>
  )
}

export function selfuseCopyText(row) {
  if (row?.profile === 'wireguard' && row.conf) return row.conf
  return row?.uri || ''
}
