import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { placeMoreMenu } from '../lib/menuPlace'

export function Icon({ name, size = 18, className = '' }) {
  const s = size
  const common = {
    width: s, height: s, viewBox: '0 0 24 24', fill: 'none',
    stroke: 'currentColor', strokeWidth: 1.7, strokeLinecap: 'round', strokeLinejoin: 'round',
    className, 'aria-hidden': true,
  }
  const p = {
    layout: <><rect x="3" y="3" width="7" height="9" rx="1.4" /><rect x="14" y="3" width="7" height="5" rx="1.4" /><rect x="14" y="12" width="7" height="9" rx="1.4" /><rect x="3" y="16" width="7" height="5" rx="1.4" /></>,
    servers: <><rect x="3" y="4" width="18" height="6" rx="1.4" /><rect x="3" y="14" width="18" height="6" rx="1.4" /><circle cx="7" cy="7" r="0.9" fill="currentColor" stroke="none" /><circle cx="7" cy="17" r="0.9" fill="currentColor" stroke="none" /></>,
    plugs: <><path d="M7 8v4a5 5 0 0 0 10 0V8" /><path d="M9 4v4M15 4v4M12 17v3" /></>,
    nodes: <><circle cx="6" cy="6" r="2.6" /><circle cx="18" cy="8" r="2.6" /><circle cx="10" cy="18" r="2.6" /><path d="m8.3 7.2 7.2.5M7.3 8.4l1.7 7M16.4 10.2l-4.2 5.4" /></>,
    chart: <><path d="M4 3.5v16a1 1 0 0 0 1 1h15.5" /><path d="m7.5 15.5 4-5 3.2 3 4.8-6" /><circle cx="19.5" cy="7.5" r="1" fill="currentColor" stroke="none" /></>,
    home: <><path d="m4 11 8-7 8 7" /><path d="M6 9.5V20h12V9.5" /><path d="M9.5 20v-5h5v5" /></>,
    funnel: <><path d="M4 5h16l-6.2 7.2V19l-3.6 2v-8.8L4 5z" /></>,
    split: <><circle cx="6" cy="5.5" r="2.4" /><circle cx="18" cy="5.5" r="2.4" /><circle cx="12" cy="18.5" r="2.4" /><path d="M6 7.9v2.6a3 3 0 0 0 3 3h1.2M18 7.9v2.6a3 3 0 0 1-3 3h-1.2M12 13.5v2.6" /></>,
    users: <><circle cx="9" cy="8" r="3" /><path d="M3.5 19a5.5 5.5 0 0 1 11 0" /><circle cx="17" cy="9" r="2.2" /><path d="M16.2 19a4.4 4.4 0 0 1 4.8-3.6" /></>,
    package: <><path d="M12 3 20 7.5v9L12 21 4 16.5v-9L12 3z" /><path d="M12 12 20 7.5M12 12v9M12 12 4 7.5" /></>,
    cert: <><rect x="5" y="3" width="14" height="18" rx="2" /><path d="M8 8h8M8 12h8M8 16h4" /></>,
    gear: <><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" /></>,
    key: <><circle cx="8" cy="14" r="3.2" /><path d="M11 14h9l-2 2.2 2 1.8" /></>,
    logout: <><path d="M10 5H6.5A1.5 1.5 0 0 0 5 6.5v11A1.5 1.5 0 0 0 6.5 19H10" /><path d="M14 8l5 4-5 4M9 12h10" /></>,
    sun: <><circle cx="12" cy="12" r="4" /><path d="M12 2.8v2M12 19.2v2M4.2 4.2l1.4 1.4M18.4 18.4l1.4 1.4M2.8 12h2M19.2 12h2M4.2 19.8l1.4-1.4M18.4 5.6l1.4-1.4" /></>,
    moon: <><path d="M18 14.5A7 7 0 1 1 11 5a6 6 0 0 0 7 9.5z" /></>,
    menu: <><path d="M4 7h16M4 12h16M4 17h16" /></>,
    close: <><path d="M6 6l12 12M18 6 6 18" /></>,
    copy: <><rect x="8" y="8" width="11" height="11" rx="1.6" /><path d="M5.5 15V5.8A1.8 1.8 0 0 1 7.3 4H15" /></>,
    plus: <><path d="M12 5v14M5 12h14" /></>,
    trash: <><path d="M5 7h14M9 7V5h6v2M8 7l.8 12h6.4L16 7" /></>,
    check: <><path d="M5 12.5 9.5 17 19 7.5" /></>,
    eye: <><path d="M2.8 12S6.4 6.5 12 6.5 21.2 12 21.2 12 17.6 17.5 12 17.5 2.8 12 2.8 12z" /><circle cx="12" cy="12" r="2.4" /></>,
    'eye-off': <><path d="M4 5l16 14M9.9 9.9A3 3 0 0 0 12 15a3 3 0 0 0 2.9-2.2M6.1 7.4C4 9 2.8 12 2.8 12S6.4 17.5 12 17.5c1.4 0 2.7-.3 3.8-.8M17.6 14.7C20 13 21.2 12 21.2 12S17.6 6.5 12 6.5c-.6 0-1.1 0-1.7.1" /></>,
    wifi: <><path d="M5 12.5a10 10 0 0 1 14 0M8.2 15.4a5.5 5.5 0 0 1 7.6 0" /><circle cx="12" cy="18.2" r="1" fill="currentColor" stroke="none" /></>,
    spark: <><path d="M12 3.5 13.6 9 19 10.5 13.6 12 12 17.5 10.4 12 5 10.5 10.4 9z" /></>,
    bolt: <><path d="M13 2 4.5 13.5H11L9.5 22 19 10h-6.5L13 2z" /></>,
    warning: <><path d="M12 4 21 19H3L12 4z" /><path d="M12 10v4M12 16.5v.5" /></>,
    search: <><circle cx="11" cy="11" r="6.2" /><path d="M16 16.5 20.5 21" /></>,
    calendar: <><rect x="4" y="5" width="16" height="15" rx="2" /><path d="M8 3.5V7M16 3.5V7M4 10h16" /></>,
    link: <><path d="M9 12a4 4 0 0 0 6 0l2-2a4 4 0 0 0-6-6l-1 1" /><path d="M15 12a4 4 0 0 0-6 0l-2 2a4 4 0 1 0 6 6l1-1" /></>,
    download: <><path d="M12 4v11" /><path d="M7 11l5 5 5-5" /><path d="M5 20h14" /></>,
    upload: <><path d="M12 20V9" /><path d="M7 13l5-5 5 5" /><path d="M5 4h14" /></>,
    bars: <><path d="M4 19V10M10 19V5M16 19v-7M22 19H2" /></>,
    more: <><circle cx="12" cy="5" r="1.15" fill="currentColor" stroke="none" /><circle cx="12" cy="12" r="1.15" fill="currentColor" stroke="none" /><circle cx="12" cy="19" r="1.15" fill="currentColor" stroke="none" /></>,
    grip: <><circle cx="9" cy="7" r="1.15" fill="currentColor" stroke="none" /><circle cx="15" cy="7" r="1.15" fill="currentColor" stroke="none" /><circle cx="9" cy="12" r="1.15" fill="currentColor" stroke="none" /><circle cx="15" cy="12" r="1.15" fill="currentColor" stroke="none" /><circle cx="9" cy="17" r="1.15" fill="currentColor" stroke="none" /><circle cx="15" cy="17" r="1.15" fill="currentColor" stroke="none" /></>,
    pencil: <><path d="M4 20h4L19.2 8.8l-4-4L4 16v4z" /><path d="M13.2 6.8l4 4" /></>,
    forward: <><path d="M4 7h11" /><path d="M12 4l3 3-3 3" /><path d="M20 17H9" /><path d="M12 14l-3 3 3 3" /></>,
    star: <><path d="M12 3.8 14.2 9l5.8.6-4.4 3.9 1.3 5.7L12 16.6 6.9 19.2 8.2 13.5 3.8 9.6 9.6 9z" /></>,
    user: <><circle cx="12" cy="8" r="3.6" /><path d="M4.5 20a7.5 7.5 0 0 1 15 0" /></>,
    lock: <><rect x="5" y="10.5" width="14" height="9.5" rx="2" /><path d="M8 10.5V8a4 4 0 0 1 8 0v2.5" /><circle cx="12" cy="15.2" r="1.3" fill="currentColor" stroke="none" /></>,
    bell: <><path d="M6 16v-5a6 6 0 0 1 12 0v5l1.5 3h-15L6 16z" /><path d="M10 21a2.2 2.2 0 0 0 4 0" /></>,
    refresh: <><path d="M20 12a8 8 0 1 1-2.3-5.6" /><path d="M20 3v4h-4" /></>,
    clock: <><circle cx="12" cy="12" r="8.5" /><path d="M12 7.5V12l3 2" /></>,
    shield: <><path d="M12 3.5 5 6v5c0 4.5 3 7.7 7 9.5 4-1.8 7-5 7-9.5V6l-7-2.5z" /><path d="m9 11.5 2 2 4-4.5" /></>,
    'chev-l': <path d="m14.5 5.5-6 6.5 6 6.5" />,
    'chev-r': <path d="m9.5 5.5 6 6.5-6 6.5" />,
    'arrow-r': <><path d="M4 12h15" /><path d="m14 6 6 6-6 6" /></>,
    'star-on': <><path d="M12 3.8 14.2 9l5.8.6-4.4 3.9 1.3 5.7L12 16.6 6.9 19.2 8.2 13.5 3.8 9.6 9.6 9z" fill="currentColor" /></>,
  }
  return <svg {...common}>{p[name] || p.spark}</svg>
}

