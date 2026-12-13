import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../lib/api'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { spliceById } from '../lib/cardOrder'
import { DragHandle, SortableGrid, useCardOrder } from '../components/SortableGrid'
import { startPoll } from '../lib/poll'
import { createOpLock } from '../lib/opLock'
import { asArray, isAbort } from '../lib/safe'
import { copyText } from '../lib/copy'
import { useToast, useDialog, useUser } from '../components/Layout'
import { Badge, CopyText, DayBars, Drawer, DrawerSection, Empty, Field, FilterTabs, FoxMark, Icon, Kv, Meter, Modal, MoreMenu, PageHead, SearchInput, SkeletonRows, Tip, billedBytes, fmtBps, fmtBytes, fmtDate, fmtDateShort } from '../components/ui'
import { useLocation, useSearchParams } from 'react-router-dom'
import { daily7Of } from '../lib/cardBits'
import { UserDataPanel } from '../components/kit/UserDataPanel'
import { DotMatrix } from '../components/kit/DotMatrix'
import { Countdown } from '../components/kit/Countdown'
import { SubPanel, panelBase } from '../components/SubPanel'
import { NodePreviewList } from '../components/NodePreview'
import { catsForPreset, presetLabel, SubRulePicker, userRulePresets } from '../components/SubRules'
import { SpeedField } from '../components/SpeedField'
import { formatSpeedLimit, kbpsFromForm, speedFormFromKbps } from '../lib/speed'

function randPassword() {
  const a = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
  const b = new Uint8Array(10)
  crypto.getRandomValues(b)
  return [...b].map(x => a[x % a.length]).join('')
}

function trafficCap(u, pkgs) {
  if (u.traffic_limit != null) return Number(u.traffic_limit)
  const p = pkgs.find(x => x.id === u.package_id)
  return p?.traffic_bytes || 0
}

function ymd(ts) {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return ''
  return new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(d)
}

function ymdToUnix(s) {
  if (!s) return 0
  const d = new Date(`${s}T23:59:59+08:00`)
  const n = d.getTime()
  return Number.isNaN(n) ? 0 : Math.floor(n / 1000)
}

function shanghaiToday() {
  return new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(new Date())
}

function addCalendarMonths(ymdStr, months) {
  const [y, m, d] = String(ymdStr).split('-').map(Number)
  const target = new Date(Date.UTC(y, m - 1 + months, 1))
  const last = new Date(Date.UTC(target.getUTCFullYear(), target.getUTCMonth() + 1, 0)).getUTCDate()
  const day = Math.min(d, last)
  const z = n => String(n).padStart(2, '0')
  return `${target.getUTCFullYear()}-${z(target.getUTCMonth() + 1)}-${z(day)}`
}

function gbFromBytes(n) {
  if (n == null || n === '') return ''
  const gb = Number(n) / (1024 ** 3)
  if (!Number.isFinite(gb) || gb < 0) return ''
  if (gb === 0) return '0'
  return String(Math.round(gb * 1000) / 1000)
}

function bytesFromGB(s) {
  if (s == null || String(s).trim() === '') return null
  const n = Number(s)
  if (!Number.isFinite(n) || n < 0) return null
  return Math.round(n * 1024 * 1024 * 1024)
}

function usedDraft(bytes) {
  const n = Math.max(0, Number(bytes) || 0)
  if (n >= 1024 ** 3) {
    const g = n / 1024 ** 3
    return { value: String(Math.round(g * 1000) / 1000), unit: 'G' }
  }
  const m = n / 1024 ** 2
  return { value: String(Math.round(m * 100) / 100), unit: 'M' }
}

function bytesFromUsed(value, unit) {
  const raw = String(value ?? '').trim()
  if (raw === '') return null
  const n = Number(raw)
  if (!Number.isFinite(n) || n < 0) return null
  const mul = unit === 'G' ? 1024 ** 3 : 1024 ** 2
  const bytes = Math.round(n * mul)
  if (!Number.isSafeInteger(bytes) || bytes > 1024 ** 5) return null
  return bytes
}

const emptyForm = { username: '', password: '', remark: '', package_id: '', duration: '3', days: '', expires: '', traffic_gb: '', enabled: true, traffic_reset_day: 0, speed_value: '', speed_unit: 'mbps' }

function daysInMonth(year, month) {
  if (!year || !month) return 31
  return new Date(Date.UTC(year, month, 0)).getUTCDate()
}

function DateDropdowns({ value, onChange }) {
  const today = shanghaiToday()
  const [ty, tm, td] = today.split('-').map(Number)
  const parts = String(value || '').split('-').map(Number)
  const year = parts[0] || 0
  const month = parts[1] || 0
  const day = parts[2] || 0
  const years = []
  for (let y = ty; y <= ty + 30; y++) years.push(y)
  const minMonth = year === ty ? tm : 1
  const shownMonth = month && month >= minMonth ? month : minMonth
  const maxDay = year ? daysInMonth(year, shownMonth) : 31
  const minDay = year === ty && shownMonth === tm ? td : 1
  const months = []
  for (let m = minMonth; m <= 12; m++) months.push(m)
  const days = []
  for (let d = minDay; d <= maxDay; d++) days.push(d)
  const shownDay = year ? Math.min(Math.max(day || minDay, minDay), maxDay) : 0
  const z = n => String(n).padStart(2, '0')
  const set = (y, m, d) => {
    if (!y) {
      onChange('')
      return
    }
    let mm = m || (y === ty ? tm : 1)
    if (y === ty && mm < tm) mm = tm
    const last = daysInMonth(y, mm)
    let dd = d || (y === ty && mm === tm ? td : 1)
    if (y === ty && mm === tm && dd < td) dd = td
    if (dd > last) dd = last
    onChange(`${y}-${z(mm)}-${z(dd)}`)
  }
  return (
    <div className="date-drop">
      <select className="input-field" aria-label="年" value={year || ''} onChange={e => set(Number(e.target.value), month, day)}>
        <option value="">不限期</option>
        {years.map(y => <option key={y} value={y}>{y}年</option>)}
      </select>
      <select className="input-field" aria-label="月" value={year ? shownMonth : ''} disabled={!year} onChange={e => set(year, Number(e.target.value), day)}>
        {year ? months.map(m => <option key={m} value={m}>{m}月</option>) : <option value="">月</option>}
      </select>
      <select className="input-field" aria-label="日" value={year ? shownDay : ''} disabled={!year} onChange={e => set(year, shownMonth, Number(e.target.value))}>
        {year ? days.map(d => <option key={d} value={d}>{d}日</option>) : <option value="">日</option>}
      </select>
    </div>
  )
}

function DurationPicker({ duration, expires, onDuration, onExpires }) {
  return (
    <div>
      <div className="text-[12px] font-medium text-ink-soft mb-1.5">时长</div>
      <div className="seg" role="group" aria-label="时长">
        {[['3', '3个月'], ['6', '6个月'], ['12', '1年'], ['custom', '自定义']].map(([id, lab]) => (
          <button key={id} type="button" className={`seg-item${duration === id ? ' is-on' : ''}`} onClick={() => onDuration(id)}>{lab}</button>
        ))}
      </div>
      {duration === 'custom' ? (
        <>
          <DateDropdowns value={expires} onChange={onExpires} />
          <div className="text-[12px] text-ink-mut mt-1.5">选年、月、日作为到期日。选不限期则一直有效。</div>
        </>
      ) : (
        <div className="text-[12px] text-ink-mut mt-1.5">按自然月。1月31日加1个月，到期日是2月最后一天。</div>
      )}
    </div>
  )
}

function packageFieldHint(editing, editUser, f, selectedPkg) {
  const switched = editing && Number(f.package_id || 0) !== Number(editUser?.package_id || 0) && f.package_id
  if (switched && selectedPkg?.reset_mode === 'anniversary') return '更换套餐会清零已用流量。按开通日不会自动写到已有用户，请在下面填每月几号。'
  if (switched) return '更换套餐会清零已用流量'
  if (!editing && selectedPkg?.reset_mode === 'anniversary') return '按开通日清零：今天是几号，以后每月这一天清已用流量。首月按整月计。'
  return undefined
}

function speedLimitBps(kbps) {
  const n = Number(kbps) || 0
  if (n <= 0) return 0
  return n * 1000
}

function userExpiryTs(u) {
  const a = Number(u?.expires_at) || 0
  const b = Number(u?.package_expires_at) || 0
  if (!a) return b
  if (!b) return a
  return Math.min(a, b)
}

function TGMark() {
  return (
    <span className="tg-mark" title="已绑定 Telegram">
      <svg width="11" height="11" viewBox="0 0 24 24" aria-hidden="true">
        <path fill="currentColor" d="M21.8 4.2 2.9 11.4c-1.2.5-1.2 1.1-.2 1.4l4.8 1.5 11.1-7c.5-.3 1-.1.6.2l-9 8.2-.3 4.8c.5 0 .7-.2 1-.5l2.4-2.3 5 3.7c.9.5 1.6.2 1.8-.9l3.3-15.4c.3-1.3-.5-1.9-1.6-1.5z" />
      </svg>
      TG
    </span>
  )
}

function UserFlags({ u }) {
  if (u.role === 'admin') return null
  const flags = []
  const exp = userExpiryTs(u)
  const now = Date.now()
  if (exp && exp * 1000 < now) flags.push(<Badge key="exp" tone="danger">到期</Badge>)
  else if (exp && exp * 1000 < now + 7 * 86400 * 1000) flags.push(<Badge key="soon" tone="warn">即将到期</Badge>)
  if (u.traffic_cap > 0 && billedBytes(u) >= u.traffic_cap) flags.push(<Badge key="cap" tone="danger">超量</Badge>)
  else if (u.quota_ratio >= 80) flags.push(<Badge key="q" tone="warn">{u.quota_ratio}%</Badge>)
  if (u.enabled === false) flags.push(<Badge key="off" tone="muted">停用</Badge>)
  if (u.speed_limit > 0) flags.push(<Badge key="spd" tone="muted">{formatSpeedLimit(u.speed_limit)}</Badge>)
  if (u.sub_rule_preset) flags.push(<Badge key="rule" tone="muted">独立规则</Badge>)
  const deny = denyBadgeText(u)
  if (deny) flags.push(<Badge key="deny" tone="muted">{deny}</Badge>)
  if (Array.isArray(u.allow_ips) && u.allow_ips.length) flags.push(<Badge key="ip" tone="muted">IP 白名单</Badge>)
  if (!flags.length) return null
  return flags
}

