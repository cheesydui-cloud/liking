import { protoShort } from '../lib/forwards'
import { fmtBytes } from './ui'

export function periodBytes(n) {
  return (Number(n?.period_up) || 0) + (Number(n?.period_down) || 0)
}

export function lifeBytes(n) {
  return (Number(n?.used_up) || 0) + (Number(n?.used_down) || 0)
}

// v0.10.0 门户卡（设计稿 portal-design-proposal 节点页）：状态/协议胶囊行、
// 近 14 日大数字、上/下行两列、累计 + 橙色复制钮；星标 44px 热区。
export function NodeCard({ n, starBusy, onStar, onCopy, extra, dim }) {
  const online = !!n.server_online
  const addr = n.host ? `${n.host}:${n.port}` : '暂无地址'
  const starred = !!n.starred
  return (
    <div className={`mp-card mp-ncard${dim ? ' is-dim' : ''}`}>
      <div className="mp-ntop">
        <div className="min-w-0 flex-1">
          <div className="mp-nm truncate" title={n.name}>{n.name}</div>
          <div className="mp-tags">
            <span className={`mp-pill ${online ? 'is-ok' : 'is-off'}`}><i aria-hidden="true" />{online ? '在线' : '离线'}</span>
            <span className="mp-pill is-proto">{protoShort(n.profile) || '未知协议'}</span>
            {n.line_kind === 'chain' ? <span className="mp-pill is-relay">中转</span> : null}
            {n.line_kind === 'traffic' ? <span className="mp-pill is-relay">流量</span> : null}
          </div>
        </div>
        {onStar ? (
          <button
            type="button"
            className={`mp-star${starred ? ' is-on' : ''}`}
            disabled={starBusy}
            onClick={() => onStar(n)}
            aria-label={starred ? '取消常用' : '标为常用'}
            title={starred ? '取消常用' : '常用，进订阅'}
          >
            {starred ? '★' : '☆'}
          </button>
        ) : null}
      </div>
      <div className="mp-addr" title={addr}>{addr}</div>
      <div className="mp-big">{fmtBytes(periodBytes(n))}<small>近 14 日</small></div>
      <div className="mp-metrics">
        <div><span>上行</span><b>{fmtBytes(n.period_up || 0)}</b></div>
        <div><span>下行</span><b>{fmtBytes(n.period_down || 0)}</b></div>
      </div>
      <div className="mp-nfoot">
        <span className="mp-total">累计 <b>{fmtBytes(lifeBytes(n))}</b></span>
        {extra}
        {onCopy ? (
          <button type="button" className="mp-copy" disabled={!n.uri && !n.conf} onClick={() => onCopy(n)}>
            {n.profile === 'wireguard' ? '复制配置' : '复制'}
          </button>
        ) : null}
      </div>
    </div>
  )
}
