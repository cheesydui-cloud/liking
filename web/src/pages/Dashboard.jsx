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

function Spark({ values, tone = 'up' }) {
  const vals = values.filter(v => Number.isFinite(v))
  if (vals.length < 2) return <svg className="kpi-spark" viewBox="0 0 120 28" preserveAspectRatio="none" aria-hidden="true"><path d="M0 24 L120 24" /></svg>
  const max = Math.max(...vals, 1)
  const pts = vals.map((v, i) => `${(i / (vals.length - 1)) * 120},${26 - (v / max) * 22}`).join(' ')
  return (
    <svg className={`kpi-spark is-${tone}`} viewBox="0 0 120 28" preserveAspectRatio="none" aria-hidden="true">
      <polygon points={`0,28 ${pts} 120,28`} />
      <polyline points={pts} />
    </svg>
  )
}

export default function Dashboard() {
  const [d, setD] = useState(() => peekList('dashboard') ?? null)
  const [err, setErr] = useState('')
  const [range, setRange] = useState('24h')
  const [showAllAlerts, setShowAllAlerts] = useState(false)
  const [health, setHealth] = useState(null)
  // 待办「标记已处理」：服务端按指纹消音（多设备一致），本地集合只做即时隐藏，
  // 下一轮轮询由服务端过滤结果为准。已处理列表从 /api/todos/dismissals 拉当天记录。
  const [dismissedLocal, setDismissedLocal] = useState(() => new Set())
  const [showDismissed, setShowDismissed] = useState(false)
  const [dismissedList, setDismissedList] = useState([])
  const dismissTodo = async (t) => {
    if (!t.fingerprint) return
    try {
      await api.post('/todos/dismiss', { key: t.key, fingerprint: t.fingerprint, title: t.title, text: t.text })
      setDismissedLocal(prev => new Set(prev).add(t.fingerprint))
    } catch { /* 标记失败不隐藏，下一轮轮询仍会显示 */ }
  }
  const toggleDismissed = async () => {
    const next = !showDismissed
    setShowDismissed(next)
    if (next) {
      try {
        const res = await api.get('/todos/dismissals')
        setDismissedList(asArray(res.dismissals))
      } catch { setDismissedList([]) }
    }
  }
  const restoreTodo = async (it) => {
    try {
      await api.post('/todos/restore', { key: it.rule_key, fingerprint: it.fingerprint })
      setDismissedList(prev => prev.filter(x => x.fingerprint !== it.fingerprint))
      setDismissedLocal(prev => { const s = new Set(prev); s.delete(it.fingerprint); return s })
    } catch { /* 恢复失败保持列表不变 */ }
  }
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
  const sparkVals = dayRows.slice(-14).map(x => (Number(x.up) || 0) + (Number(x.down) || 0))
  const now = new Date()
  const hhmm = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}`
  const instPct = (d.servers || 0) > 0 ? Math.round(((d.online || 0) / d.servers) * 100) : null
  // 节点数与节点页同口径（后端 panel_inbounds 已按 isPanelNode 计数）；
  // 老后端没有该字段时回退全部入站数。
  const panelInbounds = d.panel_inbounds ?? d.inbounds ?? 0
  const todoGroups = (() => {
    const m = new Map()
    for (const a of alerts) { const c = alertCardParts(a); const k = c.reason || c.tone; if (!m.has(k)) m.set(k, { label: k, count: 0, fault: c.fault, to: c.to }); m.get(k).count++ }
    return [...m.values()].sort((a, b) => Number(b.fault) - Number(a.fault)).slice(0, 4)
  })()
  // 值班台待办：优先读后端 d.todos（契约 {key, level, title, count, text, to, names?}）；
  // 字段缺失（老后端）时回退现有 alert_items 分组逻辑，生成同形态条目，不报错。
  const TODO_LEVELS = [
    { level: 'p0', label: 'P0', pill: 'pill-danger' },
    { level: 'p1', label: 'P1', pill: 'pill-warn' },
    { level: 'p2', label: 'P2', pill: 'pill-mute' },
  ]
  const todoItems = (() => {
    if (Array.isArray(d.todos)) {
      return asArray(d.todos).filter(t => t && typeof t === 'object').map((t, i) => ({
        key: t.key || `todo-${i}`,
        level: TODO_LEVELS.some(l => l.level === t.level) ? t.level : 'p2',
        title: t.title || '',
        count: t.count,
        text: t.text || t.title || '',
        to: t.to || '/',
        names: asArray(t.names).map(String),
        fingerprint: t.fingerprint || '',
      })).filter(t => !t.fingerprint || !dismissedLocal.has(t.fingerprint))
    }
    return todoGroups.map((g, i) => ({
      key: `fb-${i}`,
      level: g.fault ? 'p0' : 'p1',
      title: g.label,
      count: g.count,
      text: `${g.label} ${g.count} 条`,
      to: g.to,
      names: [],
    }))
  })()
  const todoByLevel = TODO_LEVELS
    .map(l => ({ ...l, items: todoItems.filter(t => t.level === l.level) }))
    .filter(g => g.items.length)
  const showAllGood = !todoItems.length && !alerts.length

  return (
    <div className="dash-v2">
      <PageHead title="总览 · 值班台" desc={`数据概览 · 更新于 ${hhmm}`}
        actions={<Link to="/servers" className="btn-primary"><Icon name="plus" size={17} /> 新建实例</Link>} />
      {err ? <div className="alert-row is-fault mb-4">{err}</div> : null}
      <div className="card dash-panel" style={{ marginBottom: 22 }}>
        <div className="dash-panel-head">
          <div className="dash-panel-title">待处理事项</div>
          <span className="dash-panel-note">{todoItems.length ? `${todoItems.length} 项待处理` : '一切正常'}</span>
          <button type="button" className="row-act" style={{ marginLeft: 10 }} onClick={toggleDismissed}>{showDismissed ? '收起已处理' : '已处理'}</button>
        </div>
        {showDismissed ? (
          <div className="todo-rows" style={{ marginBottom: 8 }}>
            {dismissedList.length ? dismissedList.map(it => (
              <div key={it.fingerprint} className="todo-row">
                <span className="pill pill-mute">已处理</span>
                <span className="todo-text">{it.text || it.title}</span>
                <button type="button" className="row-act" onClick={() => restoreTodo(it)}>恢复</button>
              </div>
            )) : <div className="dash-empty">今天还没有标记已处理的事项。</div>}
          </div>
        ) : null}
        {todoItems.length ? (
          <div className="todo-rows">
            {todoByLevel.map(g => (
              <div key={g.level}>
                {g.items.map(t => (
                  <div key={t.key} className="todo-row"
                    style={g.level === 'p0' ? { boxShadow: 'inset 4px 0 0 #DC2626', background: '#FEF2F2', paddingLeft: 14, borderRadius: 6 } : undefined}>
                    <Link to={t.to} style={{ display: 'flex', alignItems: 'center', gap: 14, flex: 1, minWidth: 0, textDecoration: 'none', color: 'inherit' }}>
                      <span className={`pill ${g.pill}`}>{g.label}{t.title ? ` · ${t.title}` : ''}</span>
                      <span className="todo-text">{t.text}{t.names.length ? <span className="text-ink-mut">（{t.names.join('、')}）</span> : null}</span>
                      {t.count != null && t.count !== '' ? <span className="health-num">{t.count}</span> : null}
                      <span className="todo-chev">›</span>
                    </Link>
                    {t.fingerprint ? (
                      <button type="button" className="row-act" title="标记后本条不再显示；有新对象命中同一规则时会重新出现" onClick={() => dismissTodo(t)}>标记已处理</button>
                    ) : null}
                  </div>
                ))}
              </div>
            ))}
          </div>
        ) : showAllGood ? (
          <div className="health-row" style={{ borderBottom: 0 }}>
            <span className="pill pill-ok"><Icon name="check" size={13} /> 一切正常</span>
            <span className="health-name">实例、节点与用户都在正常运行，暂无需要处理的事项。</span>
            <span className="health-dot is-ok" />
          </div>
        ) : (
          <div className="dash-empty">暂无待处理事项。</div>
        )}
      </div>
      <div className="kpi-grid">
        <Link to="/traffic" className="kpi-card">
          <div className="kpi-k"><Icon name="bars" size={17} /> 计费流量</div>
          <div className="kpi-v">{fmtBytes(d.used_bytes || 0)}</div>
          <div className="kpi-sub">用户已用 · 实时 ↑ {fmtBps(d.nic_up_bps || 0)} ↓ {fmtBps(d.nic_down_bps || 0)}</div>
          <Spark values={sparkVals} tone="up" />
        </Link>
        <Link to="/traffic" className="kpi-card">
          <div className="kpi-k"><Icon name="link" size={17} /> 今日流量</div>
          <div className="kpi-v">{fmtBytes(d.today_bytes || 0)}</div>
          <div className={`kpi-sub ${deltaPct != null ? (deltaPct >= 0 ? 'is-up' : 'is-down') : ''}`}>{deltaPct != null ? `${deltaPct >= 0 ? '+' : ''}${deltaPct}% 较昨日` : '当天合计'}</div>
          <Spark values={sparkVals} tone={deltaPct != null && deltaPct < 0 ? 'down' : 'up'} />
        </Link>
        <Link to="/traffic" className="kpi-card">
          <div className="kpi-k"><Icon name="calendar" size={17} /> 本月流量</div>
          <div className="kpi-v">{fmtBytes(d.month_bytes || 0)}</div>
          <div className="kpi-sub">1 日起算</div>
          <Spark values={sparkVals} tone="up" />
        </Link>
        <Link to="/users" className="kpi-card">
          <div className="kpi-k"><Icon name="users" size={17} /> 用户</div>
          <div className="kpi-v">{d.members ?? d.users ?? 0}</div>
          <div className="kpi-sub is-warn">不含管理员 · 节点 {panelInbounds} 个</div>
          <Spark values={sparkVals} tone="warn" />
        </Link>
      </div>

      <div className="dash-cols">
        <div className="card dash-panel">
          <div className="dash-panel-head">
            <div className="dash-panel-title">流量趋势</div>
            <FilterTabs value={range} onChange={setRange} items={[['24h','24小时'],['7d','7天'],['30d','30天']]} />
          </div>
          <div className="dash-panel-body">
            {range === '24h' ? (hasHours ? <HourArea hours={hours} /> : <Empty title="近 24 小时暂无流量" />)
              : hasDayBars ? <DayBars days={dayRows.slice(range === '7d' ? -7 : -30)} /> : <Empty title="暂无每日流量数据" />}
          </div>
        </div>
        <div className="card dash-panel">
          <div className="dash-panel-head"><div className="dash-panel-title">系统健康</div><Icon name="refresh" size={18} className="text-ink-mut" /></div>
          <div className="health-rows">
            <Link to="/nodes" className="health-row"><span className="health-dot is-ok" /><span className="health-name">节点总数</span><span className="health-num">{panelInbounds}</span><span className="pill pill-ok">{panelInbounds} 个</span></Link>
            <Link to="/servers" className="health-row"><span className={`health-dot ${instPct === 100 ? 'is-ok' : instPct ? 'is-warn' : 'is-fault'}`} /><span className="health-name">实例在线</span><span className="health-num">{d.online ?? 0}/{d.servers ?? 0}</span><span className={`pill ${instPct === 100 ? 'pill-ok' : 'pill-warn'}`}>{instPct == null ? '暂无' : `${instPct}%`}</span></Link>
            <Link to="/settings?tab=certs" className="health-row"><span className={`health-dot ${certDays == null ? 'is-mute' : certDays <= 30 ? 'is-warn' : 'is-ok'}`} /><span className="health-name">{certDays == null ? '证书' : `证书 ${certDays} 天后到期`}</span><span className="health-num" /><span className={`pill ${certDays == null ? 'pill-mute' : certDays <= 30 ? 'pill-warn' : 'pill-ok'}`}>{health === null ? '加载中' : certDays == null ? '暂无证书' : certDays <= 30 ? '即将到期' : '正常'}</span></Link>
            <Link to="/settings?tab=backup" className="health-row"><span className={`health-dot ${health?.backup ? 'is-ok' : 'is-mute'}`} /><span className="health-name">最近备份</span><span className="health-num">{health?.backup ? `${health.backup.servers ?? 0} 台` : ''}</span><span className={`pill ${health?.backup ? 'pill-ok' : 'pill-mute'}`}>{health === null ? '加载中' : health.backup ? '成功' : '未检测'}</span></Link>
            <Link to="/settings?tab=telegram" className="health-row"><span className={`health-dot ${health?.telegram ? 'is-ok' : 'is-mute'}`} /><span className="health-name">Telegram 通知</span><span className="health-num" /><span className={`pill ${health?.telegram ? 'pill-ok' : 'pill-mute'}`}>{health === null ? '加载中' : health.telegram ? '已启用' : '未启用'}</span></Link>
          </div>
        </div>
      </div>

      <div className="card dash-panel" style={{ marginBottom: 22 }}>
        <div className="dash-panel-head"><div className="dash-panel-title">最近告警</div>{alerts.length > 5 ? <button type="button" className="dash-panel-link" onClick={() => setShowAllAlerts(v => !v)}>{showAllAlerts ? '收起' : '查看全部'}</button> : null}</div>
        <div className="recent-rows">
          {visibleAlerts.length ? visibleAlerts.map((a, k) => {
            const card = alertCardParts(a)
            return (
              <Link key={`${card.to}-${card.text}-${k}`} to={card.to} className={`recent-row ${card.fault ? 'is-fault' : 'is-warn'}`} title={card.text}>
                <div className="recent-main">
                  <div className="recent-title">{card.name}{card.reason ? ` ${card.reason}` : ''}</div>
                  <div className="recent-meta">{card.scope}</div>
                </div>
                <span className={`pill ${card.fault ? 'pill-danger' : 'pill-warn'}`}>{card.tone}</span>
              </Link>
            )
          }) : <div className="dash-empty">暂无告警。</div>}
        </div>
      </div>
      {showSetup ? (
        <div className="setup-list card dash-panel mt-5">
          <div className="dash-panel-title mb-1">开始使用</div>
          <p className="text-[14px] text-ink-mut mb-2">按顺序做完就能给用户发订阅。</p>
          {steps.map(s => (
            <div key={s.n} className={`setup-step ${s.done ? 'is-done' : (next && next.n === s.n ? 'is-now' : '')}`}>
              <div className="setup-n" aria-hidden="true">{s.done ? <Icon name="check" size={12} /> : s.n}</div>
              <div className="min-w-0 flex-1">
                <div className="text-[15px] font-medium">{s.t}</div>
                {s.hint ? <div className="text-[13px] text-ink-mut mt-0.5">{s.hint}</div> : null}
              </div>
              {!s.done && s.to && next && next.n === s.n ? (
                <Link to={s.to} className="btn-primary shrink-0">去做</Link>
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