const siteDenyFallback = [
  { name: 'tiktok', label: 'TikTok', group: '社交' },
  { name: 'facebook', label: 'Facebook', group: '社交' },
  { name: 'instagram', label: 'Instagram', group: '社交' },
  { name: 'twitter', label: 'Twitter / X', group: '社交' },
  { name: 'telegram', label: 'Telegram', group: '社交' },
  { name: 'discord', label: 'Discord', group: '社交' },
  { name: 'whatsapp', label: 'WhatsApp', group: '社交' },
  { name: 'line', label: 'LINE', group: '社交' },
  { name: 'reddit', label: 'Reddit', group: '社交' },
  { name: 'linkedin', label: 'LinkedIn', group: '社交' },
  { name: 'pinterest', label: 'Pinterest', group: '社交' },
  { name: 'snapchat', label: 'Snapchat', group: '社交' },
  { name: 'threads', label: 'Threads', group: '社交' },
  { name: 'weibo', label: '微博', group: '社交' },
  { name: 'xiaohongshu', label: '小红书', group: '社交' },
  { name: 'douyin', label: '抖音', group: '社交' },
  { name: 'youtube', label: '油管', group: '视频' },
  { name: 'netflix', label: 'Netflix', group: '视频' },
  { name: 'twitch', label: 'Twitch', group: '视频' },
  { name: 'bilibili', label: '哔哩哔哩', group: '视频' },
  { name: 'openai', label: 'ChatGPT', group: 'AI' },
  { name: 'claude', label: 'Claude', group: 'AI' },
  { name: 'gemini', label: 'Gemini', group: 'AI' },
  { name: 'grok', label: 'Grok', group: 'AI' },
  { name: 'perplexity', label: 'Perplexity', group: 'AI' },
  { name: 'deepseek', label: 'DeepSeek', group: 'AI' },
  { name: 'huggingface', label: 'Hugging Face', group: 'AI' },
  { name: 'midjourney', label: 'Midjourney', group: 'AI' },
  { name: 'characterai', label: 'Character.AI', group: 'AI' },
  { name: 'copilot', label: 'Copilot', group: 'AI' },
  { name: 'kimi', label: 'Kimi', group: 'AI' },
  { name: 'tongyi', label: '通义千问', group: 'AI' },
  { name: 'doubao', label: '豆包', group: 'AI' },
  { name: 'poe', label: 'Poe', group: 'AI' },
  { name: 'google', label: '谷歌', group: '工具' },
  { name: 'speedtest', label: '测速', group: '工具' },
  { name: 'iplookup', label: 'IP 查询', group: '工具' },
]

const siteDenyGroupOrder = ['社交', '视频', 'AI', '工具']

function catalogGroups(catalog) {
  const by = {}
  for (const c of catalog || []) {
    const g = c.group || '其它'
    if (!by[g]) by[g] = []
    by[g].push(c)
  }
  const order = [...siteDenyGroupOrder]
  for (const g of Object.keys(by)) {
    if (!order.includes(g)) order.push(g)
  }
  return order.filter(g => by[g]?.length).map(g => [g, by[g]])
}

const siteFilterTabs = [
  ['', '不限制'],
  ['deny', '禁止这些'],
  ['allow', '只允许这些'],
]

function denyCatLabel(name, catalog) {
  const hit = (catalog || siteDenyFallback).find(c => c.name === name)
  return hit ? hit.label : name
}

function siteFilterModeOf(u) {
  const m = String(u?.site_filter_mode || '')
  if (m === 'allow' || m === 'deny') return m
  if (m === 'off') return ''
  const cats = Array.isArray(u?.site_deny_categories) ? u.site_deny_categories : []
  const domains = Array.isArray(u?.site_deny_domains) ? u.site_deny_domains : []
  if (cats.length || domains.length) return 'deny'
  return ''
}

function denyBadgeText(u) {
  const mode = siteFilterModeOf(u)
  if (!mode) return ''
  const cats = Array.isArray(u?.site_deny_categories) ? u.site_deny_categories : []
  const domains = Array.isArray(u?.site_deny_domains) ? u.site_deny_domains : []
  if (!cats.length && !domains.length) return ''
  const parts = cats.map(n => denyCatLabel(n))
  if (domains.length) parts.push(domains.length === 1 ? domains[0] : `${domains.length} 个域名`)
  const joined = parts.join('、')
  return mode === 'allow' ? `只允许：${joined}` : `已禁止：${joined}`
}

function parseDenyLines(text) {
  return String(text || '').split(/[\s,;]+/).map(s => s.trim()).filter(Boolean)
}

function cardDate(ts) {
  if (!ts) return '不限期'
  const d = new Date(Number(ts) * 1000)
  if (Number.isNaN(d.getTime())) return '暂无日期'
  return new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(d)
}

function formatUserCard(u, pkgs = [], base) {
  const origin = panelBase(base)
  const lines = [`网址：${origin}`, `账号：${u.username || ''}`]
  if (u.password) lines.push(`密码：${u.password}`)
  lines.push(`到期：${cardDate(userExpiryTs(u))}`)
  if (u.package_name) lines.push(`套餐：${u.package_name}`)
  else if (u.role !== 'admin') lines.push('套餐：未绑定')
  if (u.role !== 'admin') {
    const cap = u.traffic_cap || trafficCap(u, pkgs)
    if (cap > 0) lines.push(`流量：${fmtBytes(billedBytes(u))} / ${fmtBytes(cap)}`)
    else lines.push('流量：不限')
    if (Number(u.traffic_reset_day) > 0) lines.push(`每月 ${u.traffic_reset_day} 号清零`)
    if (u.speed_limit > 0) lines.push(`限速：${formatSpeedLimit(u.speed_limit)}`)
    else lines.push('限速：不限')
    if (Array.isArray(u.allow_ips) && u.allow_ips.length) lines.push(`IP 白名单：${u.allow_ips.join('、')}`)
  }
  if (u.sub_token) lines.push(`订阅：${origin}/api/sub/${u.sub_token}`)
  if (u.remark) lines.push(`备注：${u.remark}`)
  if (u.enabled === false) lines.push('状态：停用')
  return lines.join('\n')
}

function userTone(u) {
  if (u.enabled === false) return 'is-off'
  const exp = userExpiryTs(u)
  if (exp && exp * 1000 < Date.now()) return 'is-fault'
  if (u.traffic_cap > 0 && billedBytes(u) >= u.traffic_cap) return 'is-fault'
  return 'is-pkg'
}

function wgSilent(u) {
  return u?.wg_stats === 'missing' || u?.wg_stats === 'unmatched' || u?.wg_stats === 'offline'
}

function wgRate(u, bps) {
  if (wgSilent(u) && !(Number(u.net_up_bps) > 0) && !(Number(u.net_down_bps) > 0)) return '未上报'
  return fmtBps(bps)
}

function wgHint(u) {
  if (u?.wg_stats === 'missing') return '入口 Agent 未上报 WireGuard 用量，请一键升级中转'
  if (u?.wg_stats === 'unmatched') return '隧道有流量，但没对上这个用户'
  if (u?.wg_stats === 'offline') return '入口 Agent 不在线，用量暂停'
  return ''
}

function Metric({ label, value, danger, plain, tone }) {
  return (
    <div className={`metric${tone ? ` is-${tone}` : ''}`}>
      <span className="metric-k">{label}</span>
      <span className={`metric-v${plain ? ' is-plain' : ''}${danger ? ' is-expired' : ''}`}>{value}</span>
    </div>
  )
}

