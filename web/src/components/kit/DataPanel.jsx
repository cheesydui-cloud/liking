// DataPanel（蓝图组件）：深色数据面板。ServerDataPanel 为 v0.4.6 实例卡的
// ServerPanel 等价抽取（标记与类名逐字不变）；UserDataPanel 为用户卡深炭面板。
import { Bars7, Ring, coresText, daily7Of, fmtUptime, ringTone } from '../../lib/cardBits'
import { fmtAgo, fmtBytes } from '../ui'

// 近 24h CPU/内存历史迷你曲线（GET /api/servers/metrics?hours=24，后端已降采样）。
// 口径：无数据 / 点不足 / 两条线都画不出时整块不渲染；cpu_pct（或 mem_pct）为 null 的点断线，
// 不跨空洞连线，单点段（<2 点）不画。CPU 橙 / 内存蓝均用令牌色（.svp-hist 样式与 polyline stroke）。
const HIST_W = 260
const HIST_H = 56

export function ServerHistory({ points }) {
  if (!Array.isArray(points)) return null
  const rows = points
    .filter(p => p && Number.isFinite(Number(p.ts)))
    .slice()
    .sort((a, b) => Number(a.ts) - Number(b.ts))
  if (rows.length < 2) return null
  const t0 = Number(rows[0].ts)
  const t1 = Number(rows[rows.length - 1].ts)
  if (!(t1 > t0)) return null
  const X = ts => 2 + ((Number(ts) - t0) / (t1 - t0)) * (HIST_W - 4)
  const Y = v => 3 + (1 - Math.max(0, Math.min(100, Number(v))) / 100) * (HIST_H - 6)
  const build = (key) => {
    const segs = []
    let cur = []
    for (const p of rows) {
      const v = p[key]
      if (v == null || !Number.isFinite(Number(v))) {
        if (cur.length) segs.push(cur)
        cur = []
        continue
      }
      cur.push(`${X(p.ts).toFixed(1)},${Y(v).toFixed(1)}`)
    }
    if (cur.length) segs.push(cur)
    return segs.filter(seg => seg.length >= 2)
  }
  const cpuSegs = build('cpu_pct')
  const memSegs = build('mem_pct')
  if (!cpuSegs.length && !memSegs.length) return null
  return (
    <div className="svp-hist">
      <div className="svp-hist-head">
        {cpuSegs.length ? <span className="svp-hist-key is-cpu"><i />CPU</span> : null}
        {memSegs.length ? <span className="svp-hist-key is-mem"><i />内存</span> : null}
        <span className="svp-hist-when">近 24h</span>
      </div>
      <svg viewBox={`0 0 ${HIST_W} ${HIST_H}`} preserveAspectRatio="none" aria-hidden="true">
        {cpuSegs.map((seg, i) => (
          <polyline key={`c${i}`} points={seg.join(' ')} fill="none" strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeLinejoin="round" strokeLinecap="round" style={{ stroke: 'var(--color-accent-fill)' }} />
        ))}
        {memSegs.map((seg, i) => (
          <polyline key={`m${i}`} points={seg.join(' ')} fill="none" strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeLinejoin="round" strokeLinecap="round" style={{ stroke: 'var(--lk-info)' }} />
        ))}
      </svg>
    </div>
  )
}

export function ServerDataPanel({ s, used, quotaPct, history }) {
  const cpuPct = s.cpu_percent != null && s.cpu_percent !== '' ? Number(s.cpu_percent) : null
  const memTotal = Number(s.mem_total) || 0
  // FE-02：老 Agent 缺 mem_avail 字段时视为无内存数据（与 CPU 的 null 守卫同口径），
  // memPct=null 后内存环/数值整段不渲染，不再用 memTotal 冒充已用显示假 100%。
  const hasMemAvail = s.mem_avail != null && s.mem_avail !== '' && Number.isFinite(Number(s.mem_avail))
  const memUsed = memTotal > 0 && hasMemAvail ? Math.max(0, memTotal - Number(s.mem_avail)) : 0
  const memPct = memTotal > 0 && hasMemAvail ? Math.round(memUsed * 100 / memTotal) : null
  const load = s.load_milli ? (Number(s.load_milli) / 1000).toFixed(2) : null
  const uptime = fmtUptime(s.uptime_sec)
  const daily = daily7Of(s)
  const lim = Number(s.traffic_limit) || 0
  const barColor = quotaPct >= 90 ? 'linear-gradient(90deg,#D4705F,#BE4F40)' : quotaPct >= 70 ? 'linear-gradient(90deg,#E0B45E,#CE9A3E)' : 'linear-gradient(90deg,#45A869,#2F8F57)'
  return (
    <div className="svp">
      <div className="svp-use">
        <span className="svp-use-lab">用量</span>
        <b className="svp-use-v">{fmtBytes(used)}</b>
        {lim > 0 ? <span className="svp-use-cap">/ {fmtBytes(lim)}</span> : null}
        <b className="svp-pct">{lim > 0 ? `${quotaPct}%` : '不限'}</b>
      </div>
      {lim > 0 ? <div className="svp-bar"><i style={{ width: `${Math.max(quotaPct, used ? 3 : 0)}%`, background: barColor }} /></div> : null}
      {cpuPct != null || memPct != null || uptime || load ? (
        <div className="svp-hw">
          {cpuPct != null && Number.isFinite(cpuPct) ? (
            <span className="svp-hw-it">
              <Ring pct={cpuPct} size={46} tone={ringTone(cpuPct)} />
              <span className="svp-hw-lab"><span>CPU</span><b>{coresText(s.cpu_cores) || '—'}</b></span>
            </span>
          ) : null}
          {memPct != null ? (
            <span className="svp-hw-it">
              <Ring pct={memPct} size={46} tone={ringTone(memPct)} />
              <span className="svp-hw-lab"><span>内存</span><b>{fmtBytes(memUsed)} / {fmtBytes(memTotal)}</b></span>
            </span>
          ) : null}
          <span className="svp-up">
            {uptime ? <b>{uptime}</b> : load ? <b>负载 {load}</b> : null}
            <span>{uptime && load ? `负载 ${load} · ` : ''}同步于 {fmtAgo(s.last_seen)}</span>
          </span>
        </div>
      ) : null}
      {daily ? (
        <div className="svp-daily">
          <Bars7 values={daily.values} />
          {daily.trendPct != null ? (
            <span className={`lk-trend ${daily.trendPct >= 0 ? 'is-up' : 'is-dn'}`}>{daily.trendPct >= 0 ? '↑' : '↓'} {Math.abs(daily.trendPct)}% 环比</span>
          ) : null}
          <span className="svp-today">今日 <b>{fmtBytes(daily.today)}</b></span>
        </div>
      ) : null}
      <ServerHistory points={history} />
    </div>
  )
}

