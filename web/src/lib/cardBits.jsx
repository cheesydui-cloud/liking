// v0.4.5 卡片小组件（环形圈 / 7 日迷你柱）与 daily7 数据归一。
// 数据口径：字段缺失就不渲染，绝不编造数字。

// daily7 后端字段形态未定版，做宽容归一：
//   [123, 456, ...]                          纯数字数组（字节数）
//   [{ day, up, down }, ...]                按日对象
//   [{ day, total|bytes|value }, ...]
// 返回 null（无可用数据）或 { values:number[], today:number, trendPct:number|null }
// v0.11.0 #18: identity cache keyed by content. Poll responses are
// fresh JSON objects every round, so without this the daily7 object
// identity changes each poll and React.memo on the card data panels
// can never hit. The cache is tiny and self-bounding.
const daily7Cache = new Map()
function daily7Key(raw) {
  try {
    return JSON.stringify(raw)
  } catch {
    return null
  }
}

export function normalizeDaily7(raw) {
  if (!Array.isArray(raw) || !raw.length) return null
  const key = daily7Key(raw)
  if (key != null && daily7Cache.has(key)) return daily7Cache.get(key)
  const out = normalizeDaily7Inner(raw)
  if (key != null) {
    if (daily7Cache.size > 256) daily7Cache.clear()
    daily7Cache.set(key, out)
  }
  return out
}

function normalizeDaily7Inner(raw) {
  const values = raw.map(d => {
    if (d == null) return 0
    if (typeof d === 'number') return Number(d) || 0
    if (typeof d === 'object') {
      if (d.total != null) return Number(d.total) || 0
      if (d.bytes != null) return Number(d.bytes) || 0
      if (d.value != null) return Number(d.value) || 0
      return (Number(d.up) || 0) + (Number(d.down) || 0)
    }
    return 0
  }).slice(-7)
  if (!values.some(v => v > 0)) return null
  const today = values[values.length - 1]
  let trendPct = null
  if (values.length >= 2) {
    const prev = values[values.length - 2]
    if (prev > 0) trendPct = Math.round((today - prev) / prev * 100)
  }
  return { values, today, trendPct }
}

export function daily7Of(obj) {
  if (!obj) return null
  return normalizeDaily7(obj.daily7 ?? obj.daily_7)
}

// 环形进度圈：pct 0-100，tone ok|warn|bad|info|orange|gray
export function Ring({ pct, size = 52, tone = 'ok', label, sub }) {
  const p = Math.max(0, Math.min(100, Number(pct) || 0))
  const sw = size >= 50 ? 5.5 : 4.5
  const r = (size - sw) / 2 - 0.5
  const c = 2 * Math.PI * r
  const cls = size >= 60 ? 'lk-ring-lg' : size >= 46 ? 'lk-ring-md' : 'lk-ring-sm'
  return (
    <span className={`lk-ring ${cls}`}>
      <svg width={size} height={size}>
        <circle className="lk-r-bg" cx={size / 2} cy={size / 2} r={r} fill="none" strokeWidth={sw} />
        <circle
          className={`lk-r-fg is-${tone}`} cx={size / 2} cy={size / 2} r={r} fill="none" strokeWidth={sw}
          strokeDasharray={c.toFixed(1)} strokeDashoffset={(c * (1 - p / 100)).toFixed(1)}
        />
      </svg>
      <span className="lk-ring-tx">
        {label != null ? label : `${Math.round(p)}%`}
        {sub ? <small>{sub}</small> : null}
      </span>
    </span>
  )
}

export function ringTone(pct) {
  const p = Number(pct) || 0
  return p >= 85 ? 'bad' : p >= 60 ? 'warn' : 'ok'
}

// 7 日迷你柱：values 为字节数数组
export function Bars7({ values, small = false }) {
  if (!Array.isArray(values) || !values.length) return null
  const max = Math.max(...values, 1)
  const H = small ? 15 : 24
  return (
    <span className={`lk-bars7${small ? ' is-sm' : ''}`} aria-hidden="true">
      {values.map((v, i) => (
        <i
          key={i}
          className={v > 0 ? '' : 'is-dim'}
          style={{ height: `${Math.max(3, Math.round((v / max) * H))}px` }}
        />
      ))}
    </span>
  )
}

export function fmtUptime(sec) {
  const s = Number(sec) || 0
  if (s <= 0) return ''
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d > 0) return `在线 ${d} 天${h ? ` ${h} 小时` : ''}`
  if (h > 0) return `在线 ${h} 小时${m ? ` ${m} 分` : ''}`
  return `在线 ${Math.max(1, m)} 分钟`
}

const CORE_NUM_ZH = ['零', '一', '两', '三', '四', '五', '六', '七', '八']
export function coresText(n) {
  const v = Number(n) || 0
  if (!v) return ''
  return v < CORE_NUM_ZH.length ? `${CORE_NUM_ZH[v]}核` : `${v} 核`
}
