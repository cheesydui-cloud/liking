import { memo } from 'react'
// UserDataPanel（蓝图组件 DataPanel 的用户变体）。
// v0.15.7 方向 A 定稿：卡面流量区只留一条进度条 + 总流量/已用/剩余三个数字；
// 环形图、百分比大字、环比、近 7 日迷你柱不再上卡面（详情抽屉里仍有全量数据）。
// 条色口径（用户定）：正常绿、用量 ≥80% 橙、用尽或已到期红、停用灰。
function UserDataPanelInner({ used, cap, pct, disabled, expired }) {
  const gib = 1073741824
  const unit = cap >= gib || used >= gib ? { d: gib, label: 'GB', dec: 2 } : { d: 1048576, label: 'MB', dec: 1 }
  const f = b => (Math.max(0, b) / unit.d).toFixed(unit.dec)
  const exhausted = cap > 0 && used >= cap
  const barBg = disabled
    ? '#C3C9D1'
    : (expired || exhausted)
      ? 'linear-gradient(90deg,#D4705F,#BE4F40)'
      : pct >= 80
        ? 'linear-gradient(90deg,#E0B45E,#CE9A3E)'
        : 'linear-gradient(90deg,#45A869,#2F8F57)'
  return (
    <div className="uc-panel">
      {cap > 0 ? (
        <div className="uc-bar"><i style={{ width: `${Math.min(100, Math.max(0, pct))}%`, background: barBg }} /></div>
      ) : null}
      <div className="uc-nums">
        <div><span>总流量</span><b>{cap > 0 ? f(cap) : '不限'}</b></div>
        <div><span>已用</span><b>{f(used)} {unit.label}</b></div>
        <div><span>剩余</span><b>{cap > 0 ? f(cap - used) : '不限'}</b></div>
      </div>
    </div>
  )
}

// v0.11.0 #18: memoized — props are scalars, so unchanged users skip
// re-rendering the panel on polls.
export const UserDataPanel = memo(UserDataPanelInner)