export function FoxMark({ size = 28, className = '', plain = false }) {
  const fox = (
    <>
      <path d="M13 5 L25 17 L32 13 L39 17 L51 5 L49.5 27 C48 41 40.5 52 32 59 C23.5 52 16 41 14.5 27 Z" fill="#fff" />
      <path d="M17.5 11 L24 18.5 L19 25 Z" fill="#EA580C" opacity=".55" />
      <path d="M46.5 11 L40 18.5 L45 25 Z" fill="#EA580C" opacity=".55" />
      <path d="M20 33 Q25 30 29 33 Q24.5 36.5 20 33Z" fill="#EA580C" />
      <path d="M44 33 Q39 30 35 33 Q39.5 36.5 44 33Z" fill="#EA580C" />
      <path d="M28.5 49 Q32 47 35.5 49 Q34 53 32 53 Q30 53 28.5 49Z" fill="#EA580C" />
    </>
  )
  if (plain) {
    return (
      <svg className={className} width={size} height={size} viewBox="0 0 64 64" aria-hidden>
        {fox}
      </svg>
    )
  }
  return (
    <svg className={`brand-mark ${className}`} width={size} height={size} viewBox="0 0 64 64" aria-hidden>
      <rect x="2" y="2" width="60" height="60" rx="15" fill="#EA580C" />
      <g transform="translate(8 7) scale(0.75)">{fox}</g>
    </svg>
  )
}

