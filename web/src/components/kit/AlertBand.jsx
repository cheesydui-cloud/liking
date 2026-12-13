// AlertBand（蓝图组件）：卡内告警带（时钟偏移 / 可升级 / 未安装等）。
// 标记与 v0.4.6 Servers 页 .lk-band 一致；无告警时用 Placeholder 占同高空位。
import { Icon } from '../ui'

export function AlertBand({ band }) {
  if (!band) return <div className="lk-band-ph" aria-hidden="true" />
  return (
    <div className={`lk-band is-${band.tone}`}>
      <Icon name={band.tone === 'info' ? 'spark' : 'warning'} size={15} />
      <span className="lk-band-msg" title={band.msg}>{band.msg}</span>
      {band.label ? (
        <button type="button" disabled={band.disabled} onClick={band.onClick}>
          {band.icon ? <Icon name={band.icon} size={13} /> : null}{band.label}
        </button>
      ) : null}
    </div>
  )
}