function UserRulesModal({ user, onClose, onSaved }) {
  const toast = useToast()
  const [preset, setPreset] = useState(user.sub_rule_preset || '')
  const [cats, setCats] = useState(Array.isArray(user.sub_rule_categories) ? user.sub_rule_categories : [])
  const [catalog, setCatalog] = useState([])
  const [globalPreset, setGlobalPreset] = useState('balanced')
  const [globalCats, setGlobalCats] = useState([])
  const [busy, setBusy] = useState(false)
  const [ready, setReady] = useState(false)

  useEffect(() => {
    api.get('/settings').then(d => {
      const gp = d.sub_rule_preset || 'balanced'
      const list = Array.isArray(d.sub_rule_catalog) ? d.sub_rule_catalog : []
      const gc = Array.isArray(d.sub_rule_categories) ? d.sub_rule_categories : catsForPreset(gp, list)
      setCatalog(list)
      setGlobalPreset(gp)
      setGlobalCats(gc)
      const p = user.sub_rule_preset || ''
      setPreset(p)
      if (!p) setCats(gc)
      else if (p === 'custom') setCats(Array.isArray(user.sub_rule_categories) ? user.sub_rule_categories : [])
      else setCats(catsForPreset(p, list))
      setReady(true)
    }).catch(e => toast(e.message, 'error'))
  }, [user])

  const pickPreset = (id) => {
    setPreset(id)
    if (!id) setCats(globalCats)
    else if (id !== 'custom') setCats(catsForPreset(id, catalog))
  }

  const toggle = (name) => {
    setPreset('custom')
    setCats(prev => prev.includes(name) ? prev.filter(x => x !== name) : [...prev, name])
  }

  const save = async () => {
    setBusy(true)
    try {
      await api.put(`/users/${user.id}`, {
        sub_rule_preset: preset,
        sub_rule_categories: preset ? cats : [],
      })
      toast('已保存')
      onSaved()
      onClose()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  return (
    <Modal open title={`${user.username} 的分流规则`} onClose={onClose} size="lg" footer={
      <>
        <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
        <button type="button" className="btn-primary" disabled={busy || !ready} onClick={save}>{busy ? '保存中…' : '保存'}</button>
      </>
    }>
      <div className="space-y-4">
        <p className="text-[12px] text-ink-mut leading-relaxed">
          只改这个用户的 Clash Meta 与 sing-box 订阅。跟随全局则用「分流」里的规则。节点仍由套餐决定，通用 URI 不受影响。
        </p>
        {!preset ? (
          <p className="text-[12px] text-ink-mut">当前全局：{presetLabel(globalPreset)}，{globalCats.length} 类。点规则会变成这个用户自己的自定义。</p>
        ) : null}
        <SubRulePicker
          preset={preset}
          cats={cats}
          catalog={catalog}
          onPreset={pickPreset}
          onToggle={toggle}
          items={userRulePresets}
        />
      </div>
    </Modal>
  )
}

function UserDenyModal({ user, onClose, onSaved }) {
  const toast = useToast()
  const [catalog, setCatalog] = useState(siteDenyFallback)
  const [mode, setMode] = useState(() => siteFilterModeOf(user))
  const [cats, setCats] = useState(Array.isArray(user.site_deny_categories) ? user.site_deny_categories : [])
  const [custom, setCustom] = useState(Array.isArray(user.site_deny_domains) ? user.site_deny_domains.join('\n') : '')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    api.get('/settings').then(d => {
      const list = Array.isArray(d.site_deny_catalog) && d.site_deny_catalog.length ? d.site_deny_catalog : siteDenyFallback
      setCatalog(list)
    }).catch(() => setCatalog(siteDenyFallback))
  }, [user])

  const toggle = (name) => {
    setCats(prev => prev.includes(name) ? prev.filter(x => x !== name) : [...prev, name])
  }

  const save = async () => {
    const domains = mode ? parseDenyLines(custom) : []
    if (mode && domains.length > 50) {
      toast('自定义域名最多 50 个', 'error')
      return
    }
    if (mode === 'allow' && !cats.length && !domains.length) {
      toast('只允许至少选一个网站', 'error')
      return
    }
    setBusy(true)
    try {
      await api.put(`/users/${user.id}`, {
        site_filter_mode: mode,
        site_deny_categories: mode ? cats : [],
        site_deny_domains: mode ? domains : [],
      })
      toast('已保存，节点立刻生效')
      onSaved()
      onClose()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const hint = mode === 'allow'
    ? '只放行勾选的网站。走节点的流量立刻拦截。只允许时会关掉 Clash / sing-box 的国内直连，否则百度这些根本不到节点，需要重新拉取订阅。v2rayN 请关掉绕过大陆。局域网仍直连。测活和常用 DNS 自动放行。已建立的连接可能要重连。Mieru 无效。'
    : '在节点上拦截，Clash、v2rayN、URI 都生效，不用更新订阅。已建立的连接可能要重连。访问限制对 Mieru 无效。'

  return (
    <Modal open title={`${user.username} 的访问限制`} onClose={onClose} size="lg" footer={
      <>
        <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
        <button type="button" className="btn-primary" disabled={busy} onClick={save}>{busy ? '保存中…' : '保存'}</button>
      </>
    }>
      <div className="space-y-4">
        <p className="text-[12px] text-ink-mut leading-relaxed">{hint}</p>
        <FilterTabs value={mode} onChange={setMode} items={siteFilterTabs} />
        {mode ? (
          <>
            <div className="space-y-4">
              {catalogGroups(catalog).map(([g, items]) => (
                <div key={g}>
                  <div className="kicker mb-2">{g}</div>
                  <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
                    {items.map(c => {
                      const on = cats.includes(c.name)
                      return (
                        <button
                          key={c.name}
                          type="button"
                          className={`node-pick ${on ? 'is-on' : ''}`}
                          onClick={() => toggle(c.name)}
                        >
                          <span className={`node-check ${on ? 'is-on' : ''}`}>{on ? '✓' : ''}</span>
                          <span className="text-[13px] leading-snug">{c.label}</span>
                        </button>
                      )
                    })}
                  </div>
                </div>
              ))}
            </div>
            <Field label="自定义域名" hint="每行一个，域名或 IP。最多 50 个。">
              <textarea
                className="input-field"
                rows={5}
                placeholder={"instagram.com\n1.1.1.1"}
                value={custom}
                onChange={e => setCustom(e.target.value)}
              />
            </Field>
          </>
        ) : (
          <p className="text-[12px] text-ink-mut">这个用户走节点时不拦网站。</p>
        )}
      </div>
    </Modal>
  )
}

function UserAllowIPModal({ user, onClose, onSaved }) {
  const toast = useToast()
  const [text, setText] = useState(Array.isArray(user.allow_ips) ? user.allow_ips.join('\n') : '')
  const [busy, setBusy] = useState(false)

  const save = async () => {
    const lines = parseDenyLines(text)
    if (lines.length > 32) {
      toast('IP 白名单最多 32 条', 'error')
      return
    }
    setBusy(true)
    try {
      await api.put(`/users/${user.id}`, { allow_ips: lines })
      toast('已保存，节点立刻生效')
      onSaved()
      onClose()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  return (
    <Modal open title={`${user.username} 的 IP 白名单`} onClose={onClose} footer={
      <>
        <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
        <button type="button" className="btn-primary" disabled={busy} onClick={save}>{busy ? '保存中…' : '保存'}</button>
      </>
    }>
      <div className="space-y-4">
        <p className="text-[12px] text-ink-mut leading-relaxed">
          只限制这个用户从填写的 IP 连接节点。留空则这个用户不限制。同一端口上的其他用户照常连接。Mieru 和 WireGuard 不生效。已建立的连接可能要重连。
        </p>
        <Field label="来源 IP" hint="每行一个 IP 或网段，最多 32 条。">
          <textarea
            className="input-field"
            rows={6}
            placeholder={"1.2.3.4\n10.0.0.0/8"}
            value={text}
            onChange={e => setText(e.target.value)}
          />
        </Field>
      </div>
    </Modal>
  )
}

function expiryInfo(u) {
  const exp = userExpiryTs(u)
  if (!exp) return { text: '不限期', cls: '', title: '不限期' }
  const days = Math.ceil((exp * 1000 - Date.now()) / 86400000)
  const abs = fmtDate(exp)
  if (days < 0) return { text: `已到期 ${-days} 天`, cls: 'r-bad', title: abs }
  if (days === 0) return { text: '今天到期', cls: 'r-bad', title: abs }
  return { text: `${days} 天后到期`, cls: days <= 7 ? 'r-bad' : days <= 30 ? 'r-warn' : '', title: abs }
}
const pillTones = {
  ok: { background: '#E4F3EA', color: '#257A47' },
  warn: { background: '#F7EDD8', color: '#9A6514' },
  bad: { background: '#F9E8E8', color: '#B23636' },
  gray: { background: '#EEF0F3', color: '#55606E' },
}
function CardPill({ tone = 'gray', children, title }) {
  return (
    <span title={title} style={{ flex: 'none', height: 24, padding: '0 11px', fontSize: 12, fontWeight: 600, borderRadius: 999, display: 'inline-flex', alignItems: 'center', gap: 5, ...pillTones[tone] }}>{children}</span>
  )
}
function CdPill({ tone = 'gray', children }) {
  return (
    <span style={{ flex: 'none', fontSize: 11, fontWeight: 700, padding: '2.5px 9px', borderRadius: 999, display: 'inline-flex', alignItems: 'center', fontVariantNumeric: 'tabular-nums', ...pillTones[tone] }}>{children}</span>
  )
}
function expiryPill(u) {
  const exp = userExpiryTs(u)
  if (!exp) return { text: '不限期', tone: 'gray' }
  const days = Math.ceil((exp * 1000 - Date.now()) / 86400000)
  if (days < 0) return { text: `已到期 ${-days} 天`, tone: 'bad' }
  if (days === 0) return { text: '今天到期', tone: 'bad' }
  return { text: `剩 ${days} 天`, tone: days <= 7 ? 'bad' : days <= 30 ? 'warn' : 'ok' }
}
function soonExpiring(u) {
  const exp = userExpiryTs(u)
  if (!exp || u.enabled === false) return false
  const days = (exp * 1000 - Date.now()) / 86400000
  return days >= 0 && days <= 7
}
function lastActiveText(u) {
  const raw = u?.last_active_day
  if (raw == null || raw === '') return ''
  let dayStr = ''
  if (typeof raw === 'number' || /^\d+$/.test(String(raw))) {
    const n = Number(raw)
    if (!Number.isFinite(n) || n <= 0) return ''
    dayStr = ymd(n > 1e12 ? Math.floor(n / 1000) : n)
  } else {
    dayStr = String(raw).slice(0, 10)
  }
  if (!/^\d{4}-\d{2}-\d{2}$/.test(dayStr)) return ''
  const diff = Math.round((Date.parse(`${shanghaiToday()}T00:00:00Z`) - Date.parse(`${dayStr}T00:00:00Z`)) / 86400000)
  if (Number.isNaN(diff) || diff < 0) return ''
  if (diff === 0) return '今天'
  if (diff === 1) return '昨天'
  return `${diff} 天前`
}
// 用户卡精修 v2（users-redesign 定版）：深色低饱和头像渐变，按用户 id 稳定取色。
const AV_GRADS = [
  'linear-gradient(135deg,#3E5C50,#2A4238)',
  'linear-gradient(135deg,#6E443E,#472B26)',
  'linear-gradient(135deg,#5A6068,#3C4148)',
  'linear-gradient(135deg,#71553C,#48351F)',
  'linear-gradient(135deg,#44586E,#2C3A4A)',
  'linear-gradient(135deg,#55496E,#372E4C)',
]
// 头像字：用户名首字（中文取第一个汉字、英文取首字母大写）；用户名为空回退备注名首字；
// 都为空返回 ''，渲染处回退狐狸标。不再用 id 末两位（缺号扎眼、id≥100 撞号）。
function avatarInitial(u) {
  for (const raw of [u?.username, u?.remark]) {
    const s = String(raw || '').trim()
    if (!s) continue
    const ch = [...s][0]
    if (!ch) continue
    return /[a-z]/i.test(ch) ? ch.toUpperCase() : ch
  }
  return ''
}
// 套餐周期标签：只按套餐真实 cycle_days 推导，不编造计费档位。
function cycleTag(pkg) {
  const d = Number(pkg?.cycle_days) || 0
  if (d >= 360) return '年付'
  if (d >= 28 && d <= 31) return '月付'
  if (d === 7) return '周付'
  if (d > 0) return `${d} 天`
  return '周期'
}

// NEW-01：分桶口径与后端待办（internal/server/todos.go）逐项对齐——
// 仅统计启用中的非管理员用户；expiring=到期时间在 [now, now+7天]（秒级比较）；
// warn=quota_ratio∈[90,100)；quotaExhausted=quota_ratio>=100；
// expired=已到期（exp<now）且仍有 live 连接。前端 live 信号用列表自带的
// live_nodes（后端 userLiveNodes 与待办 expiredLiveUsers 同出 Hub.UserLiveParts）。
// exhausted 是两个 P0 待办（流量耗尽 + 已到期仍有连接）共同的深链落点，故取两者的并集。
function userBucket(u) {
  const exp = userExpiryTs(u)
  const nowSec = Math.floor(Date.now() / 1000)
  const eligible = u.role !== 'admin' && u.enabled !== false
  const ratio = Number(u.quota_ratio) || 0
  const quotaExhausted = eligible && ratio >= 100
  const expired = eligible && exp > 0 && exp < nowSec && asArray(u.live_nodes).length > 0
  return {
    online: !!u.enabled && asArray(u.live_nodes).length > 0,
    expiring: eligible && exp > 0 && exp >= nowSec && exp - nowSec <= 7 * 86400,
    warn: eligible && ratio >= 90 && ratio < 100,
    quotaExhausted,
    expired,
    exhausted: quotaExhausted || expired,
    disabled: u.enabled === false,
  }
}

export default function Users() {
  const toast = useToast()
  const dialog = useDialog()
  const { panelUrl } = useUser() || {}
  const [list, setList] = useState(() => asArray(peekList('users')))
  const [pkgs, setPkgs] = useState(() => asArray(peekList('packages')))
  const [ready, setReady] = useState(() => peekList('users') !== undefined)
  const [pollErr, setPollErr] = useState('')
  const ops = useRef(createOpLock())
  const trafficSeq = useRef(0)
  const previewSeq = useRef(0)
  const [f, setF] = useState(emptyForm)
  const [busy, setBusy] = useState(false)
  const [formOpen, setFormOpen] = useState(false)
  const [editUser, setEditUser] = useState(null)
  const [subUser, setSubUser] = useState(null)
  const [previewUser, setPreviewUser] = useState(null)
  const [previewData, setPreviewData] = useState(null)
  const [previewErr, setPreviewErr] = useState('')
  const [previewLoading, setPreviewLoading] = useState(false)
  const [trafficUser, setTrafficUser] = useState(null)
  const [trafficDetail, setTrafficDetail] = useState(null)
  const [usedEdit, setUsedEdit] = useState(null)
  const [usedBusy, setUsedBusy] = useState(false)
  const [searchParams] = useSearchParams()
  const location = useLocation()
  const [q, setQ] = useState(() => searchParams.get('q') || '')
  const [detailId, setDetailId] = useState(null)
  const [sortMode, setSortMode] = useState('expiry')
  const [batchPkg, setBatchPkg] = useState('')
  const [auditRows, setAuditRows] = useState(null)
  const [pkgFilter, setPkgFilter] = useState('')
  const [statusFilter, setStatusFilter] = useState(() => {
    // 值班台待办直达：/users?filter=exhausted|expiring|warn 预置状态筛选
    const f = searchParams.get('filter') || ''
    return ['online', 'expiring', 'warn', 'exhausted', 'disabled'].includes(f) ? f : ''
  })
  // FE-03：已停留在本页时再跳带参链接也要生效。只在参数值相对上次所见发生变化时同步，
  // 且参数缺席（null）时不覆盖用户在本页的手动筛选/搜索。
  const qParamSeen = useRef(searchParams.get('q'))
  const filterParamSeen = useRef(searchParams.get('filter'))
  useEffect(() => {
    const qv = searchParams.get('q')
    if (qv !== qParamSeen.current) {
      qParamSeen.current = qv
      if (qv != null) setQ(qv)
    }
    const fv = searchParams.get('filter')
    if (fv !== filterParamSeen.current) {
      filterParamSeen.current = fv
      if (fv != null) setStatusFilter(['online', 'expiring', 'warn', 'exhausted', 'disabled'].includes(fv) ? fv : '')
    }
  }, [searchParams])
  const [bulkOpen, setBulkOpen] = useState(false)
  const [bulkText, setBulkText] = useState('')
  const [bulkBusy, setBulkBusy] = useState(false)
  const [bulkPkg, setBulkPkg] = useState('')
  const [bulkDuration, setBulkDuration] = useState('3')
  const [bulkExpires, setBulkExpires] = useState('')
  const [ruleUser, setRuleUser] = useState(null)
  const [denyUser, setDenyUser] = useState(null)
  const [ipUser, setIpUser] = useState(null)
  const [selected, setSelected] = useState(() => new Set())
  const [batchBusy, setBatchBusy] = useState(false)
  const [loadErr, setLoadErr] = useState('')
  const [bulkResult, setBulkResult] = useState('')
  const listSeq = useRef(0)
  const loadRef = useRef(() => {})
  const order = useCardOrder('users', () => loadRef.current())

  const load = async () => {
    const seq = ++listSeq.current
    const started = order.generation()
    try {
      const g = cacheGen()
      const [a, b] = await Promise.all([api.get('/users'), api.get('/packages')])
      if (seq !== listSeq.current) return
      setList(prev => putList('users', order.applyIncoming(prev, asArray(a.users), started), g))
      setPkgs(putList('packages', asArray(b.packages), g))
      setLoadErr('')
      setReady(true)
    } catch (e) {
      if (seq !== listSeq.current) return
      setLoadErr(e.message || '加载失败')
      toast(e.message, 'error')
      setReady(true)
    }
  }
  loadRef.current = load
  useEffect(() => {
    load()
    return startPoll(async (signal) => {
      const seq = ++listSeq.current
      const started = order.generation()
      const g = cacheGen()
      try {
        const a = await api.get('/users', signal)
        if (seq !== listSeq.current) return
        setList(prev => putList('users', order.applyIncoming(prev, asArray(a.users), started), g))
        setPollErr('')
      } catch (e) {
        if (isAbort(e)) return
        setPollErr('实时刷新失败，显示的是上次成功数据')
        throw e
      }
    }, 5000, { immediate: false })
  }, [])

  const closeForm = () => {
    setFormOpen(false)
    setEditUser(null)
    setF({ ...emptyForm, package_id: f.package_id, duration: '3', days: '', expires: '' })
  }

  const openCreate = () => {
    setEditUser(null)
    setF({ ...emptyForm, package_id: f.package_id, duration: '3', days: '', expires: '' })
    setFormOpen(true)
  }

  const openEdit = (u) => {
    const speed = speedFormFromKbps(u.speed_limit)
    setEditUser(u)
    setF({
      username: u.username || '',
      password: '',
      remark: u.remark || '',
      package_id: u.package_id || '',
      duration: '3',
      days: '',
      expires: ymd(u.expires_at),
      traffic_gb: gbFromBytes(u.traffic_limit),
      enabled: u.enabled !== false,
      traffic_reset_day: u.traffic_reset_day || 0,
      speed_value: speed.value,
      speed_unit: speed.unit,
    })
    setFormOpen(true)
  }

  const expiryBase = () => {
    const today = shanghaiToday()
    return f.expires && f.expires >= today ? f.expires : today
  }

  const bumpExpiry = (days) => {
    const [y, m, d] = expiryBase().split('-').map(Number)
    const next = new Date(Date.UTC(y, m - 1, d + days))
    const z = n => String(n).padStart(2, '0')
    setF({ ...f, expires: `${next.getUTCFullYear()}-${z(next.getUTCMonth() + 1)}-${z(next.getUTCDate())}` })
  }

  const bumpMonths = (months) => {
    setF({ ...f, expires: addCalendarMonths(expiryBase(), months) })
  }

  const save = async (e) => {
    e.preventDefault()
    const username = f.username.trim()
    if (!username) {
      toast('用户名不能为空', 'error')
      return
    }
    const pwTyped = f.password.trim()
    if (pwTyped && pwTyped.length < 6) {
      toast('密码至少 6 位', 'error')
      return
    }
    if (!editUser && f.duration === 'custom' && f.expires && f.expires < shanghaiToday()) {
      toast('到期日不能早于今天', 'error')
      return
    }
    if (editUser) {
      if (editUser.enabled !== false && f.enabled === false) {
        if (!(await dialog.confirm({
          title: '停用用户',
          message: `将停用 ${editUser.username}，该用户立刻无法登录，订阅节点会从客户端消失。`,
          danger: true,
          okText: '停用',
        }))) return
      }
      const prev = Number(editUser.package_id || 0)
      const next = Number(f.package_id || 0)
      if (prev && next && prev !== next) {
        const from = editUser.package_name || '当前套餐'
        const to = pkgs.find(p => Number(p.id) === next)?.name || '新套餐'
        if (!(await dialog.confirm({ title: '更换套餐', message: `将从「${from}」换到「${to}」，已用流量会清零。` }))) return
      }
      const speedKbps = kbpsFromForm(f.speed_value, f.speed_unit)
      if (!Number.isFinite(speedKbps)) {
        toast('限速无效', 'error')
        return
      }
    }
    setBusy(true)
    try {
      if (editUser) {
        const speedKbps = kbpsFromForm(f.speed_value, f.speed_unit)
        const body = {
          username,
          remark: f.remark,
          enabled: f.enabled !== false,
          expires_at: ymdToUnix(f.expires),
          traffic_limit: bytesFromGB(f.traffic_gb),
          traffic_reset_day: Number(f.traffic_reset_day) || 0,
          speed_limit: speedKbps,
        }
        if (!f.package_id) body.unbind_package = true
        else body.package_id = Number(f.package_id)
        if (pwTyped) body.password = pwTyped
        const saved = await api.put(`/users/${editUser.id}`, body)
        if (pwTyped) {
          const pkgName = pkgs.find(p => Number(p.id) === Number(f.package_id))?.name || ''
          const fresh = saved?.user || {}
          const card = formatUserCard({
            ...editUser,
            ...fresh,
            username,
            remark: f.remark,
            package_name: fresh.package_name || pkgName,
            password: fresh.password || pwTyped,
            enabled: f.enabled !== false,
            speed_limit: fresh.speed_limit ?? kbpsFromForm(f.speed_value, f.speed_unit),
          }, pkgs, panelBase(panelUrl))
          try {
            await copyText(card)
            toast('已保存，名片已复制。订阅链接已更换。')
          } catch {
            toast('已保存。浏览器不允许自动复制，请复制密码后再关闭。', 'error')
            setBusy(false)
            load()
            return
          }
        } else toast('已保存')
      } else {
        const body = { username, remark: f.remark }
        if (f.duration === 'custom') body.expires_at = f.expires ? ymdToUnix(f.expires) : 0
        else body.months = Number(f.duration)
        if (f.password) body.password = f.password
        if (f.package_id) body.package_id = Number(f.package_id)
        const d = await api.post('/users', body)
        const pw = d.password || f.password
        const created = d.user ? { ...d.user, password: pw || d.user.password || '' } : null
        if (created) {
          try {
            await copyText(formatUserCard(created, pkgs, panelBase(panelUrl)))
            toast('已创建，名片已复制。')
          } catch { toast(pw ? `已创建，密码 ${pw}` : '已创建') }
        } else if (pw) {
          try { await copyText(pw); toast('已创建，密码已复制') } catch { toast(`已创建，密码 ${pw}`) }
        } else toast('已创建')
        if (!body.package_id) toast('未绑定套餐，订阅里不会有节点', 'error')
        else if (d.user) setSubUser(d.user)
      }
      closeForm()
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const act = async (key, fn) => {
    await ops.current.run(key, async () => {
      try { await fn(); await load() } catch (e) { toast(e.message, 'error') }
    })
  }

  const toggleEnabled = async (u) => {
    const next = !u.enabled
    if (!next) {
      if (!(await dialog.confirm({
        title: '停用用户',
        message: `将停用 ${u.username}，该用户立刻无法登录，订阅节点会从客户端消失。`,
        danger: true,
        okText: '停用',
      }))) return
    }
    await act(`tog-${u.id}`, () => api.put(`/users/${u.id}`, { enabled: next }))
  }

  const resetTraffic = async () => {
    if (!editUser) return
    if (!(await dialog.confirm({ title: '清零流量', message: `将清空 ${editUser.username} 已用流量。` }))) return
    try {
      await api.post(`/users/${editUser.id}/reset-traffic`)
      toast('已清零流量')
      const fresh = (await api.get('/users')).users?.find(x => x.id === editUser.id)
      if (fresh) setEditUser(fresh)
      load()
    } catch (e) { toast(e.message, 'error') }
  }

  const remove = async (u) => {
    if (!(await dialog.confirm({ title: '删除用户', message: `将删除 ${u.username} 及其订阅。`, danger: true }))) return
    await act(`del-${u.id}`, () => api.del(`/users/${u.id}`))
  }

  const closeTraffic = () => {
    trafficSeq.current += 1
    setTrafficUser(null)
    setTrafficDetail(null)
    setUsedEdit(null)
    setUsedBusy(false)
  }

  const openTraffic = async (u) => {
    const seq = ++trafficSeq.current
    setTrafficUser(u)
    setTrafficDetail(null)
    setUsedEdit(null)
    try {
      const d = await api.get(`/users/${u.id}/traffic?days=14`)
      if (seq !== trafficSeq.current) return
      setTrafficDetail(d)
    } catch (e) {
      if (seq !== trafficSeq.current) return
      toast(e.message, 'error')
    }
  }

  const switchUsedUnit = (unit) => {
    setUsedEdit(prev => {
      if (!prev || prev.unit === unit) return prev
      const bytes = bytesFromUsed(prev.value, prev.unit)
      if (bytes == null) return { ...prev, unit }
      const div = unit === 'G' ? 1024 ** 3 : 1024 ** 2
      const n = bytes / div
      const rounded = unit === 'G' ? Math.round(n * 1000) / 1000 : Math.round(n * 100) / 100
      return { value: String(rounded), unit }
    })
  }

  const saveUsed = async (e) => {
    e.preventDefault()
    if (!trafficUser || !usedEdit || usedBusy) return
    const original = billedBytes(trafficUser)
    const draft = usedDraft(original)
    const unchanged = usedEdit.value === draft.value && usedEdit.unit === draft.unit
    const bytes = unchanged ? original : bytesFromUsed(usedEdit.value, usedEdit.unit)
    if (bytes == null) {
      toast('请填写有效的已用流量', 'error')
      return
    }
    if (bytes === original) {
      setUsedEdit(null)
      return
    }
    const cap = trafficUser.traffic_cap || trafficCap(trafficUser, pkgs)
    let message = `将把 ${trafficUser.username} 的已用流量改为 ${fmtBytes(bytes)}。订阅页会显示这个数。`
    if (cap > 0 && bytes >= cap) message += '已达到额度，节点会从订阅摘掉。'
    if (!(await dialog.confirm({
      title: '修改已用流量',
      message,
      okText: '修改',
      danger: cap > 0 && bytes >= cap,
    }))) return
    setUsedBusy(true)
    try {
      const d = await api.post(`/users/${trafficUser.id}/used-traffic`, { bytes })
      const fresh = d.user
      if (fresh) {
        setTrafficUser(prev => (prev && prev.id === fresh.id ? { ...prev, ...fresh } : prev))
        setList(prev => prev.map(x => (x.id === fresh.id ? { ...x, ...fresh } : x)))
        if (editUser?.id === fresh.id) setEditUser(prev => (prev ? { ...prev, ...fresh } : prev))
      }
      setTrafficDetail(prev => (prev ? {
        ...prev,
        billed_bytes: fresh?.billed_bytes ?? bytes,
        used_up: fresh?.used_up ?? 0,
        used_down: fresh?.used_down ?? bytes,
      } : prev))
      setUsedEdit(null)
      toast('已用流量已修改')
      load()
    } catch (err) {
      toast(err.message, 'error')
    } finally {
      setUsedBusy(false)
    }
  }

  const copySub = async (u) => {
    if (!u.sub_token) { toast('暂无订阅令牌', 'error'); return }
    try {
      await copyText(`${window.location.origin}/api/sub/${u.sub_token}`)
      toast('订阅链接已复制')
    } catch {
      toast('复制失败', 'error')
    }
  }
  const copyCard = async (u) => {
    try {
      const d = await api.get(`/users/${u.id}/card`)
      const base = panelBase(d.panel_url || panelUrl)
      let view = { ...u, ...(d.user || {}), password: d.password || '' }
      if (!view.password) {
        const typed = await dialog.prompt({
          title: '补记密码',
          message: `${u.username} 没有保存密码。填现在正在用的密码，通过后写入名片。不换订阅，也不踢下线。`,
          okText: '保存并复制',
          inputType: 'password',
        })
        if (typed == null) return
        const saved = await api.post(`/users/${u.id}/remember-password`, { password: String(typed).trim() })
        view = { ...view, password: saved.password || String(typed).trim(), sub_token: saved.sub_token || view.sub_token }
      }
      await copyText(formatUserCard(view, pkgs, base))
      toast('已复制名片')
    } catch (e) {
      toast(e.message || '浏览器不允许自动复制', 'error')
    }
  }

  const resetPassword = async (u) => {
    if (!(await dialog.confirm({ title: '重置密码', message: '会生成新密码，旧密码和其它登录立刻失效。', danger: true }))) return
    try {
      const d = await api.post(`/users/${u.id}/password`, { password: '' })
      const next = { ...u, password: d.password || '', sub_token: d.sub_token || u.sub_token }
      setList(cur => cur.map(x => x.id === u.id ? { ...x, sub_token: next.sub_token } : x))
      try {
        await copyText(formatUserCard(next, pkgs, panelBase(panelUrl)))
        toast('已重置并复制名片。订阅链接已更换。')
      } catch {
        toast('已重置。浏览器不允许自动复制，请再点一次「复制名片」。', 'error')
      }
      load()
    } catch (e) { toast(e.message, 'error') }
  }

  const rotate = async (u) => {
    if (!(await dialog.confirm({ title: '重置订阅令牌', message: '旧订阅链接立刻失效。' }))) return
    try {
      const d = await api.post(`/users/${u.id}/rotate-sub`)
      load()
      const next = { ...u, sub_token: d.sub_token }
      setSubUser(next)
      toast('订阅令牌已更换')
    } catch (e) { toast(e.message, 'error') }
  }

  const kickUser = async (u) => {
    const nodes = asArray(u.live_nodes).map(n => n.inbound_name || n.server_name).filter(Boolean)
    const where = nodes.length ? `当前在 ${nodes.join('、')}。` : '断开这个用户现在的连接。'
    if (!(await dialog.confirm({
      title: '踢下线',
      message: `${where}用户可以立刻重连。旧 Agent 需先升级。`,
    }))) return
    await act(`kick-${u.id}`, async () => {
      const d = await api.post(`/users/${u.id}/kick`, {})
      const fail = asArray(d.results).filter(x => !x.ok)
      if (fail.length && !d.ok) toast(fail[0]?.error || '踢下线失败', 'error')
      else if (fail.length) toast(`部分实例失败：${fail.map(x => x.server_name || x.error).join('、')}`, 'error')
      else toast('已踢下线')
    })
  }

  const toggleSelect = (id) => {
    setSelected(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const batchAct = async (action, extra = {}) => {
    const ids = [...selected]
    if (!ids.length) return
    const titles = {
      extend: { title: '批量续期', message: `给当前筛选内已选 ${ids.length} 个用户续期 30 天。` },
      reset_traffic: { title: '批量清零流量', message: `清空当前筛选内已选 ${ids.length} 个用户的已用流量。` },
      enable: { title: '批量启用', message: `启用当前筛选内已选 ${ids.length} 个用户。` },
      disable: { title: '批量停用', message: `停用当前筛选内已选 ${ids.length} 个用户，他们立刻无法登录。`, danger: true, okText: '停用' },
    }
    const conf = titles[action]
    if (conf && !(await dialog.confirm(conf))) return
    setBatchBusy(true)
    try {
      const d = await api.post('/users/batch', { ids, action, ...extra })
      toast(`完成 ${d.ok}/${d.total}`)
      setSelected(new Set())
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBatchBusy(false) }
  }

  const closePreview = () => {
    previewSeq.current += 1
    setPreviewUser(null)
    setPreviewLoading(false)
  }

  // FE-05：预览请求带序号守卫，快速连点 A、B 时 A 的迟到响应不得覆盖 B（同 openTraffic 的 trafficSeq 写法）。
  const openPreview = async (u) => {
    const seq = ++previewSeq.current
    setPreviewUser(u)
    setPreviewData(null)
    setPreviewErr('')
    setPreviewLoading(true)
    try {
      const d = await api.get(`/users/${u.id}/nodes`)
      if (seq !== previewSeq.current) return
      setPreviewData(d)
    } catch (e) {
      if (seq !== previewSeq.current) return
      setPreviewErr(e.message || '加载失败')
    } finally {
      if (seq === previewSeq.current) setPreviewLoading(false)
    }
  }

  const rows = useMemo(() => {
    const needle = q.trim().toLowerCase()
    const now = Date.now()
    return list.filter(u => {
      if (u.role === 'admin') return false
      if (pkgFilter === 'none' && u.package_id) return false
      if (pkgFilter && pkgFilter !== 'none' && String(u.package_id) !== pkgFilter) return false
      if (statusFilter) {
        const b = userBucket(u)
        if (statusFilter === 'online' && !b.online) return false
        if (statusFilter === 'expiring' && !b.expiring) return false
        if (statusFilter === 'warn' && !b.warn) return false
        if (statusFilter === 'exhausted' && !b.exhausted) return false
        if (statusFilter === 'disabled' && !b.disabled) return false
      }
      if (!needle) return true
      const hay = [u.username, u.remark, u.package_name]
      return hay.some(x => String(x || '').toLowerCase().includes(needle))
    })
  }, [list, q, pkgFilter, statusFilter])

  // FE-06：已选集合恒为当前筛选结果（rows）的子集——筛选变化后不在结果内的选择自动剔除，
  // 保证批量操作对象恒等于当前所见；全选即全选当前筛选结果。
  useEffect(() => {
    setSelected(prev => {
      if (!prev.size) return prev
      const visible = new Set(rows.map(u => u.id))
      let changed = false
      const next = new Set()
      for (const id of prev) {
        if (visible.has(id)) next.add(id)
        else changed = true
      }
      return changed ? next : prev
    })
  }, [rows])

  const customers = useMemo(() => list.filter(u => u.role !== 'admin'), [list])
  const counts = useMemo(() => {
    const c = { all: customers.length, online: 0, expiring: 0, warn: 0, exhausted: 0, disabled: 0 }
    for (const u of customers) { const b = userBucket(u); for (const k of Object.keys(c)) if (k !== 'all' && b[k]) c[k] += 1 }
    return c
  }, [customers])
  const sortedRows = useMemo(() => {
    if (sortMode === 'manual') return rows
    const expOf = u => userExpiryTs(u) || Infinity
    if (sortMode === 'usage') {
      // 用量优先：quota_ratio 降序，同值按到期升序
      return [...rows].sort((a, b) => ((Number(b.quota_ratio) || 0) - (Number(a.quota_ratio) || 0)) || (expOf(a) - expOf(b)))
    }
    // 到期临近（默认，蓝图口径）：已到期置顶 → 7 天内到期 → 用量 quota_ratio≥90 → 其余按到期升序（无到期垫底）；同档内按到期升序
    const nowSec = Date.now() / 1000
    const bucket = (u) => {
      const exp = userExpiryTs(u)
      if (exp > 0 && exp < nowSec) return 0
      if (exp > 0 && exp - nowSec <= 7 * 86400) return 1
      if ((Number(u.quota_ratio) || 0) >= 90) return 2
      return 3
    }
    return [...rows].sort((a, b) => (bucket(a) - bucket(b)) || (expOf(a) - expOf(b)))
  }, [rows, sortMode])
  // v0.4.6 起用户页不分页：筛选结果一页全部渲染，往下拉即可（80 量级直接全渲染）。
  const pageRows = sortedRows
  const detailUser = detailId != null ? list.find(u => u.id === detailId) : null
  const openDetail = (u) => {
    setDetailId(u.id)
    if (auditRows === null) {
      api.get('/audit').then(d => setAuditRows(asArray(d.audit))).catch(() => setAuditRows([]))
    }
  }
  // ⌘K 直达：/users?open=<id> 打开该用户详情抽屉。FE-04：已处理标记用 location.key+open 组合——
  // 同一次导航只触发一次，轮询刷新 list（location.key 不变）不会把已关闭的抽屉反复弹开；
  // 关闭抽屉后再次点同一用户的直达链接会产生新的 location.key，可再次打开。
  const openParamHandled = useRef(null)
  useEffect(() => {
    const openId = searchParams.get('open')
    if (!openId) return
    const mark = `${location.key}:${openId}`
    if (openParamHandled.current === mark) return
    const u = list.find(x => String(x.id) === String(openId))
    if (!u) return
    openParamHandled.current = mark
    openDetail(u)
  }, [searchParams, list, location.key])
  const batchPackage = async () => {
    const ids = [...selected]
    if (!ids.length || !batchPkg) return
    const pkg = pkgs.find(x => String(x.id) === String(batchPkg))
    if (!(await dialog.confirm({ title: '批量换套餐', message: `把当前筛选内已选 ${ids.length} 个用户换到套餐「${pkg?.name || batchPkg}」。节点与额度随套餐变化。` }))) return
    setBatchBusy(true)
    let ok = 0
    for (const id of ids) {
      try { await api.put(`/users/${id}`, { package_id: Number(batchPkg) }); ok += 1 } catch {}
    }
    setBatchBusy(false)
    toast(ok === ids.length ? `已换套餐 ${ok}/${ids.length}` : `换套餐完成 ${ok}/${ids.length}，失败的请逐个检查`, ok === ids.length ? 'ok' : 'error')
    setSelected(new Set())
    load()
  }
  const hasCustomers = list.some(u => u.role !== 'admin')
  const editing = !!editUser
  const selectedPkg = pkgs.find(p => Number(p.id) === Number(f.package_id))
  const selectedN = selected.size
  const allVisibleSelected = rows.length > 0 && rows.every(u => selected.has(u.id))

  return (
    <div className={selectedN > 0 ? 'pb-48 sm:pb-12' : undefined}>
      <PageHead
        title="用户"
        actions={
          <div className="flex gap-2">
            <button type="button" className="btn-ghost" onClick={() => setBulkOpen(true)}>批量开户</button>
            <button type="button" className="btn-primary" onClick={openCreate}>
              <Icon name="plus" size={15} /> 新建用户
            </button>
          </div>
        }
      />
      {pollErr ? <div className="alert-row is-warn mb-4">{pollErr}</div> : null}
      <div className="flex flex-col sm:flex-row gap-2 mb-3">
        <SearchInput value={q} onChange={e => setQ(e.target.value)} placeholder="搜索用户名 / 备注 / 套餐" />
        <select className="input-field toolbar-select" value={pkgFilter} onChange={e => setPkgFilter(e.target.value)}>
          <option value="">全部套餐</option>
          <option value="none">未绑定</option>
          {pkgs.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
        </select>
        <FilterTabs
          value={statusFilter}
          onChange={setStatusFilter}
          items={[['','全部',counts.all],['online','在线',counts.online],['expiring','即将到期',counts.expiring],['warn','将满',counts.warn],['exhausted','耗尽/到期',counts.exhausted],['disabled','停用',counts.disabled]]}
        />
        <FilterTabs
          value={sortMode}
          onChange={setSortMode}
          items={[['expiry','到期临近'],['manual','手动排序'],['usage','用量优先']]}
        />
      </div>
      {rows.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2 mb-3">
          <button
            type="button"
            className="row-act"
            onClick={() => {
              if (allVisibleSelected) setSelected(new Set())
              else setSelected(new Set(rows.map(u => u.id)))
            }}
          >
            {allVisibleSelected ? '取消全选' : '全选当前筛选'}
          </button>
          <span className="text-[12px] text-ink-mut">共 {rows.length} 个用户（当前筛选全部）{selectedN ? `，已选 ${selectedN} 个（均为当前筛选内）` : ''}</span>
        </div>
      ) : null}

      {!ready ? (
        <div className="card overflow-hidden"><SkeletonRows /></div>
      ) : loadErr && list.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="用户加载失败" hint={loadErr} action={
            <button type="button" className="btn-primary" onClick={load}>重试</button>
          } />
        </div>
      ) : !hasCustomers ? (
        <div className="card overflow-hidden">
          <Empty title="暂无用户" hint="先建套餐并勾选节点，再开账号。" action={
            <button type="button" className="btn-primary" onClick={openCreate}><Icon name="plus" size={15} /> 新建用户</button>
          } />
        </div>
      ) : rows.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="没有匹配的用户" hint="换个关键词或套餐筛选。" />
        </div>
      ) : (
        <SortableGrid
          items={pageRows}
          className="user-card-grid"
          onPreview={(next) => {
            order.hold()
            setList(prev => putList('users', spliceById(prev, next), cacheGen()))
          }}
          onCommit={(next) => order.commit(next)}
          renderItem={(u, drag) => {
            const cap = u.traffic_cap || trafficCap(u, pkgs)
            const used = billedBytes(u)
            const expTs = userExpiryTs(u)
            const expired = !!(expTs && expTs * 1000 < Date.now())
            const hint = wgHint(u)
            const liveCount = asArray(u.live_nodes).length
            const disabled = u.enabled === false
            const status = disabled ? '停用' : (liveCount ? '在线' : '离线')
            const statusTone = disabled ? 'gray' : (liveCount ? 'ok' : 'gray')
            const pct = cap > 0 ? Math.min(100, Math.round((used / cap) * 100)) : 0
            const ringTone = disabled ? 'gray' : pct > 90 ? 'bad' : pct >= 70 ? 'warn' : 'ok'
            const avTone = disabled ? pillTones.gray : expired ? pillTones.bad : liveCount ? pillTones.ok : pillTones.gray
            const pkg = pkgs.find(x => Number(x.id) === Number(u.package_id))
            const nodeCount = pkg ? asArray(pkg.inbound_ids).length : 0
            const ep = expiryPill(u)
            const soon = soonExpiring(u)
            const active = lastActiveText(u)
            const deny = denyBadgeText(u)
            const isSel = selected.has(u.id)
            const subBits = [
              u.created_at ? `开通 ${fmtDateShort(u.created_at)}` : '',
              u.remark ? `备注：${u.remark}` : '',
            ].filter(Boolean).join(' · ')
            // 精修 v2 卡派生：到期倒计时大数字/胶囊、状态色、顶部 accent、头像渐变
            const expDays = expTs ? Math.ceil((expTs * 1000 - Date.now()) / 86400000) : null
            const cdBig = expDays === null ? '∞' : expDays < 0 ? `${-expDays}` : `${expDays}`
            const cdSmall = expDays === null ? '不限期' : expDays < 0 ? `天前到期 · ${fmtDateShort(expTs)}` : expDays === 0 ? `今天到期 · ${fmtDateShort(expTs)}` : `天后 · ${fmtDateShort(expTs)}`
            const cdPillText = ep.tone === 'ok' ? '充裕' : ep.tone === 'warn' ? '注意续费' : ep.tone === 'bad' ? (expDays !== null && expDays < 0 ? '已到期' : '即将到期') : '不限期'
            const stColor = status === '在线' && !disabled ? '#2F7D4F' : '#6E747C'
            const accColor = disabled ? '#C6CAD0' : (expired || pct >= 90) ? '#DE8A80' : (pct >= 70 || soon) ? '#D9B36A' : '#57B87E'
            const avGrad = disabled ? AV_GRADS[2] : AV_GRADS[Math.abs(Number(u.id) || 0) % AV_GRADS.length]
            return (
              <article
                key={u.id}
                className="card uc-card"
                style={{
                  '--acc': accColor,
                  background: disabled ? '#FAFAFB' : undefined,
                  ...(isSel ? { borderColor: '#F0853A', boxShadow: '0 0 0 3px rgba(249,115,22,.20), 0 14px 30px -12px rgba(234,88,12,.28)' } : null),
                  ...(drag.dragging ? { opacity: 0.6 } : null),
                }}
                {...drag.itemProps}
              >
                <div className="uc-head">
                  <button
                    type="button"
                    className={`node-check ${isSel ? 'is-on' : ''}`}
                    style={{ flex: 'none' }}
                    aria-pressed={isSel}
                    aria-label={isSel ? '取消选择' : '选择'}
                    onClick={() => toggleSelect(u.id)}
                  >
                    {isSel ? '✓' : ''}
                  </button>
                  <span className="uc-avatar" style={{ background: avGrad }} aria-hidden="true">
                    {avatarInitial(u) || <FoxMark plain size={26} />}
                  </span>
                  <div className="min-w-0" style={{ flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                      <button type="button" className="uc-name" title={`${u.username}（查看详情）`} onClick={() => openDetail(u)}>{u.username}</button>
                      {u.tg_bound ? <TGMark /> : null}
                    </div>
                    {subBits ? <div className="uc-sub" title={subBits}>{subBits}</div> : null}
                  </div>
                  <span className="uc-status" style={{ '--stc': stColor }}>
                    <span className={`uc-dot${status === '在线' ? ' is-live' : ''}`} />
                    {status}
                  </span>
                </div>
                <div className="uc-pkg">
                  <span className="uc-pkg-ic"><Icon name="package" size={15} /></span>
                  <b title={u.package_name || '未绑定套餐'}>{u.package_name || '未绑定套餐'}</b>
                  {pkg ? <span className="uc-pkg-tag">{cycleTag(pkg)}</span> : null}
                </div>
                {(u.traffic_cap > 0 && used >= u.traffic_cap) || u.quota_ratio >= 80 || u.speed_limit > 0 || u.sub_rule_preset || deny || (Array.isArray(u.allow_ips) && u.allow_ips.length) ? (
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: 5, marginTop: 10 }}>
                    {u.traffic_cap > 0 && used >= u.traffic_cap ? <Badge tone="danger">超量</Badge> : u.quota_ratio >= 80 && u.quota_ratio < 100 ? <Badge tone="warn">{u.quota_ratio}%</Badge> : null}
                    {u.speed_limit > 0 ? <Badge tone="muted">{formatSpeedLimit(u.speed_limit)}</Badge> : null}
                    {u.sub_rule_preset ? <Badge tone="muted">独立规则</Badge> : null}
                    {deny ? <Badge tone="muted">{deny}</Badge> : null}
                    {Array.isArray(u.allow_ips) && u.allow_ips.length ? <Badge tone="muted">IP 白名单</Badge> : null}
                  </div>
                ) : null}
                <UserDataPanel used={used} cap={cap} pct={pct} disabled={disabled} daily={daily7Of(u)} />
                {hint ? <div className="truncate" style={{ fontSize: 'var(--fs-label)', color: 'var(--color-warn)', marginTop: 10 }} title={hint}>{hint}</div> : null}
                <div className="uc-rows">
                  <div className="uc-row">
                    <span className="uc-ric" style={{ background: '#EDF4EE', color: '#3D8B5F' }}><Icon name="nodes" size={17} /></span>
                    <span className="uc-rl">可用节点</span>
                    <span className="uc-rv2">
                      {pkg ? <><DotMatrix count={nodeCount} /><b>{nodeCount} 个</b></> : <b>暂无</b>}
                    </span>
                  </div>
                  <div className="uc-row">
                    <span className="uc-ric" style={{ background: '#FAF3E3', color: '#A8741C' }}><Icon name="clock" size={17} /></span>
                    <span className="uc-rl">到期</span>
                    <span className="uc-rv2">
                      <Countdown big={cdBig} small={cdSmall} tone={ep.tone} pillText={cdPillText} />
                    </span>
                  </div>
                  <div className="uc-row">
                    <span className="uc-ric" style={{ background: '#F0EDF5', color: '#7A6BA8' }}><Icon name="bolt" size={17} /></span>
                    <span className="uc-rl">最近活跃</span>
                    <span className="uc-rv2"><span className="uc-rtag">{active || '暂无记录'}</span></span>
                  </div>
                </div>
                <div className="uc-foot">
                  <button type="button" className="uc-f-main" onClick={() => openDetail(u)}>详情</button>
                  <button type="button" className="uc-f-sec" onClick={() => setSubUser(u)}>订阅</button>
                  <button type="button" className="uc-f-ic" title="复制订阅链接" aria-label="复制订阅链接" onClick={() => copySub(u)}>
                    <Icon name="copy" size={17} />
                  </button>
                  <span className="uc-f-ic uc-f-menu">
                    <MoreMenu iconOnly label="更多" items={[
                      { label: '编辑', onSelect: () => openEdit(u) },
                      { label: '复制名片', onSelect: () => copyCard(u) },
                      ...(liveCount ? [{ label: '踢下线', onSelect: () => kickUser(u) }] : []),
                      { label: '分流规则', onSelect: () => setRuleUser(u) },
                      { label: '访问限制', onSelect: () => setDenyUser(u) },
                      { label: 'IP 白名单', onSelect: () => setIpUser(u) },
                      { label: '预览节点', onSelect: () => openPreview(u) },
                      { label: '重置密码', onSelect: () => resetPassword(u) },
                      { sep: true },
                      { label: '流量', onSelect: () => openTraffic(u) },
                      { sep: true },
                      { label: '删除', danger: true, onSelect: () => remove(u) },
                    ]} />
                  </span>
                  <DragHandle drag={drag} />
                </div>
              </article>
            )
          }}
        />
      )}
      {selectedN > 0 ? (
        <div className="batch-bar" role="region" aria-label="批量操作">
          <span className="text-[13px] font-medium">已选 {selectedN} 个（当前筛选内）</span>
          <button type="button" className="row-act" disabled={batchBusy} onClick={() => batchAct('extend', { days: 30 })}>批量续费 30 天</button>
          <button type="button" className="row-act" disabled={batchBusy} onClick={() => batchAct('reset_traffic')}>清零流量</button>
          <button type="button" className="row-act" disabled={batchBusy} onClick={() => batchAct('enable')}>启用</button>
          <button type="button" className="row-act" disabled={batchBusy} onClick={() => batchAct('disable')}>停用</button>
          <select className="input-field" style={{ width: 160 }} value={batchPkg} onChange={e => setBatchPkg(e.target.value)} aria-label="批量换套餐">
            <option value="">换套餐…</option>
            {pkgs.map(pk => <option key={pk.id} value={pk.id}>{pk.name}</option>)}
          </select>
          <button type="button" className="row-act" disabled={batchBusy || !batchPkg} onClick={batchPackage}>换套餐</button>
          <button type="button" className="row-act" disabled={batchBusy} onClick={() => setSelected(new Set())}>取消选择</button>
        </div>
      ) : null}
      {sortedRows.length > 0 ? (
        <div className="pager">
          <span>共 {sortedRows.length} 个用户 · 已全部显示，往下拉查看</span>
        </div>
      ) : null}
      <Drawer
        open={!!detailUser}
        title={detailUser ? detailUser.username : '用户详情'}
        subtitle={detailUser ? `${detailUser.package_name || '未绑定套餐'} · ${detailUser.enabled === false ? '停用' : asArray(detailUser.live_nodes).length ? '在线' : '离线'}` : ''}
        onClose={() => setDetailId(null)}
        footer={detailUser ? (
          <>
            <button type="button" className="btn-ghost" onClick={() => { setDetailId(null); openEdit(detailUser) }}>编辑</button>
            <button type="button" className="btn-primary" onClick={() => setSubUser(detailUser)}>订阅</button>
          </>
        ) : null}
      >
        {detailUser ? (
          <>
            <DrawerSection title="基本信息">
              <Kv k="用户名"><CopyText text={detailUser.username} onCopied={(m, k) => toast(m, k)} /></Kv>
              <Kv k="备注">{detailUser.remark || '暂无备注'}</Kv>
              <Kv k="套餐">{detailUser.package_name || '未绑定'}</Kv>
              <Kv k="到期" title={expiryInfo(detailUser).title}>{expiryInfo(detailUser).text}{userExpiryTs(detailUser) ? `（${fmtDateShort(userExpiryTs(detailUser))}）` : ''}</Kv>
              <Kv k="状态">{detailUser.enabled === false ? '停用' : asArray(detailUser.live_nodes).length ? `在线（${asArray(detailUser.live_nodes).map(n => n.inbound_name || n.server_name).filter(Boolean).join(' · ') || '连接中'}）` : '离线'}</Kv>
              <Kv k="实时速率">↑ {fmtBps(detailUser.net_up_bps || 0)} · ↓ {fmtBps(detailUser.net_down_bps || 0)}</Kv>
              <Kv k="限速">{detailUser.speed_limit ? formatSpeedLimit(detailUser.speed_limit) : '不限'}</Kv>
              <Kv k="流量重置日">{detailUser.traffic_reset_day ? `每月 ${detailUser.traffic_reset_day} 日` : '不按日清零'}</Kv>
              <Kv k="Telegram">{detailUser.tg_bound ? '已绑定' : '未绑定'}</Kv>
              <Kv k="IP 白名单">{asArray(detailUser.allow_ips).length ? asArray(detailUser.allow_ips).join('、') : '未设置'}</Kv>
              <Kv k="访问限制">{denyBadgeText(detailUser) || '未设置'}</Kv>
              <Kv k="分流规则">{presetLabel(detailUser.sub_rule_preset) || '跟随全局'}</Kv>
            </DrawerSection>
            <DrawerSection title="订阅信息">
              <Kv k="订阅令牌">{detailUser.sub_token ? <CopyText text={detailUser.sub_token} display={`${String(detailUser.sub_token).slice(0, 8)}…`} onCopied={(m, k) => toast(m, k)} /> : '暂无数据'}</Kv>
              <div className="flex flex-wrap gap-2 mt-2">
                <button type="button" className="row-act" onClick={() => setSubUser(detailUser)}>打开订阅</button>
                <button type="button" className="row-act" onClick={() => copyCard(detailUser)}>复制名片</button>
                <button type="button" className="row-act" onClick={() => openPreview(detailUser)}>预览节点</button>
                <button type="button" className="row-act" onClick={() => setRuleUser(detailUser)}>分流规则</button>
                <button type="button" className="row-act" onClick={() => setDenyUser(detailUser)}>访问限制</button>
                <button type="button" className="row-act" onClick={() => setIpUser(detailUser)}>IP 白名单</button>
              </div>
            </DrawerSection>
            <DrawerSection title="流量">
              <Meter value={billedBytes(detailUser)} max={detailUser.traffic_cap || trafficCap(detailUser, pkgs)} />
              <div className="flex flex-wrap gap-2 mt-2">
                <button type="button" className="row-act" onClick={() => openTraffic(detailUser)}>流量历史（14 天）</button>
                {asArray(detailUser.live_nodes).length ? <button type="button" className="row-act" onClick={() => kickUser(detailUser)}>踢下线</button> : null}
              </div>
            </DrawerSection>
            <DrawerSection title="操作记录">
              {auditRows === null ? <div className="text-[13px] text-ink-mut">加载中…</div> : (() => {
                const mine = auditRows.filter(a => String(a.detail || '').includes(detailUser.username)).slice(0, 10)
                if (!mine.length) return <div className="text-[13px] text-ink-mut">暂无与该用户相关的记录</div>
                return mine.map(a => (
                  <div key={a.id} className="kv-row"><span className="kv-k">{fmtDateShort(a.at)}</span><span className="kv-v">{a.action} {a.detail}</span></div>
                ))
              })()}
            </DrawerSection>
            <div className="danger-zone">
              <h3 className="drawer-section-title">危险区</h3>
              <p className="text-[13px] text-ink-mut mb-3">停用后该用户立即断网，订阅节点会从客户端消失。</p>
              <div className="flex flex-wrap gap-2">
                <button type="button" className="btn-danger" onClick={() => toggleEnabled(detailUser)}>{detailUser.enabled === false ? '启用用户' : '停用用户'}</button>
                <button type="button" className="btn-danger" onClick={async () => {
                  if (!(await dialog.confirm({ title: '清零流量', message: `将清空 ${detailUser.username} 已用流量。`, danger: true, okText: '清零' }))) return
                  await act(`rst-${detailUser.id}`, () => api.post(`/users/${detailUser.id}/reset-traffic`))
                }}>重置流量</button>
                <button type="button" className="btn-danger" onClick={() => resetPassword(detailUser)}>重置密码</button>
                <button type="button" className="btn-danger" onClick={() => { setDetailId(null); remove(detailUser) }}>删除用户</button>
              </div>
            </div>
          </>
        ) : null}
      </Drawer>
      <Modal open={formOpen} title={editing ? `编辑 ${editUser.username}` : '新建用户'} onClose={closeForm} size="lg" footer={
        <>
          <button type="button" className="btn-ghost" onClick={closeForm}>取消</button>
          <button type="submit" form="user-form" className="btn-primary" disabled={busy}>{busy ? '保存中…' : (editing ? '保存' : '创建')}</button>
        </>
      }>
        <form id="user-form" onSubmit={save} className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="用户名">
            <input className="input-field" placeholder="alice" value={f.username} onChange={e => setF({ ...f, username: e.target.value })} required autoFocus />
          </Field>
          <Field label="登录密码" hint={editing ? '留空不改；节点链接里的 UUID / 密钥不变' : '可留空随机'}>
            <div className="flex gap-2">
              <input className="input-field" placeholder={editing ? '不修改' : '随机'} value={f.password} onChange={e => setF({ ...f, password: e.target.value })} autoComplete="new-password" />
              <button type="button" className="btn-ghost shrink-0" onClick={() => setF({ ...f, password: randPassword() })}>随机</button>
            </div>
          </Field>
          <Field label="备注"><input className="input-field" placeholder="可选" value={f.remark} onChange={e => setF({ ...f, remark: e.target.value })} /></Field>
          <Field label="套餐" hint={packageFieldHint(editing, editUser, f, selectedPkg)}>
            <select className="input-field" value={f.package_id} onChange={e => setF({ ...f, package_id: e.target.value })}>
              <option value="">不绑定</option>
              {pkgs.map(p => {
                const n = (p.inbound_ids || []).length
                const tag = n ? `${n} 个节点` : ((p.server_ids || []).length ? `${p.server_ids.length} 台实例` : '未选节点')
                const reset = p.reset_mode === 'anniversary' ? ' / 按开通日' : ''
                return <option key={p.id} value={p.id}>{p.name} / {tag}{reset}</option>
              })}
            </select>
          </Field>
          {editing ? (
            <div>
              <Field label="到期" hint="留空表示不限期。按自然月，1月31日加1个月到2月最后一天。">
                <input className="input-field" type="date" value={f.expires} onChange={e => setF({ ...f, expires: e.target.value })} />
              </Field>
              <div className="flex flex-wrap gap-2 mt-1.5">
                <button type="button" className="row-act" onClick={() => bumpMonths(3)}>+3 个月</button>
                <button type="button" className="row-act" onClick={() => bumpMonths(6)}>+6 个月</button>
                <button type="button" className="row-act" onClick={() => bumpMonths(12)}>+1 年</button>
                <button type="button" className="row-act" onClick={() => bumpExpiry(30)}>+30 天</button>
              </div>
            </div>
          ) : (
            <DurationPicker
              duration={f.duration}
              expires={f.expires}
              onDuration={duration => setF({ ...f, duration, expires: duration === 'custom' && !f.expires ? shanghaiToday() : f.expires })}
              onExpires={expires => setF({ ...f, expires })}
            />
          )}
          {editing && (
            <Field label="流量上限 G" hint={f.traffic_gb === '' ? (selectedPkg?.traffic_bytes ? `留空跟随套餐 ${fmtBytes(selectedPkg.traffic_bytes)}` : '留空跟随套餐，0 为不限') : (Number(f.traffic_gb) === 0 ? '0 = 不限流量' : '覆盖套餐额度')}>
              <input className="input-field" type="number" min="0" step="0.1" placeholder="跟随套餐" value={f.traffic_gb} onChange={e => setF({ ...f, traffic_gb: e.target.value })} />
            </Field>
          )}
          {editing && (
            <SpeedField
              value={f.speed_value}
              unit={f.speed_unit}
              onChange={next => setF({ ...f, speed_value: next.value, speed_unit: next.unit })}
              hint={f.speed_value === '' || Number(f.speed_value) === 0 ? '0 或不填 = 不限。直连 Xray / AnyTLS 上下行同一上限；中转、Mieru、SK5 不节流' : '直连 Xray / AnyTLS 上下行同一上限；中转、Mieru、SK5 不节流'}
            />
          )}
          {editing && (
            <Field label="流量重置日" hint="1–31 每月这一天清零。0 表示不按日清零。已有用户要在这里改，新开户才会自动填写。">
              <input className="input-field" type="number" min="0" max="31" value={f.traffic_reset_day} onChange={e => setF({ ...f, traffic_reset_day: e.target.value })} />
            </Field>
          )}
          {editing && (
            <Field label="状态">
              <select className="input-field" value={f.enabled ? '1' : '0'} onChange={e => setF({ ...f, enabled: e.target.value === '1' })}>
                <option value="1">启用</option>
                <option value="0">停用</option>
              </select>
            </Field>
          )}
          {editing && (
            <div className="sm:col-span-2 px-3 py-2.5" style={{ background: 'var(--color-fill)' }}>
              <div className="flex items-center justify-between gap-3">
                <div className="min-w-0 flex-1">
                  <div className="text-[12px] text-ink-mut mb-1">已用流量{editUser.direction === 'twoway' || selectedPkg?.direction === 'twoway' ? '（双向）' : ''}</div>
                  <Meter value={billedBytes(editUser)} max={trafficCap({ ...editUser, traffic_limit: bytesFromGB(f.traffic_gb) ?? editUser.traffic_limit, package_id: f.package_id || editUser.package_id }, pkgs)} />
                </div>
                <button type="button" className="btn-danger shrink-0 h-8" onClick={resetTraffic}>清零</button>
              </div>
            </div>
          )}
        </form>
      </Modal>
      {ruleUser ? (
        <UserRulesModal
          user={ruleUser}
          onClose={() => setRuleUser(null)}
          onSaved={load}
        />
      ) : null}
      {denyUser ? (
        <UserDenyModal
          user={denyUser}
          onClose={() => setDenyUser(null)}
          onSaved={load}
        />
      ) : null}
      {ipUser ? (
        <UserAllowIPModal
          user={ipUser}
          onClose={() => setIpUser(null)}
          onSaved={load}
        />
      ) : null}
      <Modal open={!!subUser} title={subUser ? `${subUser.username} 的订阅` : '订阅'} onClose={() => setSubUser(null)} wide footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => subUser && rotate(subUser)}>重置令牌</button>
          <button type="button" className="btn-ghost" onClick={() => setSubUser(null)}>关闭</button>
        </>
      }>
        {subUser && <SubPanel token={subUser.sub_token} onCopied={(msg, kind) => toast(msg, kind)} />}
      </Modal>
      <Modal open={!!previewUser} title={previewUser ? `${previewUser.username} 会看到的节点` : '预览节点'} onClose={closePreview} size="lg" footer={
        <button type="button" className="btn-ghost" onClick={closePreview}>关闭</button>
      }>
        <p className="text-[12px] text-ink-mut mb-3">只读预览，不是管理员自己的订阅。不含该用户的分享链接。</p>
        <NodePreviewList data={previewData} error={previewErr} loading={previewLoading} />
      </Modal>
      <Modal open={!!trafficUser} title={trafficUser ? `${trafficUser.username} 的流量` : '流量'} onClose={closeTraffic} size="lg" footer={
        <button type="button" className="btn-ghost" onClick={closeTraffic}>关闭</button>
      }>
        {trafficUser && (
          <div>
            <Meter
              className="mb-3"
              value={billedBytes(trafficUser)}
              max={trafficUser.traffic_cap || trafficCap(trafficUser, pkgs)}
              action={(
                <button
                  type="button"
                  className="row-act"
                  onClick={() => setUsedEdit(prev => (prev ? null : usedDraft(billedBytes(trafficUser))))}
                >
                  {usedEdit ? '收起' : '改已用'}
                </button>
              )}
            />
            {usedEdit ? (
              <form className="mb-3 p-3" style={{ background: 'var(--color-fill)' }} onSubmit={saveUsed}>
                <div className="used-edit">
                  <label className="used-edit-field block">
                    <span className="block text-[12px] font-medium text-ink-soft mb-1.5">已用流量</span>
                    <input
                      className="input-field tabular-nums"
                      type="number"
                      min="0"
                      step="any"
                      inputMode="decimal"
                      aria-label="已用流量"
                      value={usedEdit.value}
                      onChange={e => setUsedEdit(prev => (prev ? { ...prev, value: e.target.value } : prev))}
                      autoFocus
                    />
                  </label>
                  <div className="seg" role="group" aria-label="单位">
                    {['M', 'G'].map(unit => (
                      <button
                        key={unit}
                        type="button"
                        className={`seg-item${usedEdit.unit === unit ? ' is-on' : ''}`}
                        onClick={() => switchUsedUnit(unit)}
                      >
                        {unit}
                      </button>
                    ))}
                  </div>
                  <div className="used-edit-actions">
                    <button type="submit" className="btn-primary h-8" disabled={usedBusy}>{usedBusy ? '保存中…' : '保存'}</button>
                    <button type="button" className="btn-ghost h-8" onClick={() => setUsedEdit(null)}>取消</button>
                  </div>
                </div>
                <p className="text-[12px] text-ink-mut mt-2">1 G = 1024³ 字节。订阅页和小火箭会按这个数显示。之后的上网在这个数上继续加。近 14 日图表不改。</p>
              </form>
            ) : null}
            {trafficUser.direction === 'twoway' ? (
              <div className="text-[12px] text-ink-mut mb-3">双向：上行和下行都计入额度。节点倍率在入账时已乘过。</div>
            ) : trafficUser.direction === 'oneway' ? (
              <div className="text-[12px] text-ink-mut mb-3">单向：只计下行。</div>
            ) : null}
            {trafficDetail ? (
              <>
                <div className="text-[13px] font-medium mb-2">近 14 日（原始）</div>
                <DayBars days={asArray(trafficDetail.days)} />
                {asArray(trafficDetail.inbounds).length > 0 && (
                  <div className="table-wrap mt-4">
                    <table className="data">
                      <thead><tr><th>节点</th><th>上行</th><th>下行</th></tr></thead>
                      <tbody>
                        {asArray(trafficDetail.inbounds).map(inb => (
                          <tr key={inb.id}>
                            <td>{inb.name}</td>
                            <td className="tabular-nums">{fmtBytes(inb.up)}</td>
                            <td className="tabular-nums">{fmtBytes(inb.down)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </>
            ) : <div className="text-[13px] text-ink-mut">加载中</div>}
          </div>
        )}
      </Modal>
      <Modal open={bulkOpen} title="批量开户" onClose={() => { setBulkOpen(false); setBulkResult('') }} size="lg" footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => { setBulkOpen(false); setBulkResult('') }}>{bulkResult ? '关闭' : '取消'}</button>
          {!bulkResult ? (
          <button type="button" className="btn-primary" disabled={bulkBusy} onClick={async () => {
            const lines = bulkText.split('\n').map(x => x.trim()).filter(Boolean)
            if (!lines.length) { toast('请填写用户名，一行一个', 'error'); return }
            if (bulkDuration === 'custom' && bulkExpires && bulkExpires < shanghaiToday()) {
              toast('到期日不能早于今天', 'error')
              return
            }
            setBulkBusy(true)
            try {
              const users = lines.map(line => {
                const [username, password] = line.split(/[\s,]+/).filter(Boolean)
                const row = { username, password: password || '', package_id: bulkPkg ? Number(bulkPkg) : undefined }
                if (bulkDuration === 'custom') row.expires_at = bulkExpires ? ymdToUnix(bulkExpires) : 0
                else row.months = Number(bulkDuration)
                return row
              })
              const d = await api.post('/users/bulk', { users })
              const cards = (d.users || []).filter(x => x.ok && x.password).map(x => formatUserCard({
                username: x.username,
                password: x.password,
                sub_token: x.sub_token,
                expires_at: x.expires_at,
                package_expires_at: x.package_expires_at,
                package_name: x.package_name,
                remark: x.remark,
                speed_limit: x.speed_limit,
                traffic_cap: x.traffic_cap,
                traffic_reset_day: x.traffic_reset_day,
              }, pkgs, panelBase(panelUrl))).join('\n\n')
              toast(`成功 ${d.ok}/${d.total}`)
              setBulkText('')
              if (cards) {
                setBulkResult(cards)
                try { await copyText(cards); toast('名片已复制，关闭前请再核对一遍') }
                catch { toast('复制失败，请从下面手动复制', 'error') }
              }
              load()
            } catch (e) { toast(e.message, 'error') }
            finally { setBulkBusy(false) }
          }}>{bulkBusy ? '创建中…' : '创建'}</button>
          ) : (
            <button type="button" className="btn-primary" onClick={async () => {
              try { await copyText(bulkResult); toast('已复制') }
              catch { toast('复制失败，请手动选择', 'error') }
            }}>再复制一次</button>
          )}
        </>
      }>
        <div className="space-y-3">
          <Field label="用户名" hint="一行一个。可写成「用户名 密码」，密码留空则随机。">
            <textarea className="input-field font-mono text-[12px] min-h-40" value={bulkText} onChange={e => setBulkText(e.target.value)} placeholder={'alice\nbob secret12'} />
          </Field>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Field label="套餐" hint={pkgs.find(p => String(p.id) === String(bulkPkg))?.reset_mode === 'anniversary' ? '按开通日清零：今天是几号，以后每月这一天清已用流量' : undefined}>
              <select className="input-field" value={bulkPkg} onChange={e => setBulkPkg(e.target.value)}>
                <option value="">不绑定</option>
                {pkgs.map(p => <option key={p.id} value={p.id}>{p.name}{p.reset_mode === 'anniversary' ? ' / 按开通日' : ''}</option>)}
              </select>
            </Field>
            <DurationPicker
              duration={bulkDuration}
              expires={bulkExpires}
              onDuration={duration => {
                setBulkDuration(duration)
                if (duration === 'custom' && !bulkExpires) setBulkExpires(shanghaiToday())
              }}
              onExpires={setBulkExpires}
            />
          </div>
          {bulkResult ? (
            <Field label="本次名片" hint="关闭后不再显示。复制失败也请从这里选中。">
              <textarea className="input-field font-mono text-[12px] min-h-32" readOnly value={bulkResult} />
            </Field>
          ) : null}
        </div>
      </Modal>
    </div>
  )
}
