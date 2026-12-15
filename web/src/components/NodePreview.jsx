import { useEffect, useState } from 'react'
import { Empty, SkeletonRows } from './ui'
import { asArray } from '../lib/safe'
import { api } from '../lib/api'
import { useToast } from './Layout'

// WGDialEditor is the admin side of the per-user WireGuard endpoint
// override ("专属连接地址"): the same clients.wg_dial_host field the user
// edits as "前置地址" on their own nodes page. Saving here changes what
// the user's subscription and .conf point at, effective on next refresh.
function WGDialEditor({ userId, nodes, onSaved }) {
  const toast = useToast()
  const wgNodes = asArray(nodes).filter(n => n.profile === 'wireguard')
  const [values, setValues] = useState({})
  const [busy, setBusy] = useState(0)
  useEffect(() => {
    const init = {}
    for (const n of wgNodes) init[n.id] = n.wg_dial_host || ''
    setValues(init)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nodes])
  if (!userId || !wgNodes.length) return null

  const save = async (n) => {
    setBusy(n.id)
    try {
      await api.put(`/users/${userId}/wg-dial-host`, { inbound_id: n.id, wg_dial_host: (values[n.id] || '').trim() })
      toast(`已保存「${n.name}」的专属连接地址`)
      if (onSaved) onSaved()
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setBusy(0)
    }
  }

  return (
    <div className="mt-4">
      <div className="text-[12px] font-medium text-ink-soft mb-1">WireGuard 专属连接地址</div>
      <p className="text-[12px] text-ink-mut mb-2">
        用户自备前置时填这里（和用户在「我的节点」页填的「前置地址」是同一个设置，互相可见）。
        只填主机/IP 则沿用节点端口，带端口写成 主机:端口；留空保存 = 恢复默认地址。保存后用户刷新订阅即生效。
      </p>
      <div className="flex flex-col gap-2">
        {wgNodes.map(n => (
          <div key={n.id} className="flex items-center gap-2">
            <span className="text-[13px] min-w-0 flex-1 truncate" title={n.name}>{n.name}</span>
            <input
              className="input-field font-mono"
              style={{ maxWidth: 300 }}
              value={values[n.id] ?? ''}
              onChange={e => setValues(v => ({ ...v, [n.id]: e.target.value }))}
              placeholder={n.host ? `${n.host}:${n.port}` : '默认地址'}
              maxLength={270}
            />
            <button type="button" className="btn-ghost h-9" disabled={busy === n.id} onClick={() => save(n)}>
              {busy === n.id ? '保存中…' : '保存'}
            </button>
          </div>
        ))}
      </div>
    </div>
  )
}

export function NodePreviewList({ data, error, loading, userId, onDialSaved }) {
  if (loading) {
    return <div className="card overflow-hidden"><SkeletonRows /></div>
  }
  if (error) {
    return <div className="alert-row is-warn">{error}</div>
  }
  const nodes = asArray(data?.nodes)
  const hidden = asArray(data?.hidden)
  if (!nodes.length && !hidden.length) {
    return <Empty title="没有节点" hint="套餐还没勾选节点或流量中转，或它们都不在订阅里。" />
  }
  return (
    <div>
      {nodes.length ? (
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th>名称</th>
                <th>实例</th>
                <th>地址</th>
                <th>协议</th>
              </tr>
            </thead>
            <tbody>
              {nodes.map(n => (
                <tr key={n.id}>
                  <td className="font-medium">
                    {n.name}
                    {n.line_kind === 'chain' ? <span className="line-tag">中转</span> : null}
                    {n.line_kind === 'traffic' ? <span className="line-tag">流量</span> : null}
                  </td>
                  <td>{n.server_name || '未知实例'}</td>
                  <td className="copy-text">{n.host ? `${n.host}:${n.port}` : '暂无地址'}</td>
                  <td className="text-[12px] text-ink-mut">{n.profile}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <Empty title="没有可用节点" hint="下面是未进订阅的原因。" />
      )}
      <WGDialEditor userId={userId} nodes={nodes} onSaved={onDialSaved} />
      {hidden.length ? (
        <div className="text-[12px] text-ink-mut mt-3 leading-relaxed">
          未进订阅 {hidden.length} 个：{hidden.map(h => `${h.name}（${h.reason}）`).join('、')}
        </div>
      ) : null}
    </div>
  )
}