export function BrandMark({ size = 28, className = '' }) {
  return <FoxMark size={size} className={className} />
}

export function StatusWord({ online, fault }) {
  if (online) return <span className="status-word is-live">在线</span>
  if (fault) return <span className="status-word is-fault">故障</span>
  return <span className="status-word is-off">离线</span>
}

export function LineStatus({ status }) {
  if (!status) return null
  const cls = {
    '正常': 'is-live',
    '在线': 'is-live',
    '故障': 'is-fault',
    '未安装': 'is-warn',
    '停用': 'is-mute',
    '离线': 'is-off',
    '流量已满': 'is-fault',
  }[status] || 'is-off'
  return <span className={`status-word ${cls}`}>{status}</span>
}

export function FilterTabs({ value, onChange, items }) {
  return (
    <div className="filter-tabs" role="tablist">
      {items.map(it => {
        const id = Array.isArray(it) ? it[0] : it.id
        const lab = Array.isArray(it) ? it[1] : it.label
        const count = Array.isArray(it) ? it[2] : it.count
        const on = value === id
        return (
          <button
            key={id || 'all'}
            type="button"
            role="tab"
            aria-selected={on}
            className={`filter-tab${on ? ' is-on' : ''}`}
            onClick={() => onChange(id)}
          >
            {lab}{count != null ? <span className="filter-count">{count}</span> : null}
          </button>
        )
      })}
    </div>
  )
}

export function fmtBytes(n) {
  const x = Number(n)
  if (!Number.isFinite(x) || x <= 0) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0, v = x
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++ }
  const num = i === 0 ? String(Math.round(v)) : i >= 3 ? v.toFixed(2) : v.toFixed(1)
  return num + ' ' + u[i]
}

export function fmtBps(n) {
  const x = Math.max(0, Number(n) || 0)
  const u = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let i = 0, v = x
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++ }
  const num = i === 0 ? String(Math.round(v)) : (v >= 10 ? v.toFixed(1) : v.toFixed(2))
  return `${num} ${u[i]}`
}

export function fmtDate(ts) {
  if (!ts) return '暂无数据'
  try { return new Date(ts * 1000).toLocaleString() } catch { return '暂无数据' }
}

export function fmtDateShort(ts) {
  if (!ts) return '暂无数据'
  try { return new Date(ts * 1000).toLocaleDateString() } catch { return '暂无数据' }
}

