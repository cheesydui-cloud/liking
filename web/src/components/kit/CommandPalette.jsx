import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../../lib/api'
import { peekList } from '../../lib/listCache'
import { asArray } from '../../lib/safe'
import { Icon } from '../ui'

// Cmd+K 命令面板（阶段二 v0.6.0）：页面 / 用户 / 节点 / 实例 / 套餐，分组、键盘选择、最近 5 条。
// 由 Layout 的 GlobalSearch 整体迁入，行为不回退；落点升级：
// 用户 → /users?open=<id>，实例 → /servers?focus-server=<id>，节点 → /nodes?focus-node=<id>，
// 套餐 → /packages?q=<name>（不变），另加「页面」分组直达各管理页。
const PAGES = [
  { name: '总览', to: '/' },
  { name: '实例', to: '/servers' },
  { name: '节点', to: '/nodes' },
  { name: '用户', to: '/users' },
  { name: '套餐', to: '/packages' },
  { name: '中转', to: '/forwards' },
  { name: '流量', to: '/traffic' },
  { name: '分流', to: '/split' },
  { name: '设置', to: '/settings' },
]

export function CommandPalette({ open, onClose }) {
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [idx, setIdx] = useState(0)
  const [data, setData] = useState({ users: [], nodes: [], servers: [], packages: [] })
  const [recent, setRecent] = useState(() => {
    try { return JSON.parse(localStorage.getItem('lk-recent-search') || '[]') } catch { return [] }
  })
  useEffect(() => {
    if (!open) return
    setQ(''); setIdx(0)
    let live = true
    const cached = {
      users: asArray(peekList('users')), nodes: asArray(peekList('inbounds')),
      servers: asArray(peekList('servers')), packages: asArray(peekList('packages')),
    }
    setData(cached)
    Promise.allSettled([api.get('/users'), api.get('/inbounds'), api.get('/servers'), api.get('/packages')])
      .then(([u, n, sv, pk]) => {
        if (!live) return
        setData({
          users: u.status === 'fulfilled' ? asArray(u.value.users) : cached.users,
          nodes: n.status === 'fulfilled' ? asArray(n.value.inbounds) : cached.nodes,
          servers: sv.status === 'fulfilled' ? asArray(sv.value.servers) : cached.servers,
          packages: pk.status === 'fulfilled' ? asArray(pk.value.packages) : cached.packages,
        })
      })
    return () => { live = false }
  }, [open])
  // Esc 全局关闭：焦点落在结果按钮上时输入框的 onKeyDown 收不到，补一层文档级监听。
  useEffect(() => {
    if (!open) return
    const onEsc = (e) => { if (e.key === 'Escape') onClose() }
    document.addEventListener('keydown', onEsc)
    return () => document.removeEventListener('keydown', onEsc)
  }, [open, onClose])
  if (!open) return null
  const needle = q.trim().toLowerCase()
  const hit = (...vals) => !needle || vals.some(v => String(v || '').toLowerCase().includes(needle))
  const groups = [
    { label: '页面', items: PAGES.filter(p => hit(p.name, p.to))
      .map(p => ({ key: `pg${p.to}`, name: p.name, hint: p.to, to: p.to })) },
    { label: '用户', items: data.users.filter(u => u.role !== 'admin' && hit(u.username, u.remark, u.package_name)).slice(0, 8)
      .map(u => ({ key: `u${u.id}`, name: u.username, hint: u.package_name || '未绑定套餐', to: `/users?open=${u.id}` })) },
    { label: '节点', items: data.nodes.filter(n => hit(n.name, n.server_name, n.host)).slice(0, 8)
      .map(n => ({ key: `n${n.id}`, name: n.name || `节点 ${n.id}`, hint: n.server_name || '', to: `/nodes?focus-node=${n.id}` })) },
    { label: '实例', items: data.servers.filter(sv => hit(sv.name, sv.public_host)).slice(0, 8)
      .map(sv => ({ key: `s${sv.id}`, name: sv.name, hint: sv.public_host || '', to: `/servers?focus-server=${sv.id}` })) },
    { label: '套餐', items: data.packages.filter(pk => hit(pk.name)).slice(0, 8)
      .map(pk => ({ key: `p${pk.id}`, name: pk.name, hint: '', to: `/packages?q=${encodeURIComponent(pk.name || '')}` })) },
  ].filter(g => g.items.length)
  const flat = groups.flatMap(g => g.items)
  const go = (item) => {
    if (!item) return
    const next = [item.name, ...recent.filter(r => r !== item.name)].slice(0, 5)
    setRecent(next)
    try { localStorage.setItem('lk-recent-search', JSON.stringify(next)) } catch {}
    onClose()
    navigate(item.to)
  }
  const onKey = (e) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); setIdx(i => Math.min(flat.length - 1, i + 1)) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setIdx(i => Math.max(0, i - 1)) }
    else if (e.key === 'Enter') { e.preventDefault(); go(flat[idx]) }
    else if (e.key === 'Escape') onClose()
  }
  let cursor = -1
  return (
    <div className="fixed inset-0 z-[85] px-4">
      <button type="button" className="absolute inset-0 modal-scrim" aria-label="关闭搜索" onClick={onClose} />
      <div className="cmdk-panel relative" role="dialog" aria-modal="true" aria-label="全局搜索">
        <input className="cmdk-input" autoFocus placeholder="搜索页面、用户、节点、实例、套餐…" value={q}
          onChange={e => { setQ(e.target.value); setIdx(0) }} onKeyDown={onKey} aria-label="全局搜索" />
        <div className="cmdk-list">
          {!needle && recent.length ? (
            <>
              <div className="cmdk-group">最近搜索</div>
              {recent.map(r => (
                <button key={r} type="button" className="cmdk-item" onClick={() => setQ(r)}>
                  <Icon name="clock" size={15} />{r}
                </button>
              ))}
            </>
          ) : null}
          {groups.map(g => (
            <div key={g.label}>
              <div className="cmdk-group">{g.label}</div>
              {g.items.map(item => {
                cursor += 1
                const my = cursor
                return (
                  <button key={item.key} type="button" className={`cmdk-item${my === idx ? ' is-on' : ''}`}
                    onMouseEnter={() => setIdx(my)} onClick={() => go(item)}>
                    <span className="truncate">{item.name}</span>
                    {item.hint ? <span className="cmdk-hint truncate">{item.hint}</span> : null}
                  </button>
                )
              })}
            </div>
          ))}
          {needle && !flat.length ? <div className="px-2 py-6 text-center text-[13px] text-ink-mut">没有找到「{q}」</div> : null}
        </div>
      </div>
    </div>
  )
}

export default CommandPalette
