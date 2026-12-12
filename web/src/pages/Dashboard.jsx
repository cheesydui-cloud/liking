import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../lib/api'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { startPoll } from '../lib/poll'
import { asArray, isAbort } from '../lib/safe'
import { DayBars, Empty, FilterTabs, HourArea, Icon, PageHead, SkeletonRows, fmtBps, fmtBytes } from '../components/ui'
import { alertCardParts } from '../lib/alerts'

function alertItemsOf(d) {
  if (Array.isArray(d.alert_items) && d.alert_items.length) return d.alert_items
  return asArray(d.alerts).map(text => ({ text, to: '/servers', kind: 'warn' }))
}

export default function Dashboard() {
  const [d, setD] = useState(() => peekList('dashboard') ?? null)
  const [err, setErr] = useState('')
  const [range, setRange] = useState('24h')
  const [showAllAlerts, setShowAllAlerts] = useState(false)
  const [health, setHealth] = useState(null)
  useEffect(() => {
    let live = true
    Promise.allSettled([api.get('/certs'), api.get('/backup/summary'), api.get('/settings')]).then(([c, b, st]) => {
      if (!live) return
      setHealth({
        certs: c.status === 'fulfilled' ? asArray(c.value.certs || c.value) : null,
        backup: b.status === 'fulfilled' ? b.value : null,
        telegram: st.status === 'fulfilled' ? !!(st.value.tg_enabled) : null,
      })
    })
    return () => { live = false }
  }, [])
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
  const dayRows = asArray(d.days)
  const todayRow = dayRows[dayRows.length - 1]
  const ydayRow = dayRows[dayRows.length - 2]
  const todayTotal = todayRow ? (Number(todayRow.up) || 0) + (Number(todayRow.down) || 0) : (d.today_bytes || 0)
  const ydayTotal = ydayRow ? (Number(ydayRow.up) || 0) + (Number(ydayRow.down) || 0) : 0
  const deltaPct = ydayTotal > 0 ? Math.round(((todayTotal - ydayTotal) / ydayTotal) * 100) : null
  const certDays = (() => {
    if (!health?.certs?.length) return null
    const exps = health.certs.map(c => Number(c.expires_at || c.not_after || 0)).filter(Boolean)
    if (!exps.length) return null
    return Math.floor((Math.min(...exps) * 1000 - Date.now()) / 86400000)
  })()
  const visibleAlerts = showAllAlerts ? alerts : alerts.slice(0, 5)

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
          <div className="dash-stat-h">当天合计{deltaPct != null ? <span className="kpi-delta"> · 较昨日 {deltaPct >= 0 ? '↑' : '↓'} {Math.abs(deltaPct)}%</span> : null}</div>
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
          <div className="text-[14px] font-semibold">待处理事项（{alerts.length}）</div>
          <div className="alert-grid">
            {visibleAlerts.map((a, i) => {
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
          {alerts.length > 5 ? (
            <button type="button" className="row-act self-start" onClick={() => setShowAllAlerts(v => !v)}>
              {showAllAlerts ? '收起' : `还有 ${alerts.length - 5} 条`}
            </button>
          ) : null}
        </div>
      )}
      {alerts.length === 0 && !showSetup ? (
        <div className="alert-board"><div className="text-[14px] font-semibold">待处理事项</div>
          <div className="text-[13px] text-ink-mut">暂无待处理事项，系统正常。</div>
        </div>
      ) : null}
      <div className="health-grid mt-5" aria-label="系统健康">
        <Link to="/nodes" className="card health-cell">
          <div className="status-card-k">节点</div>
          <div className="status-card-v"><span className={`health-dot ${(d.inbounds || 0) > 0 ? 'is-ok' : 'is-mute'}`} />{d.inbounds ?? 0} 个</div>
        </Link>
        <Link to="/servers" className="card health-cell">
          <div className="status-card-k">实例在线</div>
          <div className="status-card-v"><span className={`health-dot ${(d.servers || 0) === 0 ? 'is-mute' : (d.online || 0) >= (d.servers || 0) ? 'is-ok' : (d.online || 0) > 0 ? 'is-warn' : 'is-fault'}`} />{d.online ?? 0} / {d.servers ?? 0}</div>
        </Link>
        <Link to="/settings?tab=certs" className="card health-cell">
          <div className="status-card-k">证书</div>
          <div className="status-card-v"><span className={`health-dot ${certDays == null ? 'is-mute' : certDays <= 7 ? 'is-fault' : certDays <= 30 ? 'is-warn' : 'is-ok'}`} />{health === null ? '加载中…' : certDays == null ? '暂无证书' : `剩余 ${certDays} 天`}</div>
        </Link>
        <Link to="/settings?tab=backup" className="card health-cell">
          <div className="status-card-k">备份</div>
          <div className="status-card-v"><span className={`health-dot ${health?.backup ? 'is-ok' : 'is-mute'}`} />{health === null ? '加载中…' : health.backup ? `${health.backup.servers ?? 0} 台实例已纳入` : '未检测'}</div>
        </Link>
        <Link to="/settings?tab=telegram" className="card health-cell">
          <div className="status-card-k">Telegram 通知</div>
          <div className="status-card-v"><span className={`health-dot ${health?.telegram ? 'is-ok' : 'is-mute'}`} />{health === null ? '加载中…' : health.telegram ? '已启用' : '未启用'}</div>
        </Link>
      </div>
      {(hasHours || hasDayBars) && (
        <div className="card overflow-hidden mt-5">
          <div className="panel-head">
            <div>流量趋势</div>
            <FilterTabs value={range} onChange={setRange} items={[['24h','24 小时'],['7d','7 天'],['30d','30 天']]} />
          </div>
          <div className="px-4 pt-3 pb-4">
            {range === '24h' ? (hasHours ? <HourArea hours={hours} /> : <Empty title="近 24 小时暂无流量" />)
              : hasDayBars ? <DayBars days={dayRows.slice(range === '7d' ? -7 : -30)} /> : <Empty title="暂无每日流量数据" />}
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
      {d.online === 0 && (d.servers || 0) > 0 && (
        <div className="alert-row is-warn mt-4">
          实例离线时，请确认 Agent 已安装，且能访问面板的 8899 端口。
        </div>
      )}
    </div>
  )
}
