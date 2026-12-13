// DataPanel（蓝图组件）：深色数据面板。ServerDataPanel 为 v0.4.6 实例卡的
// ServerPanel 等价抽取（标记与类名逐字不变）；UserDataPanel 为用户卡深炭面板。
import { Bars7, Ring, coresText, daily7Of, fmtUptime, ringTone } from '../../lib/cardBits'
import { fmtAgo, fmtBytes } from '../ui'

export function ServerDataPanel({ s, used, quotaPct }) {
  const cpuPct = s.cpu_percent != null && s.cpu_percent !== '' ? Number(s.cpu_percent) : null
  const memTotal = Number(s.mem_total) || 0
  const memUsed = memTotal > 0 ? Math.max(0, memTotal - (Number(s.mem_avail) || 0)) : 0
  const memPct = memTotal > 0 ? Math.round(memUsed * 100 / memTotal) : null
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
    </div>
  )
}

