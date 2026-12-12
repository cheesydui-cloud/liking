import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import { Link, NavLink, useLocation, useNavigate } from 'react-router-dom'
import { api } from '../lib/api'
import { cacheGen, clearLists, peekList, putList } from '../lib/listCache'
import { asArray } from '../lib/safe'
import { BrandMark, Icon, Modal, Tip } from './ui'

const UserCtx = createContext(null)
const ToastCtx = createContext(() => {})
const DialogCtx = createContext(null)
export function useUser() { return useContext(UserCtx) }
export function useToast() { return useContext(ToastCtx) }
export function useDialog() { return useContext(DialogCtx) }

export function UserProvider({ children }) {
  const [user, setUser] = useState(undefined)
  const [panelName, setPanelName] = useState('liking')
  const [version, setVersion] = useState('')
  const [sub, setSub] = useState(null)
  const [announce, setAnnounce] = useState('')
  const [panelUrl, setPanelUrl] = useState('')
  const [toasts, setToasts] = useState([])
  const [dialog, setDialog] = useState(null)
  const sessionGen = useRef(0)

  const refreshUser = useCallback(async () => {
    const gen = ++sessionGen.current
    try {
      const data = await api.get('/me')
      if (gen !== sessionGen.current) return null
      setUser(data?.user ?? null)
      if (data?.panel_name) setPanelName(data.panel_name)
      if (data?.version) setVersion(data.version)
      setSub(data?.sub || null)
      if (data?.panel_url) setPanelUrl(data.panel_url)
      if (data?.announce != null) setAnnounce(data.announce)
      return data
    } catch (e) {
      if (gen !== sessionGen.current) return null
      if (e?.status === 401) setUser(null)
      else setUser(prev => (prev === undefined ? null : prev))
      return null
    }
  }, [])

  useEffect(() => {
    api.get('/branding').then(d => {
      if (d?.panel_name) setPanelName(d.panel_name)
      if (d?.announce != null) setAnnounce(d.announce)
    }).catch(() => {})
    refreshUser()
  }, [refreshUser])

  useEffect(() => {
    if (panelName) document.title = panelName
  }, [panelName])

  useEffect(() => {
    const h = () => {
      clearLists()
      setUser(null)
    }
    window.addEventListener('lk-unauthorized', h)
    return () => window.removeEventListener('lk-unauthorized', h)
  }, [])

  const toastTimers = useRef([])
  const toast = useCallback((msg, type, opts) => {
    const id = Date.now() + Math.random()
    setToasts(t => [...t.slice(-3), { id, msg, type: type || 'ok', onRetry: opts?.onRetry }])
    if (type !== 'error') {
      const h = setTimeout(() => setToasts(t => t.filter(x => x.id !== id)), 3000)
      toastTimers.current.push(h)
    }
  }, [])
  const dismissToast = useCallback((id) => setToasts(t => t.filter(x => x.id !== id)), [])
  useEffect(() => () => toastTimers.current.forEach(clearTimeout), [])

  const applySession = useCallback((data) => {
    // Drop a /me that started before this login, so its 401 or older user
    // cannot erase the session we just stored.
    sessionGen.current += 1
    if (data?.user !== undefined) setUser(data.user)
    if (data?.panel_name) setPanelName(data.panel_name)
    if (data?.version) setVersion(data.version)
    setSub(data?.sub || null)
    if (data?.panel_url) setPanelUrl(data.panel_url)
    if (data?.announce != null) setAnnounce(data.announce)
  }, [])

  const confirm = useCallback((opts) => new Promise(resolve => {
    setDialog({ kind: 'confirm', ...opts, resolve })
  }), [])
  const prompt = useCallback((opts) => new Promise(resolve => {
    setDialog({ kind: 'prompt', value: opts?.defaultValue || '', ...opts, resolve })
  }), [])
  const closeDialog = (val) => {
    dialog?.resolve(val)
    setDialog(null)
  }

  return (
    <UserCtx.Provider value={{ user, setUser, panelName, panelUrl, version, sub, announce, refreshUser, applySession }}>
      <ToastCtx.Provider value={toast}>
        <DialogCtx.Provider value={{ confirm, prompt }}>
          {children}
          <div className="toast-stack fixed right-4 top-4 z-[90] flex flex-col gap-2" aria-live="polite" aria-relevant="additions">
            {toasts.map(t => (
              <div key={t.id} role={t.type === 'error' ? 'alert' : 'status'} className="card px-3.5 py-2.5 text-[13px] min-w-[220px] max-w-[360px] flex items-center gap-2"
                style={{
                  borderLeft: `3px solid ${t.type === 'error' ? 'var(--color-danger)' : 'var(--color-ok)'}`,
                }}>
                <span className="flex-1" style={{ color: t.type === 'error' ? 'var(--color-danger)' : 'var(--color-ink)' }}>{t.msg}</span>
                {t.onRetry ? (
                  <button type="button" className="row-act shrink-0" onClick={() => { dismissToast(t.id); t.onRetry() }}>重试</button>
                ) : null}
                <button type="button" className="icon-btn shrink-0" aria-label="关闭提示" onClick={() => dismissToast(t.id)}>
                  <Icon name="close" size={13} />
                </button>
              </div>
            ))}
          </div>
          <Modal
            open={!!dialog}
            title={dialog?.title || (dialog?.kind === 'prompt' ? '请输入' : '确认')}
            onClose={() => closeDialog(dialog?.kind === 'prompt' ? null : false)}
            footer={dialog ? (
              <>
                <button type="button" className="btn-ghost" onClick={() => closeDialog(dialog.kind === 'prompt' ? null : false)}>取消</button>
                <button type="button" className={dialog.danger ? 'btn-danger' : 'btn-primary'}
                  onClick={() => closeDialog(dialog.kind === 'prompt' ? dialog.value : true)}>
                  {dialog.okText || (dialog.danger ? '删除' : '确定')}
                </button>
              </>
            ) : null}
          >
            {dialog?.message && <p className="text-[14px] text-ink-soft">{dialog.message}</p>}
            {dialog?.kind === 'prompt' && (
              <input className="input-field mt-3" type={dialog.inputType || 'text'} autoFocus
                name="dialog-input"
                autoComplete="off"
                aria-label={dialog.title || '请输入'}
                value={dialog.value || ''}
                onChange={e => setDialog({ ...dialog, value: e.target.value })}
                onKeyDown={e => { if (e.key === 'Enter') closeDialog(dialog.value) }}
              />
            )}
          </Modal>
        </DialogCtx.Provider>
      </ToastCtx.Provider>
    </UserCtx.Provider>
  )
}