export function fmtAgo(ts) {
  if (!ts) return '从未'
  const s = Math.max(0, Math.floor(Date.now() / 1000 - Number(ts)))
  if (s < 45) return '刚刚'
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`
  if (s < 86400 * 10) return `${Math.floor(s / 86400)} 天前`
  return fmtDateShort(ts)
}

export function billedBytes(u) {
  if (!u) return 0
  if (u.billed_bytes != null && u.billed_bytes !== '') return Number(u.billed_bytes) || 0
  const up = Number(u.used_up) || 0
  const down = Number(u.used_down) || 0
  return u.direction === 'oneway' ? down : up + down
}

function hourLabel(hour) {
  const s = String(hour || '')
  const hh = s.length >= 13 ? s.slice(11, 13) : s.slice(-2)
  return hh
}

function hourTick(hour) {
  return `${hourLabel(hour)}:00`
}

function hourTitle(hour) {
  const s = String(hour || '')
  if (s.length >= 13) return `${s.slice(5, 10)} ${s.slice(11, 13)}:00`
  return s
}

function catmullRomPath(pts, minY, maxY) {
  if (!pts.length) return ''
  if (pts.length === 1) return `M ${pts[0].x} ${pts[0].y}`
  const clampY = (y) => {
    if (minY == null || maxY == null) return y
    return Math.min(maxY, Math.max(minY, y))
  }
  let d = `M ${pts[0].x} ${pts[0].y}`
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[Math.max(0, i - 1)]
    const p1 = pts[i]
    const p2 = pts[i + 1]
    const p3 = pts[Math.min(pts.length - 1, i + 2)]
    const c1x = p1.x + (p2.x - p0.x) / 6
    const c1y = clampY(p1.y + (p2.y - p0.y) / 6)
    const c2x = p2.x - (p3.x - p1.x) / 6
    const c2y = clampY(p2.y - (p3.y - p1.y) / 6)
    d += ` C ${c1x} ${c1y}, ${c2x} ${c2y}, ${p2.x} ${p2.y}`
  }
  return d
}

export function HourArea({ hours = [], className = '' }) {
  const rows = Array.isArray(hours) ? hours : []
  const wrapRef = useRef(null)
  const [w, setW] = useState(0)
  const [hi, setHi] = useState(-1)
  const gid = useId().replace(/:/g, '')
  useEffect(() => {
    const el = wrapRef.current
    if (!el) return
    const ro = new ResizeObserver(() => setW(el.clientWidth))
    ro.observe(el)
    setW(el.clientWidth)
    return () => ro.disconnect()
  }, [])
  if (!rows.length) return null
  const values = rows.map(d => (Number(d.up) || 0) + (Number(d.down) || 0))
  const max = Math.max(0, ...values)
  const W = Math.max(Math.floor(w), 1)
  const compact = W < 480
  const padL = compact ? 48 : 58
  const padR = 16
  const padT = 10
  const padB = 28
  const H = compact ? 220 : 280
  const plotW = Math.max(W - padL - padR, 1)
  const plotH = H - padT - padB
  const n = rows.length
  const pts = values.map((v, i) => ({
    x: padL + (n <= 1 ? plotW / 2 : (i / (n - 1)) * plotW),
    y: padT + (max <= 0 ? plotH : (1 - v / max) * plotH),
    v,
    row: rows[i],
  }))
  const line = catmullRomPath(pts, padT, padT + plotH)
  const last = pts[pts.length - 1]
  const area = line ? `${line} L ${last.x} ${padT + plotH} L ${pts[0].x} ${padT + plotH} Z` : ''
  const yTicks = max <= 0
    ? [{ p: 0, y: padT + plotH, label: '0' }]
    : [1, 0.75, 0.5, 0.25, 0].map(p => ({
      p,
      y: padT + (1 - p) * plotH,
      label: p === 0 ? '0' : fmtBytes(max * p),
    }))
  const onMove = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const x = e.clientX - rect.left
    let best = 0
    let bestD = Infinity
    for (let i = 0; i < pts.length; i++) {
      const d = Math.abs(pts[i].x - x)
      if (d < bestD) { bestD = d; best = i }
    }
    setHi(h => (h === best ? h : best))
  }
  const hover = hi >= 0 ? pts[hi] : null
  const hideX = (i) => {
    if (compact) return i % 4 !== 0 && i !== n - 1
    if (W < 880) return i % 2 === 1
    return false
  }

  return (
    <div className={`traffic-area-card ${className}`}>
      <div className="traffic-area-head">
        <i className="traffic-area-dot" aria-hidden="true" />
        24小时流量统计
      </div>
      <div
        className="traffic-area-body"
        ref={wrapRef}
        onPointerDown={onMove}
        onPointerMove={onMove}
        onPointerLeave={() => setHi(-1)}
      >
        {W > 1 ? (
          <svg width={W} height={H} className="traffic-area-svg" role="img" aria-label="24小时流量统计">
            <defs>
              <linearGradient id={`ta-${gid}`} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--color-accent-fill, var(--color-accent))" stopOpacity="0.38" />
                <stop offset="100%" stopColor="var(--color-accent)" stopOpacity="0.02" />
              </linearGradient>
              <clipPath id={`tc-${gid}`}>
                <rect x={padL} y={padT} width={plotW} height={plotH} />
              </clipPath>
            </defs>
            {yTicks.map((t, i) => (
              <g key={i}>
                {t.p > 0 ? (
                  <line x1={padL} x2={W - padR} y1={t.y} y2={t.y} className="traffic-area-grid" />
                ) : (
                  <line x1={padL} x2={W - padR} y1={t.y} y2={t.y} className="traffic-area-base" />
                )}
                <text x={padL - 8} y={t.y + 3.5} textAnchor="end" className="traffic-area-ylab">{t.label}</text>
              </g>
            ))}
            <g clipPath={`url(#tc-${gid})`}>
              {area ? <path d={area} fill={`url(#ta-${gid})`} /> : null}
              {line ? <path d={line} fill="none" stroke="var(--color-accent)" strokeWidth="2.4" strokeLinejoin="round" strokeLinecap="round" /> : null}
            </g>
            {pts.map((p, i) => (
              <text
                key={p.row.hour || i}
                x={p.x}
                y={H - 8}
                textAnchor="middle"
                className={`traffic-area-xlab${hideX(i) ? ' is-hide' : ''}`}
              >
                {hourTick(p.row.hour)}
              </text>
            ))}
            {hover ? (
              <>
                <line x1={hover.x} x2={hover.x} y1={padT} y2={padT + plotH} className="traffic-area-cursor" />
                <circle cx={hover.x} cy={Math.min(Math.max(hover.y, padT), padT + plotH)} r="4.5" fill="var(--color-surface)" stroke="var(--color-accent)" strokeWidth="2" />
              </>
            ) : null}
          </svg>
        ) : <div style={{ height: H }} />}
        {hover ? (
          <div
            className="traffic-area-tip"
            style={{ left: Math.min(Math.max(hover.x, 72), W - 72), top: Math.max(Math.min(hover.y, padT + plotH) - 8, 28) }}
          >
            <div>时间: {hourTick(hover.row.hour)}</div>
            <div className="is-val">流量: {fmtBytes(hover.v)}</div>
          </div>
        ) : null}
      </div>
    </div>
  )
}

