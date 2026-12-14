// DataPanel（蓝图组件）：深色数据面板。ServerDataPanel 为实例卡深炭面板；
// UserDataPanel 为用户卡深炭面板（UserDataPanel.jsx）。
import { memo } from 'react'
import { Bars7, daily7Of } from '../../lib/cardBits'
import { fmtBytes } from '../ui'

// v0.8.2 实例卡改短（用户批准的设计口径）：卡面不再展示 CPU/内存双环与
// 近 24h CPU/内存曲线，面板只保留总用量大数字、配额条、近 7 日流量柱、
// 环比胶囊与今日流量，高度与用户卡看齐。CPU/内存的采集、心跳字段与
// server_metrics_min 落库、/api/servers/metrics 接口都不动，只是卡面不画。
function ServerDataPanelInner({ s, used, quotaPct }) {
  const daily = daily7Of(s)
  const lim = Number(s.traffic_limit) || 0
  const barColor = quotaPct >= 90 ? 'linear-gradient(90deg,#D4705F,#BE4F40)' : quotaPct >= 70 ? 'linear-gradient(90deg,#E0B45E,#CE9A3E)' : 'linear-gradient(90deg,#45A869,#2F8F57)'
  return (
    <div className="svp">
      <div className="svp-use">
        <span className="svp-use-lab">用量</span>
        <span className="svp-use-cap">原始流量</span>
        <b className="svp-use-v">{fmtBytes(used)}</b>
        {lim > 0 ? <span className="svp-use-cap">/ {fmtBytes(lim)}</span> : null}
        <b className="svp-pct">{lim > 0 ? `${quotaPct}%` : '不限'}</b>
      </div>
      {lim > 0 ? <div className="svp-bar"><i style={{ width: `${Math.max(quotaPct, used ? 3 : 0)}%`, background: barColor }} /></div> : null}
      {daily ? (
        <div className="svp-daily">
          <Bars7 values={daily.values} />
          {daily.trendPct != null ? (
            <span className={`lk-trend ${daily.trendPct >= 0 ? 'is-up' : 'is-dn'}`}>{daily.trendPct >= 0 ? '↑' : '↓'} {Math.abs(daily.trendPct)}% 较昨日</span>
          ) : null}
          <span className="svp-today">今日 <b>{fmtBytes(daily.today)}</b></span>
        </div>
      ) : null}
    </div>
  )
}


// v0.11.0 #18: memoized with a comparator over exactly the fields the
// panel renders (the server object itself is a fresh JSON object on
// every poll, so default shallow compare would never hit).
export const ServerDataPanel = memo(ServerDataPanelInner, (a, b) =>
  a.used === b.used &&
  a.quotaPct === b.quotaPct &&
  Number(a.s?.traffic_limit || 0) === Number(b.s?.traffic_limit || 0) &&
  daily7Of(a.s) === daily7Of(b.s))
