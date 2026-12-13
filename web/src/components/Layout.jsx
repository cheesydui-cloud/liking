import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import { Link, NavLink, useLocation, useNavigate } from 'react-router-dom'
import { api } from '../lib/api'
import { cacheGen, clearLists, putList } from '../lib/listCache'
import { asArray } from '../lib/safe'
import { BrandMark, Icon, Modal, Tip } from './ui'
import { CommandPalette } from './kit/CommandPalette'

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

function SideLink({ to, end, icon, active, children }) {
  // active 显式传入时以它为准（/network?section=… 三项同 pathname，NavLink 自带的
  // isActive 只看 pathname 会三项同时亮）；未传时沿用 NavLink 的 isActive。
  return (
    <NavLink to={to} end={end}
      className={({ isActive }) => `sidebar-link${(active !== undefined ? active : isActive) ? ' is-active' : ''}`}>
      <Icon name={icon} size={20} />
      <span>{children}</span>
    </NavLink>
  )
}

const PAGE_TITLES = {
  '/': '总览',
  '/network': '网络',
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
  }, [loc.pathname, loc.search, refreshUser])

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

  // 侧栏「网络」分组高亮口径：三项同为 /network pathname、只差 query，必须按当前
  // section 区分，只亮一项——section=instances 亮「实例」、section=nodes 亮「节点」、
  // 无 section（总览）亮「网络」；⌘K 的 focus-server/focus-node 落点分别按实例/节点算。
  // 不在 /network 时三项都不亮（active=false 覆盖 NavLink 的 pathname 匹配）。
  const netParams = loc.pathname === '/network' ? new URLSearchParams(loc.search) : null
  const netSection = !netParams ? null
    : netParams.get('section') === 'instances' || netParams.get('focus-server') ? 'instances'
    : netParams.get('section') === 'nodes' || netParams.get('focus-node') ? 'nodes'
    : ''
  const groups = isAdmin && !userView ? [
    { items: [{ to: '/', end: true, icon: 'home', label: '总览' }] },
    {
      label: '网络',
      items: [
        { to: '/network', icon: 'nodes', label: '网络', active: netSection === '' },
        { to: '/network?section=instances', icon: 'servers', label: '实例', active: netSection === 'instances' },
        { to: '/network?section=nodes', icon: 'nodes', label: '节点', active: netSection === 'nodes' },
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
        { to: '/split', icon: 'funnel', label: '分流' },
        { to: '/settings', icon: 'gear', label: '设置' },
      ],
    },
  ] : [
    { items: [
      { to: '/my', end: true, icon: 'spark', label: isAdmin ? '订阅' : '我的订阅' },
      ...(isAdmin ? [
        { to: '/my/nodes', icon: 'nodes', label: '节点' },
        { to: '/my/forwards', icon: 'forward', label: '中转' },
      ] : (user?.transit ? [
        { to: '/my/forwards', icon: 'forward', label: '中转' },
      ] : [])),
    ] },
    ...(isAdmin ? [] : [{ label: '账号', items: [{ to: '/my/settings', icon: 'gear', label: '设置' }] }]),
  ]

  return (
    <div className="app-shell flex flex-col h-dvh max-h-dvh overflow-hidden">
        <div className="topbar brandbar">
          <button type="button" className="lg:hidden btn-ghost h-11 w-11 px-0" onClick={() => setOpen(true)} aria-label="打开菜单">
            <Icon name="menu" size={16} />
          </button>
        <div className="sidebar-head">
          <BrandMark size={42} />
          <div className="min-w-0 flex-1">
            <div className="sidebar-brand truncate">{!panelName || panelName === 'liking' ? '极狐漫客' : panelName}</div>
            {version ? <div className="sidebar-ver">v{version}</div> : null}
          </div>
          <Tip text={collapsed ? '展开侧边栏' : '收起侧边栏'}>
            <button type="button" className="icon-btn sidebar-collapse hidden lg:inline-flex" aria-label={collapsed ? '展开侧边栏' : '收起侧边栏'} onClick={() => setCollapsed(v => !v)}>
              <Icon name={collapsed ? 'chev-r' : 'chev-l'} size={15} />
            </button>
          </Tip>
        </div>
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
      <div className="app-body">
      <a href="#main" className="skip-link">跳到内容</a>
      {open && (
        <button type="button" className="fixed inset-0 modal-scrim z-30 lg:hidden" aria-label="关闭菜单" onClick={() => setOpen(false)} />
      )}
      <aside
        className={`sidebar-pane fixed lg:static z-40 h-full flex flex-col shrink-0 ${open ? 'translate-x-0' : '-translate-x-full lg:translate-x-0'}`}
        style={{ transition: 'transform var(--duration-med) ease', overscrollBehavior: 'contain' }}
        aria-label="主导航"
      >
        <nav className="sidebar-nav">
          {groups.map((g, i) => (
            <div key={i} className={i ? 'mt-3.5' : ''}>
              {g.label && <div className="sidebar-group px-2.5 mb-1">{g.label}</div>}
              <div className="space-y-0.5">
                {g.items.map(n => (
                  <SideLink key={n.to} to={n.to} end={n.end} icon={n.icon} active={n.active}>{n.label}</SideLink>
                ))}
              </div>
            </div>
          ))}
        </nav>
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
          <button type="button" onClick={logout} className="btn-ghost sidebar-logout" aria-label="退出">
            <Icon name="logout" size={16} /> <span>退出</span>
          </button>
        </div>
      </aside>
      <main id="main" ref={mainRef} tabIndex={-1} className="flex-1 min-w-0 flex flex-col bg-app outline-none">
        <div ref={scrollRef} className="scroll-pane flex-1 overflow-y-auto px-3 sm:px-6 lg:px-8 py-4 sm:py-6">
          <div className="w-full min-w-0">
            {announceText ? (
              <div className={`notice mb-4${announceLong ? '' : ' sm:hidden'}`}>{announceText}</div>
            ) : null}
            {children}
          </div>
        </div>
      </main>
      </div>
      {isAdmin ? <CommandPalette open={cmdk} onClose={() => setCmdk(false)} /> : null}
    </div>
  )
}