export function DayLines({ days = [], className = '' }) {
  const rows = Array.isArray(days) ? days : []
  const wrapRef = useRef(null)
  const [w, setW] = useState(0)
  const [hi, setHi] = useState(-1)
  useLayoutEffect(() => {
    const el = wrapRef.current
    if (!el) return
    const measure = () => setW(el.clientWidth)
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [rows.length])
  if (!rows.length) return null
  const ups = rows.map(d => Number(d.up) || 0)
  const downs = rows.map(d => Number(d.down) || 0)
  const peak = Math.max(0, ...ups, ...downs)
  const max = peak > 0 ? peak / 0.9 : 1
  const W = Math.max(Math.floor(w), 1)
  const compact = W < 520
  const padL = compact ? 52 : 64
  const padR = 14
  const padT = 14
  const padB = 32
  const H = compact ? 210 : 248
  const plotW = Math.max(W - padL - padR, 1)
  const plotH = H - padT - padB
  const n = rows.length
  const xAt = (i) => padL + (n <= 1 ? plotW / 2 : (i / (n - 1)) * plotW)
  const yAt = (v) => padT + (peak <= 0 ? plotH : (1 - v / max) * plotH)
  const upPts = ups.map((v, i) => ({ x: xAt(i), y: yAt(v), v }))
  const downPts = downs.map((v, i) => ({ x: xAt(i), y: yAt(v), v }))
  const yTicks = peak <= 0
    ? [{ p: 0, y: padT + plotH, label: '0' }]
    : [1, 0.75, 0.5, 0.25, 0].map(p => ({
      p,
      y: padT + (1 - p) * plotH,
      label: p === 0 ? '0' : fmtBytes(max * p),
    }))
  const hideX = (i) => {
    if (n <= 8 || W >= 720) return false
    const step = W < 420 ? 3 : 2
    if (i === n - 1) return false
    if ((n - 1) % step !== 0 && i > n - 1 - step && i % step === 0) return true
    return i % step !== 0
  }
  const onMove = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const x = e.clientX - rect.left
    let best = 0
    let bestD = Infinity
    for (let i = 0; i < n; i++) {
      const d = Math.abs(xAt(i) - x)
      if (d < bestD) { bestD = d; best = i }
    }
    setHi(h => (h === best ? h : best))
  }
  const hover = hi >= 0 && hi < n ? hi : -1
  const dayText = (d) => String(d?.day || '').slice(5)

  return (
    <div className={className}>
      <div className="traffic-legend">
        <span><i className="is-up is-curve" aria-hidden="true" />上行</span>
        <span><i className="is-down is-curve" aria-hidden="true" />下行</span>
      </div>
      <div
        className="traffic-area-body"
        ref={wrapRef}
        onPointerDown={onMove}
        onPointerMove={onMove}
        onPointerLeave={() => setHi(-1)}
      >
        {W > 1 ? (
          <svg width={W} height={H} className="traffic-area-svg" role="img" aria-label="近14日流量坐标，绿色为上行，橙色为下行">
            {yTicks.map((t, i) => (
              <g key={i}>
                {t.p > 0 ? (
                  <line x1={padL} x2={W - padR} y1={t.y} y2={t.y} className="traffic-area-grid" />
                ) : null}
                <line x1={padL - 5} x2={padL} y1={t.y} y2={t.y} className="traffic-area-base" />
                <text x={padL - 8} y={t.y + 3.5} textAnchor="end" className="traffic-area-ylab">{t.label}</text>
              </g>
            ))}
            <line x1={padL} x2={padL} y1={padT} y2={padT + plotH} className="traffic-area-base" />
            <line x1={padL} x2={W - padR} y1={padT + plotH} y2={padT + plotH} className="traffic-area-base" />
            {upPts.map((p, i) => (
              hideX(i) ? null : (
                <line key={`tx${i}`} x1={p.x} x2={p.x} y1={padT + plotH} y2={padT + plotH + 4} className="traffic-area-base" />
              )
            ))}
            {hover >= 0 ? (
              <line x1={xAt(hover)} x2={xAt(hover)} y1={padT} y2={padT + plotH} className="traffic-area-cursor" />
            ) : null}
            <path d={catmullRomPath(downPts, padT, padT + plotH)} fill="none" stroke="var(--color-down)" strokeWidth="2.2" strokeLinejoin="round" strokeLinecap="round" />
            <path d={catmullRomPath(upPts, padT, padT + plotH)} fill="none" stroke="var(--color-ok)" strokeWidth="2.2" strokeLinejoin="round" strokeLinecap="round" />
            {downPts.map((p, i) => (
              <circle key={`d${i}`} cx={p.x} cy={p.y} r={hover === i ? 4 : 2.4} fill="var(--color-down)" />
            ))}
            {upPts.map((p, i) => (
              <circle key={`u${i}`} cx={p.x} cy={p.y} r={hover === i ? 4 : 2.4} fill="var(--color-ok)" />
            ))}
            {upPts.map((p, i) => (
              <text
                key={rows[i].day || i}
                x={p.x}
                y={H - 8}
                textAnchor="middle"
                className={`traffic-area-xlab${hideX(i) ? ' is-hide' : ''}`}
              >
                {dayText(rows[i])}
              </text>
            ))}
          </svg>
        ) : <div style={{ height: H }} />}
        {hover >= 0 ? (
          <div
            className="traffic-area-tip"
            style={{ left: Math.min(Math.max(xAt(hover), 78), Math.max(W - 78, 78)), top: 18 }}
          >
            <div>{rows[hover].day || dayText(rows[hover])}</div>
            <div className="is-up">上行 {fmtBytes(ups[hover])}</div>
            <div className="is-down">下行 {fmtBytes(downs[hover])}</div>
          </div>
        ) : null}
      </div>
    </div>
  )
}