function SideLink({ to, end, icon, children }) {
  return (
    <NavLink to={to} end={end}
      className={({ isActive }) => `sidebar-link${isActive ? ' is-active' : ''}`}>
      <Icon name={icon} size={20} />
      <span>{children}</span>
    </NavLink>
  )
}

const PAGE_TITLES = {
  '/': '总览',
  '/nodes': '节点',
  '/servers': '实例',
  '/users': '用户',
  '/packages': '套餐',
  '/forwards': '中转',
  '/traffic': '流量',
  '/subscribe': '分流',
  '/split': '分流',
  '/settings': '设置',
  '/my': '订阅',
  '/my/nodes': '节点',
  '/my/forwards': '中转',
  '/my/settings': '设置',
}

function pageTitleOf(path) {
  if (PAGE_TITLES[path]) return PAGE_TITLES[path]
  const hit = Object.keys(PAGE_TITLES).sort((a, b) => b.length - a.length).find(p => p !== '/' && path.startsWith(p))
  return hit ? PAGE_TITLES[hit] : ''
}


// Cmd+K 全局搜索：用户 / 节点 / 实例 / 套餐，分组、键盘选择、最近 5 条
function GlobalSearch({ open, onClose }) {
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [idx, setIdx] = useState(0)
  const [data, setData] = useState({ users: [], nodes: [], servers: [], packages: [] })
  const [recent, setRecent] = useState(() => {
    try { return JSON.parse(localStorage.getItem('lk-recent-search') || '[]') } catch { return [] }
  })
  useEffect(() => {
    if (!open) return
    setQ(''); setIdx(0)
    let live = true
    const cached = {
      users: asArray(peekList('users')), nodes: asArray(peekList('inbounds')),
      servers: asArray(peekList('servers')), packages: asArray(peekList('packages')),
    }
    setData(cached)
    Promise.allSettled([api.get('/users'), api.get('/inbounds'), api.get('/servers'), api.get('/packages')])
      .then(([u, n, sv, pk]) => {
        if (!live) return
        setData({
          users: u.status === 'fulfilled' ? asArray(u.value.users) : cached.users,
          nodes: n.status === 'fulfilled' ? asArray(n.value.inbounds) : cached.nodes,
          servers: sv.status === 'fulfilled' ? asArray(sv.value.servers) : cached.servers,
          packages: pk.status === 'fulfilled' ? asArray(pk.value.packages) : cached.packages,
        })
      })
    return () => { live = false }
  }, [open])
  if (!open) return null
  const needle = q.trim().toLowerCase()
  const hit = (...vals) => !needle || vals.some(v => String(v || '').toLowerCase().includes(needle))
  const groups = [
    { label: '用户', items: data.users.filter(u => u.role !== 'admin' && hit(u.username, u.remark, u.package_name)).slice(0, 8)
      .map(u => ({ key: `u${u.id}`, name: u.username, hint: u.package_name || '未绑定套餐', to: `/users?q=${encodeURIComponent(u.username)}` })) },
    { label: '节点', items: data.nodes.filter(n => hit(n.name, n.server_name, n.host)).slice(0, 8)
      .map(n => ({ key: `n${n.id}`, name: n.name || `节点 ${n.id}`, hint: n.server_name || '', to: `/nodes?q=${encodeURIComponent(n.name || '')}` })) },
    { label: '实例', items: data.servers.filter(sv => hit(sv.name, sv.public_host)).slice(0, 8)
      .map(sv => ({ key: `s${sv.id}`, name: sv.name, hint: sv.public_host || '', to: `/servers?q=${encodeURIComponent(sv.name || '')}` })) },
    { label: '套餐', items: data.packages.filter(pk => hit(pk.name)).slice(0, 8)
      .map(pk => ({ key: `p${pk.id}`, name: pk.name, hint: '', to: `/packages?q=${encodeURIComponent(pk.name || '')}` })) },
  ].filter(g => g.items.length)
  const flat = groups.flatMap(g => g.items)
  const go = (item) => {
    if (!item) return
    const next = [item.name, ...recent.filter(r => r !== item.name)].slice(0, 5)
    setRecent(next)
    try { localStorage.setItem('lk-recent-search', JSON.stringify(next)) } catch {}
    onClose()
    navigate(item.to)
  }
  const onKey = (e) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); setIdx(i => Math.min(flat.length - 1, i + 1)) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setIdx(i => Math.max(0, i - 1)) }
    else if (e.key === 'Enter') { e.preventDefault(); go(flat[idx]) }
    else if (e.key === 'Escape') onClose()
  }
  let cursor = -1
  return (
    <div className="fixed inset-0 z-[85] px-4">
      <button type="button" className="absolute inset-0 modal-scrim" aria-label="关闭搜索" onClick={onClose} />
      <div className="cmdk-panel relative" role="dialog" aria-modal="true" aria-label="全局搜索">
        <input className="cmdk-input" autoFocus placeholder="搜索用户、节点、实例、套餐…" value={q}
          onChange={e => { setQ(e.target.value); setIdx(0) }} onKeyDown={onKey} aria-label="全局搜索" />
        <div className="cmdk-list">
          {!needle && recent.length ? (
            <>
              <div className="cmdk-group">最近搜索</div>
              {recent.map(r => (
                <button key={r} type="button" className="cmdk-item" onClick={() => setQ(r)}>
                  <Icon name="clock" size={15} />{r}
                </button>
              ))}
            </>
          ) : null}
          {groups.map(g => (
            <div key={g.label}>
              <div className="cmdk-group">{g.label}</div>
              {g.items.map(item => {
                cursor += 1
                const my = cursor
                return (
                  <button key={item.key} type="button" className={`cmdk-item${my === idx ? ' is-on' : ''}`}
                    onMouseEnter={() => setIdx(my)} onClick={() => go(item)}>
                    <span className="truncate">{item.name}</span>
                    {item.hint ? <span className="cmdk-hint truncate">{item.hint}</span> : null}
                  </button>
                )
              })}
            </div>
          ))}
          {needle && !flat.length ? <div className="px-2 py-6 text-center text-[13px] text-ink-mut">没有找到「{q}」</div> : null}
        </div>
      </div>
    </div>
  )
}

