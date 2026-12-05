import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../lib/api'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { startPoll } from '../lib/poll'
import { asArray, isAbort } from '../lib/safe'
import { serverStatus } from '../lib/status'
import { Badge, DayBars, Empty, HourArea, Icon, LineStatus, PageHead, SkeletonRows, fmtAgo, fmtBps, fmtBytes, machineTone } from '../components/ui'
import { alertCardParts } from '../lib/alerts'

function alertItemsOf(d) {
  if (Array.isArray(d.alert_items) && d.alert_items.length) return d.alert_items
  return asArray(d.alerts).map(text => ({ text, to: '/servers', kind: 'warn' }))
}

const STATUS_RANK = { 在线: 0, 故障: 1, 离线: 2, 未安装: 3 }

// 只做展示排序，不改动 listCache 里的原始顺序
function sortValue(s, key) {
  switch (key) {
    case 'name': return String(s.name || '')
    case 'host': return String(s.public_host || '')
    case 'status': return STATUS_RANK[serverStatus(s)] ?? 9
    case 'up': return Number(s.net_up_bps) || 0
    case 'down': return Number(s.net_down_bps) || 0
    case 'used': return (Number(s.used_up) || 0) + (Number(s.used_down) || 0)
    case 'seen': return Number(s.last_seen) || 0
    default: return 0
  }
}

function SortMark({ active, dir }) {
  return (
    <svg className={`sort-mark${active ? ' is-on' : ''}`} width="8" height="13" viewBox="0 0 8 13" aria-hidden="true">
      <path d="M4 1.2 6.7 4.6H1.3z" fill="currentColor" opacity={active && dir < 0 ? 1 : 0.32} />
      <path d="M4 11.8 1.3 8.4h5.4z" fill="currentColor" opacity={active && dir > 0 ? 1 : 0.32} />
    </svg>
  )
}

