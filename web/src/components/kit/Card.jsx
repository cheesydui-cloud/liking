// Card / StatCard（蓝图组件）：通用卡骨架与顶部统计卡。
// 标记与类名与 v0.4.6 精修卡一致（.lk-ecard / .lk-stat），只做组件化封装。
import { Icon } from '../ui'

export function Card({ className = '', children, ...rest }) {
  return (
    <article className={`lk-ecard${className ? ' ' + className : ''}`} {...rest}>
      {children}
    </article>
  )
}

export function StatCard({ label, icon, iconTone = 'is-ink', value, valueTone = '', sub }) {
  return (
    <div className="lk-stat">
      <div className="lk-stat-top">
        <span className="lk-stat-k">{label}</span>
        <span className={`lk-stat-ico ${iconTone}`}><Icon name={icon} size={19} /></span>
      </div>
      <div className={`lk-stat-v${valueTone ? ' ' + valueTone : ''}`}>{value}</div>
      {sub ? <div className="lk-stat-s">{sub}</div> : null}
    </div>
  )
}