export function DayBars({ days = [], className = '', legend = true, label = '' }) {
  const rows = Array.isArray(days) ? days : []
  const max = Math.max(1, ...rows.map(d => (Number(d.up) || 0) + (Number(d.down) || 0)))
  if (!rows.length) return null
  const isHour = rows.some(d => d.hour)
  const dense = rows.length > 16
  const aria = label || (isHour ? '近 24 小时流量' : '每日流量')
  return (
    <div className={className}>
      {legend ? (
        <div className="traffic-legend">
          <span><i className="is-up" aria-hidden="true" />上行</span>
          <span><i className="is-down" aria-hidden="true" />下行</span>
        </div>
      ) : null}
      <div className={`traffic-bars ${isHour ? 'is-hours' : 'is-days'} ${dense ? 'is-dense' : ''}`} role="img" aria-label={aria}>
        {rows.map((d, i) => {
          const up = Number(d.up) || 0
          const down = Number(d.down) || 0
          const tot = up + down
          const pct = Math.max(tot ? 6 : 2, Math.round((tot / max) * 100))
          const key = d.hour || d.day || i
          const text = d.hour ? hourLabel(d.hour) : String(d.day || '').slice(5)
          const title = d.hour ? hourTitle(d.hour) : d.day
          return (
            <div key={key} className="traffic-bar" title={`${title}  ↑${fmtBytes(up)}  ↓${fmtBytes(down)}`}>
              <div className="traffic-bar-track">
                <div className="traffic-bar-stack" style={{ height: `${pct}%` }}>
                  {tot === 0 ? (
                    <div className="traffic-bar-fill is-empty" />
                  ) : (
                    <>
                      {up > 0 ? <div className="traffic-bar-fill is-up" style={{ flex: Math.max(1, Math.round((up / tot) * 1000)) }} /> : null}
                      {down > 0 ? <div className="traffic-bar-fill is-down" style={{ flex: Math.max(1, Math.round((down / tot) * 1000)) }} /> : null}
                    </>
                  )}
                </div>
              </div>
              <div className="traffic-bar-label">{text}</div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

export function Meter({ value = 0, max = 0, className = '', mark = 90, action = null, tone: toneProp = null }) {
  const used = Number(value) || 0
  const cap = Number(max) || 0
  const unlimited = !cap
  const pct = unlimited ? 0 : Math.min(100, Math.round((used / cap) * 100))
  const tone = unlimited ? 'ok' : pct > 90 ? 'danger' : pct >= 70 ? 'warn' : 'ok'
  const color = toneProp === 'accent' ? 'var(--color-accent)' : { ok: 'var(--color-ok)', warn: 'var(--color-warn)', danger: 'var(--color-danger)' }[tone]
  return (
    <div className={className}>
      <div className={`meter-label flex flex-nowrap justify-between gap-x-2 text-[12px] tabular-nums whitespace-nowrap ${action ? 'items-center' : 'items-baseline'}`}>
        <span className="min-w-0">{fmtBytes(used)}{unlimited ? '' : ` / ${fmtBytes(cap)}`}</span>
        <span className="flex items-center gap-2 shrink-0">
          {action}
          <span className="text-ink-mut">{unlimited ? '不限' : `${pct}%`}</span>
        </span>
      </div>
      <div className="meter mt-1.5">
        <div className="meter-bar" style={{ width: unlimited ? '8%' : `${Math.max(pct, used ? 3 : 0)}%`, background: color, opacity: unlimited ? 0.35 : 1 }} />
        {!unlimited && mark > 0 && mark < 100 ? <div className="meter-mark" style={{ left: `${mark}%` }} title={`${mark}%`} /> : null}
      </div>
    </div>
  )
}

export function PageHead({ title, desc, actions }) {
  if (!desc && !actions) {
    return (
      <div className="mb-4 max-lg:hidden">
        <h1 className="page-title">{title}</h1>
      </div>
    )
  }
  return (
    <div className="page-head">
      <div className="min-w-0">
        <h1 className="page-title">{title}</h1>
        {desc && <p className="page-desc max-lg:mt-0 mt-1.5 max-w-2xl leading-relaxed">{desc}</p>}
      </div>
      {actions ? <div className="page-cta-bar">{actions}</div> : null}
    </div>
  )
}

export function Empty({ title, hint, action }) {
  return (
    <div className="empty-state">
      <div className="text-[14px] font-medium">{title}</div>
      {hint && <p className="text-[13px] text-ink-mut mt-1 max-w-xl">{hint}</p>}
      {action && <div className="mt-3">{action}</div>}
    </div>
  )
}

export function Field({ label, hint, children, as }) {
  const Tag = as === 'div' ? 'div' : 'label'
  return (
    <Tag className="block">
      <span className="block text-[12px] font-medium text-ink-soft mb-1.5">{label}</span>
      {children}
      {hint && <span className="block text-[12px] text-ink-mut mt-1">{hint}</span>}
    </Tag>
  )
}

export function Badge({ tone = 'muted', children, className = '', dot = false }) {
  return (
    <span className={`badge badge-${tone} ${className}`}>{dot ? <i className="badge-dot" aria-hidden="true" /> : null}{children}</span>
  )
}

// 悬停 400ms 出现的文字提示（规范：图标按钮/截断文本必须有 tooltip）
export function Tip({ text, children, className = '' }) {
  if (!text) return children
  return <span className={`lk-tip ${className}`} data-tip={text}>{children}</span>
}

// 截断文本：悬停看全文，点击复制
export function CopyText({ text, display, onCopied, className = '' }) {
  const full = String(text || '')
  if (!full) return <span className="text-ink-mut">暂无数据</span>
  const copy = async (e) => {
    e.stopPropagation()
    try { await navigator.clipboard.writeText(full); onCopied?.('已复制') }
    catch { onCopied?.('复制失败', 'error') }
  }
  return (
    <Tip text={`${full}（点击复制）`}>
      <button type="button" className={`copy-text-btn ${className}`} onClick={copy} aria-label={`复制 ${full}`}>
        <span className="truncate">{display || full}</span>
        <Icon name="copy" size={13} />
      </button>
    </Tip>
  )
}

// 右侧详情抽屉：宽 480px，Esc 关闭，危险区由调用方放在底部
export function Drawer({ open, title, subtitle, onClose, children, footer }) {
  const titleId = useId()
  useEffect(() => {
    if (!open) return
    const onKey = (e) => { if (e.key === 'Escape') { e.preventDefault(); onClose?.() } }
    document.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { document.removeEventListener('keydown', onKey); document.body.style.overflow = prev }
  }, [open, onClose])
  if (!open) return null
  return createPortal(
    <div className="drawer-frame fixed inset-0 z-[80]">
      <button type="button" className="absolute inset-0 modal-scrim" aria-label="关闭详情" onClick={onClose} />
      <aside role="dialog" aria-modal="true" aria-labelledby={titleId} className="drawer-panel">
        <div className="drawer-head">
          <div className="min-w-0">
            <h2 id={titleId} className="modal-title">{title}</h2>
            {subtitle ? <div className="text-[12px] text-ink-mut mt-0.5 truncate">{subtitle}</div> : null}
          </div>
          <Tip text="关闭（Esc）"><button type="button" className="icon-btn" onClick={onClose} aria-label="关闭"><Icon name="close" size={15} /></button></Tip>
        </div>
        <div className="drawer-body">{children}</div>
        {footer ? <div className="drawer-foot">{footer}</div> : null}
      </aside>
    </div>,
    document.body,
  )
}

export function DrawerSection({ title, children }) {
  return (
    <section className="drawer-section">
      <h3 className="drawer-section-title">{title}</h3>
      {children}
    </section>
  )
}

export function Kv({ k, children, title }) {
  return (
    <div className="kv-row">
      <span className="kv-k">{k}</span>
      <span className="kv-v" title={title}>{children}</span>
    </div>
  )
}

const modalStack = []

export function Modal({ open, title, onClose, children, footer, wide, size }) {
  const titleId = useId()
  const frameRef = useRef(null)
  useEffect(() => {
    if (!open) return
    const id = {}
    modalStack.push(id)
    const onKey = (e) => {
      if (e.key !== 'Escape') return
      if (modalStack[modalStack.length - 1] !== id) return
      e.preventDefault()
      onClose?.()
    }
    document.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      const i = modalStack.lastIndexOf(id)
      if (i >= 0) modalStack.splice(i, 1)
      document.removeEventListener('keydown', onKey)
      document.body.style.overflow = prev
    }
  }, [open, onClose])

  useLayoutEffect(() => {
    if (!open) return
    const frame = frameRef.current
    const vv = window.visualViewport
    if (!frame || !vv) return
    const apply = () => {
      const narrow = window.matchMedia('(max-width: 639px)').matches
      if (!narrow) {
        frame.style.top = ''
        frame.style.height = ''
        frame.style.bottom = ''
        return
      }
      // Keep the sheet inside the visible area. A fixed layer inside the
      // scrolling pane is clipped on phones, and the keyboard covers bottom: 0.
      frame.style.top = `${vv.offsetTop}px`
      frame.style.height = `${vv.height}px`
      frame.style.bottom = 'auto'
    }
    apply()
    vv.addEventListener('resize', apply)
    vv.addEventListener('scroll', apply)
    window.addEventListener('resize', apply)
    return () => {
      vv.removeEventListener('resize', apply)
      vv.removeEventListener('scroll', apply)
      window.removeEventListener('resize', apply)
      frame.style.top = ''
      frame.style.height = ''
      frame.style.bottom = ''
    }
  }, [open])

  if (!open) return null
  const max = size === 'xl' ? 'max-w-3xl' : (size === 'lg' || wide) ? 'max-w-2xl' : 'max-w-md'
  return createPortal(
    <div ref={frameRef} className="modal-frame fixed inset-0 z-[80] flex items-end sm:items-center justify-center p-0 sm:p-6">
      <button type="button" className="absolute inset-0 modal-scrim" aria-label="关闭" onClick={onClose} />
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className={`modal-panel card w-full ${max}`}
      >
        <div className="modal-head">
          <h2 id={titleId} className="modal-title">{title}</h2>
          <button type="button" className="icon-btn" onClick={onClose} aria-label="关闭">
            <Icon name="close" size={15} />
          </button>
        </div>
        <div className="modal-body">{children}</div>
        {footer ? <div className="modal-foot">{footer}</div> : null}
      </div>
    </div>,
    document.body,
  )
}

export function SkeletonRows({ rows = 4 }) {
  return (
    <div className="p-4 space-y-3">
      {Array.from({ length: rows }).map((_, i) => <div key={i} className="skeleton h-9" />)}
    </div>
  )
}

function ColorDots({ size = 16 }) {
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" aria-hidden="true">
      <circle cx="8" cy="3.15" r="1.45" fill="#ff6a00" />
      <circle cx="8" cy="8" r="1.45" fill="#3b82f6" />
      <circle cx="8" cy="12.85" r="1.45" fill="#0f766e" />
    </svg>
  )
}

export function MoreMenu({ label = '更多', items = [], disabled, iconOnly, colorDots }) {
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState(null)
  const btnRef = useRef(null)
  const popRef = useRef(null)
  const posRef = useRef(null)

  // Recompute the popover position from the anchor's current rect. The pop is
  // position:fixed, so when a surrounding pane scrolls the anchor moves and
  // the pop must follow; only when the anchor leaves the viewport entirely
  // is there nothing left to hang the menu on and it closes. Unchanged
  // results are not re-set, so background refetches that hand us a fresh
  // `items` array every poll do not churn the popover's style.
  const reposition = useCallback(() => {
    const btn = btnRef.current
    if (!btn) { setOpen(false); return }
    const r = btn.getBoundingClientRect()
    if (r.bottom < 0 || r.top > window.innerHeight || r.right < 0 || r.left > window.innerWidth) {
      setOpen(false)
      return
    }
    const pop = popRef.current
    const next = placeMoreMenu(
      r,
      { width: pop?.offsetWidth || 200, height: pop?.scrollHeight || 0 },
      { width: window.innerWidth, height: window.innerHeight },
    )
    const prev = posRef.current
    if (!prev || prev.top !== next.top || prev.bottom !== next.bottom
      || prev.left !== next.left || prev.maxHeight !== next.maxHeight) {
      posRef.current = next
      setPos(next)
    }
  }, [])

  // Runs after every render while open (no dep array): live pages reflow the
  // anchor without any scroll/resize event (poll-driven metric text changes
  // card heights), and the pop must re-anchor in the same commit or it sits
  // a few px off until the next event. reposition() no-ops on equal values,
  // so this costs one rect read per render.
  useLayoutEffect(() => {
    if (!open) { posRef.current = null; setPos(null); return }
    reposition()
  })

  useEffect(() => {
    if (!open) return
    const onDoc = (e) => {
      if (btnRef.current?.contains(e.target) || popRef.current?.contains(e.target)) return
      setOpen(false)
    }
    const onKey = (e) => { if (e.key === 'Escape') setOpen(false) }
    // Scrolls OUTSIDE the pop used to close the menu outright. That killed
    // it on the user's first scroll tick: the menu usually opens UPWARD, the
    // cursor is still on the button/card below it, and the gesture lands on
    // the content pane (.scroll-pane) — one tick and the menu was gone
    // ("一拉就闪退"). Now an outside scroll just re-anchors the pop to its
    // button (rAF-throttled); reposition() closes only when the anchor has
    // scrolled out of the viewport. The pop's own scrolls stay exempt.
    let raf = 0
    const scheduleReposition = () => {
      if (raf) return
      raf = requestAnimationFrame(() => { raf = 0; reposition() })
    }
    const onScroll = (e) => {
      const pop = popRef.current
      if (pop && e.target instanceof Node && pop.contains(e.target)) return
      scheduleReposition()
    }
    // Resize used to close unconditionally; now it re-anchors (debounced),
    // closing only if the anchor ended up outside the viewport. A second,
    // later pass catches layout that settles after the first one ran
    // (responsive breakpoints, scrollbar appearance); it no-ops when the
    // position is already correct.
    let resizeTimer = 0
    let resizeTimer2 = 0
    const onResize = () => {
      clearTimeout(resizeTimer)
      clearTimeout(resizeTimer2)
      resizeTimer = setTimeout(reposition, 120)
      resizeTimer2 = setTimeout(reposition, 400)
    }
    document.addEventListener('pointerdown', onDoc)
    document.addEventListener('keydown', onKey)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onResize)
    return () => {
      document.removeEventListener('pointerdown', onDoc)
      document.removeEventListener('keydown', onKey)
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', onResize)
      if (raf) cancelAnimationFrame(raf)
      clearTimeout(resizeTimer)
      clearTimeout(resizeTimer2)
    }
  }, [open, reposition])

  const vis = (items || []).filter(Boolean)
  if (!vis.length) return null
  return (
    <div className="more-menu">
      <button
        ref={btnRef}
        type="button"
        className={iconOnly || colorDots ? 'icon-btn' : 'row-act'}
        disabled={disabled}
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen(v => !v)}
      >
        {colorDots ? <ColorDots /> : iconOnly ? <Tip text={label}><Icon name="more" size={16} /></Tip> : <>{label}<Icon name="more" size={14} /></>}
      </button>
      {open ? createPortal(
        <div
          ref={popRef}
          className="more-menu-pop"
          role="menu"
          style={{
            top: pos?.top,
            bottom: pos?.bottom,
            left: pos?.left ?? 0,
            maxHeight: pos?.maxHeight,
            visibility: pos ? 'visible' : 'hidden',
          }}
        >
          {vis.map((it, i) => (
            it.sep ? (
              <div key={`sep-${i}`} className="more-menu-sep" />
            ) : (
              <button
                key={it.label || i}
                type="button"
                role="menuitem"
                className={`more-menu-item${it.danger ? ' is-danger' : ''}`}
                disabled={it.disabled}
                onClick={() => { setOpen(false); if (!it.disabled) it.onSelect?.() }}
              >
                <span>{it.label}</span>
                {it.hint ? <span className="more-menu-hint">{it.hint}</span> : null}
              </button>
            )
          ))}
        </div>,
        document.body,
      ) : null}
    </div>
  )
}

export function SearchInput({ value, onChange, placeholder = '搜索…' }) {
  return (
    <div className="search-field">
      <span className="search-field-icon" aria-hidden="true"><Icon name="search" size={14} /></span>
      <input
        className="input-field"
        type="search"
        name="q"
        autoComplete="off"
        spellCheck={false}
        aria-label={placeholder.replace(/…$/, '') || '搜索'}
        placeholder={placeholder.endsWith('…') ? placeholder : `${placeholder}…`}
        value={value}
        onChange={onChange}
      />
    </div>
  )
}