export function Layout({ children }) {
  const { user, panelName, version, announce, setUser, refreshUser } = useUser()
  const navigate = useNavigate()
  const loc = useLocation()
  const [open, setOpen] = useState(false)
  const [cmdk, setCmdk] = useState(false)
  const [alertCount, setAlertCount] = useState(0)
  const [collapsed, setCollapsed] = useState(() => { try { return localStorage.getItem('lk-sidebar') === 'collapsed' } catch { return false } })
  const [compact, setCompact] = useState(() => { try { return localStorage.getItem('lk-density') === 'compact' } catch { return false } })
  const isAdmin = user?.role === 'admin'
  const userView = loc.pathname === '/my' || loc.pathname.startsWith('/my/')
  const [dark, setDark] = useState(() => document.documentElement.classList.contains('dark'))
  const mainRef = useRef(null)
  const scrollRef = useRef(null)
  const userRef = useRef(user)
  userRef.current = user
  const pageTitle = pageTitleOf(loc.pathname)
  const announceText = (announce || '').trim()
  const announceLong = announceText.length > 80

  useEffect(() => {
    setOpen(false)
    // Layout stays mounted across routes; the content pane keeps its scrollTop otherwise.
    if (scrollRef.current) scrollRef.current.scrollTop = 0
    window.scrollTo(0, 0)
    mainRef.current?.focus({ preventScroll: true })
    const u = userRef.current
    if (u && u.role !== 'admin') refreshUser()
  }, [loc.pathname, refreshUser])

  useEffect(() => {
    if (!user || user.role === 'admin') return
    const onVis = () => {
      if (document.visibilityState === 'visible') refreshUser()
    }
    document.addEventListener('visibilitychange', onVis)
    return () => document.removeEventListener('visibilitychange', onVis)
  }, [user?.id, user?.role, refreshUser])

  useEffect(() => {
    document.documentElement.classList.add('page-aliyun')
    const meta = document.querySelector('meta[name="theme-color"]')
    if (meta) meta.setAttribute('content', dark ? '#141414' : '#F7F8FA')
  }, [dark])

  // 管理端皮肤只挂在 html 上：/my* 用户订阅页与登录页完全不受影响。
  // 挂在 documentElement 而不是 Layout 的 div，是因为 Modal 走 createPortal 到 body。
  useEffect(() => {
    const el = document.documentElement
    el.classList.toggle('ux-admin', !!isAdmin && !userView)
    return () => el.classList.remove('ux-admin')
  }, [isAdmin, userView])

  useEffect(() => {
    document.documentElement.classList.toggle('sidebar-collapsed', collapsed)
    try { localStorage.setItem('lk-sidebar', collapsed ? 'collapsed' : 'open') } catch {}
  }, [collapsed])
  useEffect(() => {
    document.documentElement.classList.toggle('density-compact', compact)
    try { localStorage.setItem('lk-density', compact ? 'compact' : 'comfortable') } catch {}
  }, [compact])
  useEffect(() => {
    if (!isAdmin) return
    const onKey = (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); setCmdk(v => !v) }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [isAdmin])
  useEffect(() => {
    if (!isAdmin) return
    let live = true
    const loadAlerts = () => api.get('/dashboard').then(d => {
      if (!live) return
      const n = Array.isArray(d.alert_items) ? d.alert_items.length : asArray(d.alerts).length
      setAlertCount(n)
    }).catch(() => {})
    loadAlerts()
    const t = setInterval(loadAlerts, 60000)
    return () => { live = false; clearInterval(t) }
  }, [isAdmin, loc.pathname])
  useEffect(() => {
    if (!open) return
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { document.body.style.overflow = prev }
  }, [open])

  useEffect(() => {
    if (!isAdmin) return
    const g = cacheGen()
    const ac = new AbortController()
    api.get('/servers', ac.signal).then(a => putList('servers', asArray(a.servers), g)).catch(() => {})
    api.get('/inbounds', ac.signal).then(a => putList('inbounds', asArray(a.inbounds), g)).catch(() => {})
    api.get('/me/nodes', ac.signal).then(d => putList('me-nodes', {
      nodes: asArray(d.nodes),
      hidden: asArray(d.hidden),
      starred: asArray(d.starred),
      announce: d.announce || '',
    }, g)).catch(() => {})
    return () => ac.abort()
  }, [isAdmin])

  const logout = async () => {
    try { await api.post('/logout') } catch {}
    clearLists()
    setUser(null)
    navigate('/login', { replace: true })
  }
  const toggleTheme = () => {
    const next = !dark
    setDark(next)
    document.documentElement.classList.toggle('dark', next)
    localStorage.setItem('lk-theme', next ? 'dark' : 'light')
    const meta = document.querySelector('meta[name="theme-color"]')
    if (meta) meta.setAttribute('content', next ? '#141414' : '#F7F8FA')
  }

  const groups = isAdmin && !userView ? [
    { items: [{ to: '/', end: true, icon: 'layout', label: '总览' }] },
    {
      label: '服务器',
      items: [
        { to: '/servers', icon: 'servers', label: '实例' },
        { to: '/nodes', icon: 'plugs', label: '节点' },
      ],
    },
    {
      label: '业务',
      items: [
        { to: '/packages', icon: 'package', label: '套餐' },
        { to: '/users', icon: 'users', label: '用户' },
        { to: '/forwards', icon: 'forward', label: '中转' },
        { to: '/traffic', icon: 'bars', label: '流量' },
      ],
    },
    {
      label: '系统',
      items: [
        { to: '/split', icon: 'link', label: '分流' },
        { to: '/settings', icon: 'gear', label: '设置' },
      ],
    },
  ] : [
    { items: [
      { to: '/my', end: true, icon: 'spark', label: isAdmin ? '订阅' : '我的订阅' },
      ...(isAdmin ? [
        { to: '/my/nodes', icon: 'plugs', label: '节点' },
        { to: '/my/forwards', icon: 'forward', label: '中转' },
      ] : (user?.transit ? [
        { to: '/my/forwards', icon: 'forward', label: '中转' },
      ] : [])),
    ] },
    ...(isAdmin ? [] : [{ label: '账号', items: [{ to: '/my/settings', icon: 'gear', label: '设置' }] }]),
  ]

  return (
    <div className="app-shell flex h-dvh max-h-dvh overflow-hidden">
      <a href="#main" className="skip-link">跳到内容</a>
      {open && (
        <button type="button" className="fixed inset-0 modal-scrim z-30 lg:hidden" aria-label="关闭菜单" onClick={() => setOpen(false)} />
      )}
      <aside
        className={`sidebar-pane fixed lg:static z-40 h-full flex flex-col shrink-0 ${open ? 'translate-x-0' : '-translate-x-full lg:translate-x-0'}`}
        style={{ transition: 'transform var(--duration-med) ease', overscrollBehavior: 'contain' }}
        aria-label="主导航"
      >
        <div className="px-4 pt-4 pb-3 flex items-center gap-2.5">
          <BrandMark size={42} />
          <div className="min-w-0 flex-1">
            <div className="sidebar-brand truncate">{!panelName || panelName === 'liking' ? '极狐漫客' : panelName}</div>
            {version ? <div className="sidebar-ver">v{version}</div> : null}
          </div>
          <Tip text={collapsed ? '展开侧边栏' : '收起侧边栏'}>
            <button type="button" className="icon-btn hidden lg:inline-flex" aria-label={collapsed ? '展开侧边栏' : '收起侧边栏'} onClick={() => setCollapsed(v => !v)}>
              <Icon name={collapsed ? 'chev-r' : 'chev-l'} size={15} />
            </button>
          </Tip>
        </div>
        <nav className="flex-1 px-2.5 overflow-y-auto">
          {groups.map((g, i) => (
            <div key={i} className={i ? 'mt-3.5' : ''}>
              {g.label && <div className="sidebar-group px-2.5 mb-1">{g.label}</div>}
              <div className="space-y-0.5">
                {g.items.map(n => (
                  <SideLink key={n.to} to={n.to} end={n.end} icon={n.icon}>{n.label}</SideLink>
                ))}
              </div>
            </div>
          ))}
        </nav>
        <div className="sidebar-help">
          <div className="sidebar-help-t">需要帮助？</div>
          <div className="sidebar-help-s">文档 · 反馈 · 公告</div>
        </div>
        <div className="sidebar-foot">
          <div className="flex items-center gap-2 px-1">
            <span className="user-mark">
              {(user?.username || '?').slice(0, 1).toUpperCase()}
            </span>
            <div className="min-w-0 flex-1">
              <div className="sidebar-user truncate">{user?.username}</div>
              <div className="sidebar-role">{isAdmin ? '管理员' : '用户'}</div>
            </div>
          </div>
          <button type="button" onClick={logout} className="btn-ghost w-full h-9 mt-2.5 text-[14px]" aria-label="退出">
            <Icon name="logout" size={16} /> <span>退出</span>
          </button>
          {isAdmin && version ? <div className="sidebar-ver mt-2 px-1">v{version}</div> : null}
        </div>
      </aside>
      <main id="main" ref={mainRef} tabIndex={-1} className="flex-1 min-w-0 flex flex-col bg-app outline-none">
        <div className="topbar h-12 px-3 sm:px-5 flex items-center gap-2 shrink-0">
          <button type="button" className="lg:hidden btn-ghost h-11 w-11 px-0" onClick={() => setOpen(true)} aria-label="打开菜单">
            <Icon name="menu" size={16} />
          </button>
          {pageTitle ? <div className="lg:hidden text-[14px] font-medium truncate">{pageTitle}</div> : null}
          {isAdmin && !userView ? (
            <button type="button" className="topbar-search hidden md:flex" onClick={() => setCmdk(true)} aria-label="全局搜索">
              <Icon name="search" size={15} />
              <span className="flex-1 text-left">搜索用户、节点、实例、套餐</span>
              <span className="kbd">⌘K</span>
            </button>
          ) : null}
          {announceText ? (
            <div className="hidden sm:block flex-1 min-w-0 text-[13px] text-ink-soft truncate" title={announceText}>{announceText}</div>
          ) : <div className="flex-1" />}
          {isAdmin && !userView ? (
            <>
              <Tip text={compact ? '切换舒适密度' : '切换紧凑密度'}>
                <button type="button" className="btn-ghost h-9 w-9 px-0" aria-label={compact ? '切换舒适密度' : '切换紧凑密度'} onClick={() => setCompact(v => !v)}>
                  <Icon name="bars" size={15} />
                </button>
              </Tip>
              <Tip text={alertCount ? `${alertCount} 条待处理告警` : '暂无待处理告警'}>
                <Link to="/" className="btn-ghost h-9 w-9 px-0 relative" aria-label={alertCount ? `${alertCount} 条待处理告警` : '告警'}>
                  <Icon name="bell" size={16} />
                  {alertCount ? <span className="bell-badge">{alertCount > 99 ? '99+' : alertCount}</span> : null}
                </Link>
              </Tip>
            </>
          ) : null}
          {isAdmin ? (
            <Link to={userView ? '/' : '/my'} className="admin-capsule" title={userView ? '回到管理页' : '查看用户页'}>
              <span className="admin-ava">{(user?.username || '管').slice(0, 1).toUpperCase()}</span>
              <span className="admin-name">{isAdmin ? '管理员' : user?.username}</span>
              <span className="admin-chev">⌄</span>
            </Link>
          ) : null}
          <Tip text={dark ? '切换浅色模式' : '切换深色模式'}>
            <button type="button" className="btn-ghost h-9 w-9 px-0" onClick={toggleTheme} aria-label={dark ? '切换浅色' : '切换深色'}>
              <Icon name={dark ? 'sun' : 'moon'} size={15} />
            </button>
          </Tip>
        </div>
        <div ref={scrollRef} className="scroll-pane flex-1 overflow-y-auto px-3 sm:px-6 lg:px-8 py-4 sm:py-6">
          <div className="w-full min-w-0">
            {announceText ? (
              <div className={`notice mb-4${announceLong ? '' : ' sm:hidden'}`}>{announceText}</div>
            ) : null}
            {children}
          </div>
        </div>
      </main>
      {isAdmin ? <GlobalSearch open={cmdk} onClose={() => setCmdk(false)} /> : null}
    </div>
  )
}