export default function Dashboard() {
  const [d, setD] = useState(() => peekList('dashboard') ?? null)
  const [err, setErr] = useState('')
  const [sort, setSort] = useState({ key: '', dir: 1 })
  useEffect(() => startPoll(async (signal) => {
    try {
      const data = await api.get('/dashboard', signal)
      const g = cacheGen()
      putList('dashboard', data, g)
      if (data.server_list != null) putList('servers', asArray(data.server_list), g)
      setD(data)
      setErr('')
    } catch (e) {
      if (isAbort(e)) return
      setErr(e.message)
      throw e
    }
  }, 5000), [])
  if (!d && err) return <div className="alert-row is-fault">{err}</div>
  if (!d) return <div className="card"><SkeletonRows /></div>

  // 严重的排前面：告警一多，先看到会掉线的那几个
  const alerts = alertItemsOf(d)
    .map(a => ({ a, fault: !!alertCardParts(a).fault }))
    .sort((x, y) => Number(y.fault) - Number(x.fault))
    .map(x => x.a)
  const serverRows = (() => {
    const list = asArray(d.server_list)
    if (!sort.key) return list
    const dir = sort.dir
    return [...list].sort((a, b) => {
      const x = sortValue(a, sort.key)
      const y = sortValue(b, sort.key)
      if (typeof x === 'string' || typeof y === 'string') {
        return String(x).localeCompare(String(y), 'zh-Hans-CN') * dir
      }
      return (x - y) * dir
    })
  })()
  const pickSort = (key) => setSort(s => (s.key === key ? { key, dir: -s.dir } : { key, dir: 1 }))
  const steps = [
    { n: 1, t: '添加实例', to: '/servers', done: (d.servers || 0) > 0 },
    { n: 2, t: '安装 Agent', hint: '复制命令，在机器上以 root 执行', done: (d.online || 0) > 0 },
    { n: 3, t: '等 Agent 在线', done: (d.online || 0) > 0 },
    { n: 4, t: '增加节点', to: '/nodes', done: (d.inbounds || 0) > 0 },
    { n: 5, t: '建套餐并勾节点', to: '/packages', done: (d.packages || 0) > 0 },
    { n: 6, t: '开用户，复制订阅', to: '/users', done: (d.members || 0) > 0 },
  ]
  const next = steps.find(s => !s.done)
  const showSetup = (d.members || 0) === 0
  const hours = asArray(d.hours)
  const hasHours = hours.some(x => (x.up || 0) + (x.down || 0) > 0)
  const hasDayBars = asArray(d.days).some(x => (x.up || 0) + (x.down || 0) > 0)
  const showServers = (d.servers || 0) > 0 || !showSetup

  return (
    <div>
      <PageHead title="总览" />
      {err ? <div className="alert-row is-fault mb-4">{err}</div> : null}
      <div className="dash-stats">
        <Link to="/traffic" className="dash-stat">
          <div className="dash-stat-k">计费</div>
          <div className="dash-stat-v">{fmtBytes(d.used_bytes || 0)}</div>
          <div className="dash-stat-h">用户已用</div>
        </Link>
        <Link to="/traffic" className="dash-stat">
          <div className="dash-stat-k">今日</div>
          <div className="dash-stat-v">{fmtBytes(d.today_bytes || 0)}</div>
          <div className="dash-stat-h">当天合计</div>
        </Link>
        <Link to="/traffic" className="dash-stat">
          <div className="dash-stat-k">本月</div>
          <div className="dash-stat-v">{fmtBytes(d.month_bytes || 0)}</div>
          <div className="dash-stat-h">1 日起算</div>
        </Link>
        <Link to="/users" className="dash-stat">
          <div className="dash-stat-k">用户</div>
          <div className="dash-stat-v">{d.members ?? d.users ?? 0}</div>
          <div className="dash-stat-h">不含管理员</div>
        </Link>
        <div className="dash-stat is-live">
          <div className="dash-stat-k">实时</div>
          <div className="dash-stat-live">
            <span className="speed-up">↑ {fmtBps(d.nic_up_bps || 0)}</span>
            <span className="speed-down">↓ {fmtBps(d.nic_down_bps || 0)}</span>
          </div>
          <div className="dash-stat-h">全部用户节点</div>
        </div>
      </div>
      {alerts.length > 0 && (
        <div className="alert-board">
          <div className="text-[14px] font-semibold">报警</div>
          <div className="alert-grid">
            {alerts.map((a, i) => {
              const card = alertCardParts(a)
              return (
                <Link
                  key={`${card.to}-${card.text}-${i}`}
                  to={card.to}
                  className={`alert-card ${card.fault ? 'is-fault' : 'is-warn'}`}
                  title={card.text}
                >
                  <div className="alert-card-k">
                    <span>{card.scope}</span>
                    <span className={`alert-card-tone ${card.fault ? 'is-fault' : 'is-warn'}`}>{card.tone}</span>
                  </div>
                  <div className="alert-card-name">{card.name}</div>
                  {card.reason ? <div className="alert-card-reason">{card.reason}</div> : null}
                </Link>
              )
            })}
          </div>
        </div>
      )}
      {hasHours && (
        <div className="mt-5">
          <HourArea hours={hours} />
        </div>
      )}
      {hasDayBars && (
        <div className="card overflow-hidden mt-5">
          <div className="panel-head">
            <div>近 30 日</div>
            <Link to="/traffic" className="btn-ghost h-8">明细</Link>
          </div>
          <div className="px-4 pt-3 pb-4">
            <DayBars days={d.days} />
          </div>
        </div>
      )}
      {showSetup ? (
        <div className="setup-list">
          <div className="text-[14px] font-semibold mb-1">开始使用</div>
          <p className="text-[13px] text-ink-mut mb-2">按顺序做完就能给用户发订阅。</p>
          {steps.map(s => (
            <div key={s.n} className={`setup-step ${s.done ? 'is-done' : (next && next.n === s.n ? 'is-now' : '')}`}>
              <div className="setup-n" aria-hidden="true">{s.done ? <Icon name="check" size={12} /> : s.n}</div>
              <div className="min-w-0 flex-1">
                <div className="text-[14px] font-medium">{s.t}</div>
                {s.hint ? <div className="text-[12px] text-ink-mut mt-0.5">{s.hint}</div> : null}
              </div>
              {!s.done && s.to && next && next.n === s.n ? (
                <Link to={s.to} className="btn-primary h-8 shrink-0">去做</Link>
              ) : null}
            </div>
          ))}
        </div>
      ) : null}
      {showServers ? (
      <div className="card overflow-hidden mt-5">
        <div className="panel-head">
          <div>实例</div>
          <Link to="/servers" className="btn-ghost h-8">管理</Link>
        </div>
        {asArray(d.server_list).length === 0 ? (
          <Empty title="还没有实例" hint="添加一台实例，复制一键安装命令，在机器上以 root 执行。" action={<Link to="/servers" className="btn-primary">去添加</Link>} />
        ) : (
          <>
          <div className="hidden md:block table-wrap">
            <table className="data">
              <thead><tr>
                <th><button type="button" className="th-sort" onClick={() => pickSort('name')}>名称<SortMark active={sort.key === 'name'} dir={sort.dir} /></button></th>
                <th><button type="button" className="th-sort" onClick={() => pickSort('host')}>地址<SortMark active={sort.key === 'host'} dir={sort.dir} /></button></th>
                <th><button type="button" className="th-sort" onClick={() => pickSort('status')}>状态<SortMark active={sort.key === 'status'} dir={sort.dir} /></button></th>
                <th><button type="button" className="th-sort" onClick={() => pickSort('up')}>上行<SortMark active={sort.key === 'up'} dir={sort.dir} /></button></th>
                <th><button type="button" className="th-sort" onClick={() => pickSort('down')}>下行<SortMark active={sort.key === 'down'} dir={sort.dir} /></button></th>
                <th><button type="button" className="th-sort" onClick={() => pickSort('used')}>已用<SortMark active={sort.key === 'used'} dir={sort.dir} /></button></th>
                <th><button type="button" className="th-sort" onClick={() => pickSort('seen')}>心跳<SortMark active={sort.key === 'seen'} dir={sort.dir} /></button></th>
              </tr></thead>
              <tbody>
                {serverRows.map(s => (
                  <tr key={s.id} className={machineTone(s)}>
                    <td className="font-medium">{s.name}</td>
                    <td className="copy-text">{s.public_host || '—'}</td>
                    <td>
                      <LineStatus status={serverStatus(s)} />
                      {s.last_error ? <Badge tone="danger" className="ml-2">下发失败</Badge> : null}
                      {s.needs_reinstall ? <Badge tone="warn" className="ml-2">需重装</Badge>
                        : s.needs_upgrade ? <Badge tone="warn" className="ml-2">可升级</Badge> : null}
                      {s.over_quota ? <Badge tone="danger" className="ml-2">流量已满</Badge> : null}
                    </td>
                    <td className="tabular-nums text-[12px] whitespace-nowrap font-mono speed-up">{s.online ? fmtBps(s.net_up_bps) : '—'}</td>
                    <td className="tabular-nums text-[12px] whitespace-nowrap font-mono speed-down">{s.online ? fmtBps(s.net_down_bps) : '—'}</td>
                    <td className="tabular-nums text-[12px] whitespace-nowrap font-mono">
                      {fmtBytes((s.used_up || 0) + (s.used_down || 0))}
                      {s.traffic_limit ? ` / ${fmtBytes(s.traffic_limit)}` : ''}
                    </td>
                    <td className="text-[12px] text-ink-mut whitespace-nowrap font-mono">{fmtAgo(s.last_seen)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="md:hidden divide-y" style={{ borderColor: 'var(--color-line-soft)' }}>
            {serverRows.map(s => (
              <div key={s.id} className={`stack-row px-3.5 py-3 ${machineTone(s)}`}>
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="font-medium">{s.name}</div>
                    <div className="copy-text mt-0.5">{s.public_host || '—'}</div>
                  </div>
                  <div className="shrink-0 text-right">
                    <LineStatus status={serverStatus(s)} />
                    {s.last_error ? <Badge tone="danger" className="ml-1">下发失败</Badge> : null}
                    {s.needs_reinstall ? <Badge tone="warn" className="ml-1">需重装</Badge>
                      : s.needs_upgrade ? <Badge tone="warn" className="ml-1">可升级</Badge> : null}
                    {s.over_quota ? <Badge tone="danger" className="ml-1">流量已满</Badge> : null}
                  </div>
                </div>
                <div className="text-[12px] text-ink-mut mt-1.5 font-mono">
                  <span className="speed-up">↑ {s.online ? fmtBps(s.net_up_bps) : '—'}</span>
                  {' · '}
                  <span className="speed-down">↓ {s.online ? fmtBps(s.net_down_bps) : '—'}</span>
                  {' · '}
                  {fmtBytes((s.used_up || 0) + (s.used_down || 0))}{s.traffic_limit ? ` / ${fmtBytes(s.traffic_limit)}` : ''}
                </div>
                <div className="text-[12px] text-ink-mut mt-0.5 font-mono">{fmtAgo(s.last_seen)}</div>
              </div>
            ))}
          </div>
          </>
        )}
      </div>
      ) : null}
      {d.online === 0 && (d.servers || 0) > 0 && (
        <div className="alert-row is-warn mt-4">
          实例离线时，请确认 Agent 已安装，且能访问面板的 8899 端口。
        </div>
      )}
    </div>
  )
}
