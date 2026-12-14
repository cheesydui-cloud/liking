import { memo } from 'react'
// UserDataPanel（蓝图组件 DataPanel 的用户变体）：v0.4.6 用户卡深炭面板等价抽取。
function DarkRing({ pct, color }) {
  const r = 33
  const c = 2 * Math.PI * r
  const clamped = Math.min(100, Math.max(0, pct))
  return (
    <span className="uc-ring" aria-hidden="true">
      <svg width="80" height="80" viewBox="0 0 80 80">
        <circle cx="40" cy="40" r={r} fill="none" stroke="rgba(255,255,255,.09)" strokeWidth="6" />
        <circle cx="40" cy="40" r={r} fill="none" stroke={color} strokeWidth="6" strokeLinecap="round" strokeDasharray={c} strokeDashoffset={c * (1 - clamped / 100)} />
      </svg>
      <span className="uc-rv"><b>{Math.round(clamped)}%</b><span>已用</span></span>
    </span>
  )
}
// 深炭数据面板：环 + 已用/总量/剩余 + 进度条 + 环比 + 近 7 日迷你柱。
// 数据口径：daily 来自后端 traffic_daily 逐日聚合（daily7Of 归一），无记录就明说无记录，不编数。
function UserDataPanelInner({ used, cap, pct, disabled, daily }) {
  const gib = 1073741824
  const unit = cap >= gib || used >= gib ? { d: gib, label: 'GB', dec: 2 } : { d: 1048576, label: 'MB', dec: 1 }
  const f = b => (Math.max(0, b) / unit.d).toFixed(unit.dec)
  const ringColor = disabled ? '#878D96' : pct >= 90 ? '#D4705F' : pct >= 70 ? '#DFAF5E' : '#45A869'
  const barGrad = disabled ? '#878D96' : pct >= 90 ? 'linear-gradient(90deg,#D4705F,#BE4F40)' : pct >= 70 ? 'linear-gradient(90deg,#E0B45E,#CE9A3E)' : 'linear-gradient(90deg,#45A869,#2F8F57)'
  const vals = daily ? daily.values : [0, 0, 0, 0, 0, 0, 0]
  const max = Math.max(...vals, 1)
  return (
    <div className="uc-panel">
      {cap > 0 ? (
        <DarkRing pct={pct} color={ringColor} />
      ) : (
        <span className="uc-ring" aria-hidden="true">
          <span className="uc-rv"><b style={{ fontSize: 'var(--fs-card-title)' }}>不限</b><span>流量</span></span>
        </span>
      )}
      <div className="uc-p-right">
        <div className="uc-nums">
          <div><span>已用</span><b>{f(used)} {unit.label}</b></div>
          <div><span>总量</span><b>{cap > 0 ? f(cap) : '不限'}</b></div>
          <div><span>剩余</span><b>{cap > 0 ? f(cap - used) : '不限'}</b></div>
        </div>
        {cap > 0 ? <div className="uc-bar"><i style={{ width: `${Math.min(100, Math.max(0, pct))}%`, background: barGrad }} /></div> : null}
        <div className="uc-p-foot">
          {daily && daily.trendPct != null ? (
            <span className={`uc-trend ${daily.trendPct >= 0 ? 'is-up' : 'is-dn'}`}>{daily.trendPct >= 0 ? '↑' : '↓'} 环比 {Math.abs(daily.trendPct)}%</span>
          ) : (
            <span className="uc-trend is-none">{daily ? '环比 —' : '近 7 日无记录'}</span>
          )}
          <span className="uc-mini-wrap">
            <span className="uc-mini" aria-hidden="true">
              {vals.map((v, i) => (
                <i key={i} className={v > 0 ? '' : 'is-dim'} style={{ height: `${Math.max(15, Math.round((v / max) * 100))}%` }} />
              ))}
            </span>
            <span className="uc-mini-lab">近 7 日用量</span>
          </span>
        </div>
      </div>
    </div>
  )
}

// v0.11.0 #18: memoized — props are scalars plus the content-cached
// daily7 object, so unchanged users skip re-rendering the panel on polls.
export const UserDataPanel = memo(UserDataPanelInner)
