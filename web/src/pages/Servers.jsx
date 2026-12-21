import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'
import { api } from '../lib/api'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { spliceById } from '../lib/cardOrder'
import { DragHandle, SortableGrid, useCardOrder } from '../components/SortableGrid'
import { startPoll } from '../lib/poll'
import { createOpLock } from '../lib/opLock'
import { asArray, isAbort } from '../lib/safe'
import { copyText } from '../lib/copy'
import { isPanelNode, serverStatus } from '../lib/status'
import { useToast, useDialog } from '../components/Layout'
import { Badge, Empty, Field, FilterTabs, Icon, Modal, MoreMenu, PageHead, SearchInput, SkeletonRows, fmtAgo, fmtBps, fmtBytes } from '../components/ui'
import Flag, { REGIONS, regionName, regionOf } from '../components/Flag'
import { daily7Of } from '../lib/cardBits'
import { ServerDataPanel } from '../components/kit/DataPanel'
import { StatCard } from '../components/kit/Card'
import { AlertBand } from '../components/kit/AlertBand'
import { CORE_OPTIONS, coreLabel, fmtExpires, fmtResetDay, isExpired, parseCores, ymd, ymdToUnix } from '../lib/display'
import { DEFAULT_PORT_MAX, DEFAULT_PORT_MIN, formatPortRange, parsePort } from '../lib/ports'
import { cnAgentInstallCommand } from '../lib/installCmd'

function gbFromLimit(n) {
  if (!n) return ''
  const gb = Number(n) / (1024 ** 3)
  if (!Number.isFinite(gb) || gb <= 0) return ''
  return String(Math.round(gb * 1000) / 1000)
}

const clockWarnMS = 5000

function clockDrifted(ms) {
  return Math.abs(Number(ms) || 0) >= clockWarnMS
}

function clockOff(ms) {
  const n = Number(ms) || 0
  const sec = Math.max(1, Math.round(Math.abs(n) / 1000))
  return n < 0 ? `慢了 ${sec} 秒` : `快了 ${sec} 秒`
}

function bbrOn(s) {
  return !!(s && s.online && s.has_tcp && s.congestion === 'bbr' && s.qdisc === 'fq')
}

// 精修版深色数据面板（servers-premium 定版）：用量大数字 + 细条、CPU/内存双环、
// 在线时长/同步时间、近 7 日金柱 + 环比 + 今日，整体收进一块深炭面板。
// 字段缺失就整段不渲染（Agent 未上报硬件时只剩用量区），绝不编数；离线卡不用此面板。
const DEFAULT_GH_PROXY = 'https://gh-proxy.com/'

function loadGhProxyPref() {
  try {
    const j = JSON.parse(localStorage.getItem('lk-agent-gh-proxy') || '{}')
    return { on: !!j.on, url: String(j.url || DEFAULT_GH_PROXY) }
  } catch {
    return { on: false, url: DEFAULT_GH_PROXY }
  }
}

function withGhProxyFlag(cmd, on, url) {
  if (!on || !cmd) return cmd
  const p = String(url || '').trim()
  if (!/^https?:\/\/[^ \t;|&`$<>\\]+$/i.test(p)) return cmd
  const norm = p.replace(/\/+$/, '') + '/'
  return `${cmd.replace(/\s+$/, '')} --gh-proxy ${norm}`
}

function installFrom(d, command) {
  const src = d && typeof d === 'object' ? d : {}
  return {
    command: command || src.command || src.install || '',
    token: src.token || '',
    panel_url: src.panel_url || '',
    version: src.version || '',
    insecure: !!src.insecure,
  }
}

export default function Servers() {
  const toast = useToast()
  const dialog = useDialog()
  const [list, setList] = useState(() => asArray(peekList('servers')))
  const [ins, setIns] = useState(() => asArray(peekList('inbounds')))
  const [ready, setReady] = useState(() => peekList('servers') !== undefined)
  const [name, setName] = useState('')
  const [host, setHost] = useState('')
  const [install, setInstall] = useState(null)
  const [cnInstall, setCnInstall] = useState(() => loadGhProxyPref().on)
  const [ghProxy, setGhProxy] = useState(() => loadGhProxyPref().url)
  const [formOpen, setFormOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [busyId, setBusyId] = useState(0)
  const [pollErr, setPollErr] = useState('')
  const ops = useRef(createOpLock())
  const reloadTimer = useRef(0)
  const [cfOpen, setCfOpen] = useState(false)
  const [cfServer, setCfServer] = useState(null)
  const [cfDomains, setCfDomains] = useState([])
  const [cfLoading, setCfLoading] = useState(false)
  const [cfErr, setCfErr] = useState('')
  const [cfPick, setCfPick] = useState('')
  const [cfFilter, setCfFilter] = useState('')
  const [searchParams, setSearchParams] = useSearchParams()
  const location = useLocation()
  const focusServerId = searchParams.get('focus-server') || ''
  const [flashServerId, setFlashServerId] = useState('')
  // 本页首次新鲜加载是否完成（缓存 list 可能过期，判定「实例不存在」要等它）
  const [loadedOnce, setLoadedOnce] = useState(false)
  const focusDoneRef = useRef('')
  const flashTimerRef = useRef(0)
  const [q, setQ] = useState(() => searchParams.get('q') || '')
  const [statusFilter, setStatusFilter] = useState('')
  const [newPortMin, setNewPortMin] = useState(String(DEFAULT_PORT_MIN))
  const [newPortMax, setNewPortMax] = useState(String(DEFAULT_PORT_MAX))
  const [newExpires, setNewExpires] = useState('')
  const [newResetDay, setNewResetDay] = useState('0')
  const [newDisableIpv6, setNewDisableIpv6] = useState(false)
  const [editSrv, setEditSrv] = useState(null)
  const [edit, setEdit] = useState({ name: '', host: '', min: '', max: '', gb: '', expires: '', resetDay: '0', disableIpv6: false, region: '' })
  const [coreSrv, setCoreSrv] = useState(null)
  const [pkgKind, setPkgKind] = useState('')
  const [corePick, setCorePick] = useState('xray')
  const [allowSrv, setAllowSrv] = useState(null)
  const [allowPort, setAllowPort] = useState('')
  const [allowProto, setAllowProto] = useState('both')
  const [loadErr, setLoadErr] = useState('')
  const [upgradeBusy, setUpgradeBusy] = useState(false)
  const [upgradeReport, setUpgradeReport] = useState(null)
  const [upgradeNote, setUpgradeNote] = useState('')
  const [syncBusy, setSyncBusy] = useState(false)
  const [syncReport, setSyncReport] = useState(null)
  const listSeq = useRef(0)
  const loadRef = useRef(() => {})
  const order = useCardOrder('servers', () => loadRef.current())

  const load = async () => {
    const seq = ++listSeq.current
    const started = order.generation()
    try {
      const g = cacheGen()
      const [a, b] = await Promise.all([api.get('/servers'), api.get('/inbounds')])
      if (seq !== listSeq.current) return
      setList(prev => putList('servers', order.applyIncoming(prev, asArray(a.servers), started), g))
      setIns(putList('inbounds', asArray(b.inbounds), g))
      setLoadErr('')
      setReady(true)
      setLoadedOnce(true)
    } catch (e) {
      if (seq !== listSeq.current) return
      setLoadErr(e.message || '加载失败')
      toast(e.message, 'error')
      setReady(true)
      setLoadedOnce(true)
    }
  }
  loadRef.current = load
  useEffect(() => {
    load()
    return startPoll(async (signal) => {
      const seq = ++listSeq.current
      const started = order.generation()
      const g = cacheGen()
      try {
        const [a, b] = await Promise.all([api.get('/servers', signal), api.get('/inbounds', signal)])
        if (seq !== listSeq.current) return
        setList(prev => putList('servers', order.applyIncoming(prev, asArray(a.servers), started), g))
        setIns(putList('inbounds', asArray(b.inbounds), g))
        setPollErr('')
        setLoadErr('')
      } catch (e) {
        if (isAbort(e)) return
        setPollErr('实时刷新失败，显示的是上次成功数据')
        throw e
      }
    }, 15000, { immediate: false })
  }, [])
  useEffect(() => () => { if (reloadTimer.current) clearTimeout(reloadTimer.current) }, [])

  const coreSrvId = coreSrv?.id
  useEffect(() => {
    if (!coreSrvId) return
    const next = list.find(x => Number(x.id) === Number(coreSrvId))
    if (!next) setCoreSrv(null)
    else setCoreSrv(next)
  }, [list, coreSrvId])

  useEffect(() => {
    try {
      localStorage.setItem('lk-agent-gh-proxy', JSON.stringify({ on: cnInstall, url: ghProxy }))
    } catch {}
  }, [cnInstall, ghProxy])

  const installCmd = useMemo(() => {
    if (!install?.command) return ''
    if (cnInstall) {
      const built = cnAgentInstallCommand({
        panelURL: install.panel_url,
        token: install.token,
        version: install.version,
        proxy: ghProxy,
        insecure: install.insecure,
      })
      if (built) return built
    }
    return withGhProxyFlag(install.command, cnInstall, ghProxy)
  }, [install, cnInstall, ghProxy])

  const openCreate = () => {
    setName('')
    setHost('')
    setNewPortMin(String(DEFAULT_PORT_MIN))
    setNewPortMax(String(DEFAULT_PORT_MAX))
    setNewExpires('')
    setNewResetDay('0')
    setNewDisableIpv6(false)
    setFormOpen(true)
  }

  // FE-03：已停留在本页时再跳 ?q= 链接要同步搜索词（参数缺席时不覆盖手动输入）；
  // focus-server 在每次新导航（location.key 变化）时重置已定位标记，使同 id 直达可再次定位。
  const qParamSeen = useRef(searchParams.get('q'))
  useEffect(() => {
    const qv = searchParams.get('q')
    if (qv !== qParamSeen.current) {
      qParamSeen.current = qv
      if (qv != null) setQ(qv)
    }
  }, [searchParams])
  const focusKeySeen = useRef(location.key)
  useEffect(() => {
    if (focusKeySeen.current !== location.key) {
      focusKeySeen.current = location.key
      if (focusServerId) focusDoneRef.current = ''
    }
  }, [location.key, focusServerId])

  // ⌘K / 告警焦点定位：?focus-server=<id>，列表就绪后滚动到卡片并临时高亮；
  // 定位完成后把参数从地址栏清掉，刷新不再重复触发。
  useEffect(() => {
    if (!focusServerId || !ready) return
    if (focusDoneRef.current === String(focusServerId)) return
    const clearFocusParam = () => {
      const next = new URLSearchParams(searchParams)
      next.delete('focus-server')
      setSearchParams(next, { replace: true })
    }
    const target = list.find(x => String(x.id) === String(focusServerId))
    if (!target) {
      // 缓存 list 可能还没刷新：等首次新鲜加载回来再下「不存在」的结论
      if (!loadedOnce) return
      focusDoneRef.current = String(focusServerId)
      toast('该实例不存在或已被删除', 'error')
      clearFocusParam()
      return
    }
    const el = document.getElementById(`server-card-${focusServerId}`)
    if (!el) {
      // 目标被搜索/状态筛选挡住时先清筛选，visible 更新后本 effect 再跑一次完成定位
      if (q || statusFilter) { setQ(''); setStatusFilter('') }
      return
    }
    focusDoneRef.current = String(focusServerId)
    setFlashServerId(String(focusServerId))
    // 滚动在 rAF 里重新按 id 取节点：列表新鲜数据回来会重渲染换节点，旧引用
    // 会让 scrollIntoView 静默落空；350ms 后仍不在视口内则瞬时滚动补一次。
    requestAnimationFrame(() => {
      const el2 = document.getElementById(`server-card-${focusServerId}`)
      if (el2) el2.scrollIntoView({ block: 'center', behavior: 'smooth' })
    })
    setTimeout(() => {
      const el2 = document.getElementById(`server-card-${focusServerId}`)
      if (!el2) return
      const r = el2.getBoundingClientRect()
      if (r.top < 0 || r.bottom > window.innerHeight) el2.scrollIntoView({ block: 'center' })
    }, 350)
    if (flashTimerRef.current) clearTimeout(flashTimerRef.current)
    flashTimerRef.current = setTimeout(() => setFlashServerId(''), 2400)
    clearFocusParam()
  }, [focusServerId, ready, list, location.key, loadedOnce, q, statusFilter])

  useEffect(() => () => { if (flashTimerRef.current) clearTimeout(flashTimerRef.current) }, [])

  const readPortRange = (minVal, maxVal) => {
    const min = parsePort(minVal)
    const max = parsePort(maxVal)
    if (min == null || max == null) {
      toast('端口区间 1–65535', 'error')
      return null
    }
    if (min > max) {
      toast('起始端口不能大于结束端口', 'error')
      return null
    }
    return { port_min: min, port_max: max }
  }

  const create = async (e) => {
    e.preventDefault()
    const range = readPortRange(newPortMin, newPortMax)
    if (!range) return
    setBusy(true)
    try {
      const d = await api.post('/servers', {
        name,
        public_host: host,
        ...range,
        expires_at: ymdToUnix(newExpires),
        traffic_reset_day: Number(newResetDay) || 0,
        disable_ipv6: newDisableIpv6,
      })
      setName(''); setHost('')
      setFormOpen(false)
      setInstall(installFrom(d, d.install))
      toast('已添加实例')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const openEdit = (s) => {
    setEditSrv(s)
    setEdit({
      name: s.name || '',
      host: s.public_host || '',
      min: String(s.port_min || DEFAULT_PORT_MIN),
      max: String(s.port_max || DEFAULT_PORT_MAX),
      gb: gbFromLimit(s.traffic_limit),
      expires: ymd(s.expires_at),
      resetDay: String(s.traffic_reset_day || 0),
      disableIpv6: !!s.disable_ipv6,
      region: String(s.region_manual || '').toUpperCase(),
    })
  }

  const saveEdit = async (e) => {
    e.preventDefault()
    if (!editSrv) return
    const range = readPortRange(edit.min, edit.max)
    if (!range) return
    const nm = edit.name.trim()
    if (!nm) { toast('请填写名称', 'error'); return }
    let bytes = 0
    const gbRaw = String(edit.gb || '').trim()
    if (gbRaw !== '') {
      const gb = Number(gbRaw)
      if (!Number.isFinite(gb) || gb < 0) { toast('流量上限无效', 'error'); return }
      bytes = Math.round(gb * 1024 * 1024 * 1024)
    }
    const reset = Number(edit.resetDay)
    if (!Number.isFinite(reset) || reset < 0 || reset > 31) { toast('重置日 0–31', 'error'); return }
    setBusy(true)
    try {
      await api.put(`/servers/${editSrv.id}`, {
        name: nm,
        public_host: edit.host,
        traffic_limit: bytes,
        expires_at: ymdToUnix(edit.expires),
        traffic_reset_day: reset,
        disable_ipv6: !!edit.disableIpv6,
        region_manual: String(edit.region || '').toUpperCase(),
        ...range,
      })
      setEditSrv(null)
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const openCores = (s) => {
    const have = new Set(parseCores(s.cores))
    const next = CORE_OPTIONS.find(c => !have.has(c.id)) || CORE_OPTIONS[0]
    setCorePick(next.id)
    setCoreSrv(s)
  }

  const installPkg = async (kind, s) => {
    setPkgKind(kind)
    try {
      if (kind === 'wg') await pushWG(s)
      else await pushNft(s)
    } finally {
      setPkgKind('')
    }
  }

  const removeWG = async (s) => {
    if (!s?.id) return
    if (!s.online) {
      toast('Agent 不在线，无法卸载 WireGuard', 'error')
      return
    }
    if (!s.can_remove_wg) {
      toast('该 Agent 还不支持卸载 WireGuard。请先一键升级', 'error')
      return
    }
    if (!(await dialog.confirm({
      title: '卸载 WireGuard',
      message: `从 ${s.name} 卸掉 WireGuard。隧道会关掉，wg 和 wg-quick 会从系统里删掉。可能要等一会儿。`,
      danger: true,
      okText: '卸载',
    }))) return
    setBusy(true)
    setBusyId(s.id)
    try {
      const d = await api.post(`/servers/${s.id}/remove-wg`, {})
      toast('已卸载 WireGuard')
      if (Array.isArray(d.cores)) {
        const cores = d.cores.join(',')
        setCoreSrv(prev => prev && prev.id === s.id ? { ...prev, cores } : prev)
      }
      await load()
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setBusy(false)
      setBusyId(0)
    }
  }

  const pushWG = async (s) => {
    if (!s?.id) return
    if (!s.online) {
      toast('Agent 不在线，无法安装 WireGuard', 'error')
      return
    }
    if (!s.can_push_wg) {
      toast('该 Agent 还不支持安装 WireGuard。请先一键升级', 'error')
      return
    }
    setBusyId(s.id)
    try {
      const d = await api.post(`/servers/${s.id}/push-wg`, {})
      if (d.apply_error) toast(d.apply_error, 'error')
      else toast('已安装 WireGuard')
      await load()
    } catch (e) {
      toast(e.message, 'error')
      if (e.code === 'agent_too_old') showInstall(s.id)
    } finally { setBusyId(0) }
  }

  const syncTime = async (s) => {
    if (!s?.id) return
    if (!s.online) {
      toast('Agent 不在线，无法对齐时间', 'error')
      return
    }
    if (!s.can_sync_time) {
      toast('该 Agent 还不支持对齐时间。请先一键升级', 'error')
      return
    }
    setBusyId(s.id)
    try {
      const d = await api.post(`/servers/${s.id}/sync-time`, {})
      const after = Number(d.after_ms) || 0
      if (d.stepped) toast(`已把时钟拨正，原先${clockOff(d.skew_ms)}`)
      else toast(clockDrifted(after) ? `还是${clockOff(after)}` : '时间已对齐')
      setList(prev => prev.map(x => x.id === s.id ? { ...x, has_clock: true, clock_skew_ms: after, ntp_synced: !!d.ntp } : x))
    } catch (e) {
      toast(e.message, 'error')
      if (e.code === 'agent_too_old') showInstall(s.id)
    } finally { setBusyId(0) }
  }

  const tuneBBR = async (s) => {
    if (!s?.id) return
    if (!s.online) {
      toast('Agent 不在线，无法调整 TCP', 'error')
      return
    }
    if (!s.can_tune_bbr) {
      toast('该 Agent 还不支持开启 BBR。请先一键升级', 'error')
      return
    }
    const profile = bbrOn(s) ? 'reset' : 'bbr'
    setBusyId(s.id)
    try {
      const d = await api.post(`/servers/${s.id}/tune-bbr`, { profile })
      if (profile === 'bbr') toast(d.changed ? '已开启 BBR' : '这台机器已经是 BBR')
      else if (d.assumed) toast('没有记下原来的值，已按系统默认恢复')
      else toast(d.changed ? '已恢复系统 TCP' : '这台机器已经是系统 TCP')
      setList(prev => prev.map(x => x.id === s.id ? {
        ...x,
        has_tcp: true,
        congestion: d.congestion || '',
        qdisc: d.qdisc || '',
      } : x))
    } catch (e) {
      toast(e.message, 'error')
      if (e.code === 'agent_too_old') showInstall(s.id)
    } finally { setBusyId(0) }
  }

  const pushNft = async (s) => {
    if (!s?.id) return
    if (!s.online) {
      toast('Agent 不在线，无法安装 nftables', 'error')
      return
    }
    if (!s.can_push_nft) {
      toast('该 Agent 还不支持安装 nftables。请先一键升级', 'error')
      return
    }
    setBusyId(s.id)
    try {
      const d = await api.post(`/servers/${s.id}/push-nft`, {})
      if (d.apply_error) toast(d.apply_error, 'error')
      else toast('已安装 nftables')
      await load()
    } catch (e) {
      toast(e.message, 'error')
      if (e.code === 'agent_too_old') showInstall(s.id)
    } finally { setBusyId(0) }
  }

  const openAllow = (s) => {
    if (!s?.online) {
      toast('Agent 不在线，无法放行端口', 'error')
      return
    }
    if (!s.can_allow_port) {
      toast('该 Agent 还不支持放行端口。请先一键升级', 'error')
      return
    }
    const first = nodesOf(s.id).find(x => Number(x.port) > 0)
    setAllowPort(first ? String(first.port) : '')
    setAllowProto('both')
    setAllowSrv(s)
  }

  const submitAllow = async (e) => {
    e.preventDefault()
    if (!allowSrv) return
    const port = parsePort(allowPort)
    if (!port) {
      toast('端口无效', 'error')
      return
    }
    setBusy(true)
    try {
      const d = await api.post(`/servers/${allowSrv.id}/allow-port`, { port, proto: allowProto })
      toast(`已放行 ${port}${d.how ? `（${d.how}）` : ''}`)
      setAllowSrv(null)
    } catch (err) {
      toast(err.message, 'error')
      if (err.code === 'agent_too_old') showInstall(allowSrv.id)
    } finally { setBusy(false) }
  }

  const nftCta = async (s) => {
    if (!s.can_push_nft) {
      await upgradeAgent(s)
      return
    }
    await pushNft(s)
  }

  const wgCta = async (s) => {
    if (!s.can_push_wg) {
      await upgradeAgent(s)
      return
    }
    await pushWG(s)
  }

  const pushCore = async () => {
    if (!coreSrv) return
    setBusy(true)
    try {
      const d = await api.post(`/servers/${coreSrv.id}/push-core`, { core: corePick })
      toast(`已推送 ${coreLabel(corePick)}`)
      const cores = Array.isArray(d.cores) ? d.cores.join(',') : ''
      setCoreSrv(prev => prev ? { ...prev, cores: cores || prev.cores, can_push_cores: true } : prev)
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const removeCore = async (core) => {
    if (!coreSrv) return
    if (!(await dialog.confirm({
      title: `卸载 ${coreLabel(core)}`,
      message: `从 ${coreSrv.name} 卸掉这个核心。正在用它的节点会连不上。`,
      danger: true,
      okText: '卸载',
    }))) return
    setBusy(true)
    try {
      const d = await api.post(`/servers/${coreSrv.id}/remove-core`, { core })
      toast(`已卸载 ${coreLabel(core)}`)
      const cores = Array.isArray(d.cores) ? d.cores.join(',') : ''
      setCoreSrv(prev => prev ? { ...prev, cores } : prev)
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const showInstall = async (id) => {
    try {
      const d = await api.get(`/servers/${id}/install`)
      setInstall(installFrom(d, d.command))
    } catch (e) { toast(e.message, 'error') }
  }

  const sync = async (id) => {
    await ops.current.run(`sync-${id}`, async () => {
      try { await api.post(`/servers/${id}/sync`); toast('已下发'); await load() }
      catch (e) { toast(e.message, 'error'); await load() }
    })
  }

  const del = async (id) => {
    if (!(await dialog.confirm({ title: '删除实例', message: '这台机器上的节点也会一并删除，且无法恢复。', danger: true, okText: '删除' }))) return
    await ops.current.run(`del-${id}`, async () => {
      try { await api.del(`/servers/${id}`); await load(); toast('已删除') }
      catch (e) { toast(e.message, 'error') }
    })
  }

  const saveHost = async (s) => {
    const v = await dialog.prompt({ title: '公开地址', message: '客户端连接用的 IP 或域名。也可点「从 CF 同步」拉取托管域名。', defaultValue: s.public_host || '', okText: '保存' })
    if (v == null) return
    try { await api.put(`/servers/${s.id}`, { name: s.name, public_host: v }); load() }
    catch (e) { toast(e.message, 'error') }
  }

  const openCF = async (s) => {
    setCfServer(s)
    setCfOpen(true)
    setCfDomains([])
    setCfErr('')
    setCfPick('')
    setCfFilter('')
    setCfLoading(true)
    try {
      const d = await api.get(s?.id ? `/servers/${s.id}/cf-domains` : '/cf-domains')
      const names = d.domains || []
      setCfDomains(names)
      const current = s?.public_host || host
      const matched = names.find(x => x.matched)
      const cur = names.find(x => x.name === current)
      setCfPick((matched || cur || names[0] || {}).name || '')
    } catch (e) {
      setCfErr(e.message || '拉取失败')
    } finally {
      setCfLoading(false)
    }
  }

  const applyCF = async (picked) => {
    const name = String(typeof picked === 'string' ? picked : (cfPick || '')).trim()
    if (!name) {
      toast('请选择一个域名', 'error')
      return
    }
    if (!cfServer?.id) {
      setHost(name)
      setCfOpen(false)
      toast('已填入 ' + name)
      return
    }
    setBusy(true)
    try {
      await api.put(`/servers/${cfServer.id}`, { public_host: name })
      toast('公开地址已设为 ' + name)
      setCfOpen(false)
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const saveLimit = async (s) => {
    const v = await dialog.prompt({
      title: `${s.name} 流量上限`,
      message: '单位 G。留空表示不限。已用流量按这台机器上的线路累计。',
      defaultValue: gbFromLimit(s.traffic_limit),
      okText: '保存',
    })
    if (v == null) return
    const n = String(v).trim()
    let bytes = 0
    if (n !== '') {
      const gb = Number(n)
      if (!Number.isFinite(gb) || gb < 0) {
        toast('上限无效', 'error')
        return
      }
      bytes = Math.round(gb * 1024 * 1024 * 1024)
    }
    try {
      await api.put(`/servers/${s.id}`, { traffic_limit: bytes })
      load()
    } catch (e) { toast(e.message, 'error') }
  }

  const toggleIPv6 = async (s) => {
    const next = !s.disable_ipv6
    if (!(await dialog.confirm({
      title: next ? '禁止 IPv6' : '允许 IPv6',
      message: next
        ? `关掉 ${s.name} 的 IPv6，立刻清掉地址，重启后也没有。随时可以再打开。节点走 IPv4。`
        : `打开 ${s.name} 的 IPv6，重新获取地址。随时可以再关掉。`,
      okText: next ? '禁止' : '允许',
    }))) return
    try {
      await api.put(`/servers/${s.id}`, { disable_ipv6: next })
      if (s.needs_reinstall || s.needs_upgrade) toast('已保存。当前 Agent 还不支持，请先一键升级再同步。')
      else if (!s.online) toast('已保存，上线后会下发')
      else toast(next ? '已禁止 IPv6' : '已允许 IPv6')
      load()
    } catch (e) { toast(e.message, 'error') }
  }

  const upgradeTargets = useMemo(
    () => list.filter(s => s.online && s.needs_upgrade && !s.needs_reinstall),
    [list],
  )
  const syncTargets = useMemo(() => list.filter(s => s.online), [list])

  const syncAll = async () => {
    if (syncBusy || upgradeBusy) return
    if (!syncTargets.length) {
      toast('没有在线实例。离线的会在上线后自动下发。')
      return
    }
    if (!(await dialog.confirm({
      title: '同步全部实例',
      message: `把当前配置下发到 ${syncTargets.length} 台在线实例。和卡片上的「同步」一样：配置没变就不会重写防火墙，也不会重启内核。离线的会跳过，上线后自动拿到配置。`,
      okText: '同步',
    }))) return
    setSyncBusy(true)
    setSyncReport(null)
    try {
      const d = await api.post('/servers/sync-all')
      setSyncReport(d)
      load()
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setSyncBusy(false)
    }
  }

  const upgradeAll = async () => {
    if (upgradeBusy || syncBusy) return
    if (!upgradeTargets.length) {
      toast('没有可升级的实例。离线、未安装和版本太旧的需要单独处理。')
      return
    }
    if (!(await dialog.confirm({
      title: '升级全部实例',
      message: `将 ${upgradeTargets.length} 台在线实例的 Agent 升到面板版本。已是当前版本、离线、未安装和版本太旧的会跳过。几台一起升，升级后 Agent 会自动重启，线路会断几十秒。`,
      okText: '升级',
    }))) return
    setUpgradeBusy(true)
    setUpgradeReport(null)
    setUpgradeNote('')
    try {
      // v0.8.2: the POST only accepts the job — the batch itself runs in
      // the panel background and can take minutes, far past any proxy
      // timeout on the access path. Poll the job status for the real
      // outcome instead of holding one request open (that used to end
      // in a bogus 网络错误 for upgrades that had all succeeded).
      const d = await api.post('/servers/upgrade-agents')
      if (!d.async) {
        setUpgradeReport(d)
      } else {
        let fails = 0
        for (;;) {
          await new Promise(r => setTimeout(r, 2000))
          try {
            const st = await api.get('/servers/upgrade-agents/status')
            fails = 0
            if (st.job?.done) {
              setUpgradeReport(st.job.report)
              break
            }
            if (!st.job) {
              setUpgradeNote('面板可能已重启，升级结果无法确认。请刷新页面，按各实例的 Agent 版本确认。')
              break
            }
          } catch {
            fails += 1
            if (fails >= 15) {
              setUpgradeNote('连接中断，无法确认升级结果。升级在面板后台执行，不受影响；请稍后刷新页面，按各实例的 Agent 版本确认。')
              break
            }
          }
        }
      }
      if (reloadTimer.current) clearTimeout(reloadTimer.current)
      reloadTimer.current = setTimeout(load, 2500)
    } catch (e) {
      toast(e.code === 'network' ? '网络中断，升级请求结果未知，请刷新确认' : e.message, 'error')
    } finally {
      setUpgradeBusy(false)
    }
  }

  const upgradeAgent = async (s) => {
    if (s.needs_reinstall) {
      toast('该 Agent 版本太旧，不支持远程升级。请用安装命令重装一次', 'error')
      showInstall(s.id)
      return
    }
    if (!(await dialog.confirm({
      title: '升级 Agent',
      message: `将 ${s.name} 的 Agent 升到面板版本。机器必须在线，大约几十秒。升级后会自动重启 Agent。`,
      okText: '升级',
    }))) return
    setBusyId(s.id)
    try {
      // Accepted immediately; the download + self-swap runs in the panel
      // background (v0.8.2) so a slow link can't sever the request and
      // fake a 网络错误. The card's Agent version flips once it reconnects.
      const d = await api.post(`/servers/${s.id}/upgrade-agent`)
      toast(`升级已受理，${s.name} 正在后台升到 ${d.version || '当前版本'}，完成后自动刷新`)
      if (reloadTimer.current) clearTimeout(reloadTimer.current)
      reloadTimer.current = setTimeout(load, 2500)
      setTimeout(load, 40000)
    } catch (e) {
      toast(e.code === 'network' ? '网络中断，升级请求结果未知，请刷新确认' : e.message, 'error')
      if (e.code === 'agent_too_old') showInstall(s.id)
    } finally { setBusyId(0) }
  }

  const uninstallAgent = async (s) => {
    if (s.needs_reinstall) {
      toast('该 Agent 版本太旧，不支持远程卸载。请用安装命令重装或在机器上手动停服务', 'error')
      return
    }
    if (!(await dialog.confirm({
      title: '卸载 Agent',
      message: `停掉 ${s.name} 上的内核和 Agent。若与面板同机，不会删除面板程序和数据库。离线机器无法远程卸载。`,
      danger: true,
      okText: '卸载',
    }))) return
    setBusyId(s.id)
    try {
      await api.post(`/servers/${s.id}/uninstall-agent`, { confirm: true })
      toast('已卸载 Agent')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusyId(0) }
  }

  const rotateToken = async (s) => {
    if (!(await dialog.confirm({
      title: '轮换令牌',
      message: '当前安装命令立刻失效。需要把新命令再跑一遍才能连上。',
      danger: true,
      okText: '轮换',
    }))) return
    try {
      const d = await api.post(`/servers/${s.id}/rotate-token`)
      if (d.command) setInstall(installFrom(d, d.command))
      toast('令牌已更换')
      load()
    } catch (e) { toast(e.message, 'error') }
  }

  const nodesOf = (id) => ins.filter(x => Number(x.server_id) === Number(id) && isPanelNode(x))
  // 页头与筛选 tab 的计数必须与下方 visible 的筛选谓词同口径：
  // 在线/离线/未安装都按 serverStatus 数（离线只含离线+故障，
  // 未安装单独计）；可升级与谓词一致含 needs_reinstall。
  const statusCount = (st) => list.filter(x => serverStatus(x) === st).length
  const onlineN = statusCount('在线')
  const offlineN = statusCount('离线') + statusCount('故障')
  const freshN = statusCount('未安装')
  const upgradeN = list.filter(x => x.needs_upgrade || x.needs_reinstall).length
  const visible = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return list.filter(s => {
      const st = serverStatus(s)
      if (statusFilter === 'online' && st !== '在线') return false
      if (statusFilter === 'offline' && st !== '离线' && st !== '故障') return false
      if (statusFilter === 'fresh' && st !== '未安装') return false
      if (statusFilter === 'upgrade' && !(s.needs_upgrade || s.needs_reinstall)) return false
      if (!needle) return true
      const names = nodesOf(s.id).map(x => x.name).join(' ')
      const hay = [s.name, s.public_host, s.agent_ver, names]
      return hay.some(x => String(x || '').toLowerCase().includes(needle))
    })
  }, [list, ins, q, statusFilter])

  return (
    <div>
      <PageHead
        title="实例"
        actions={
          <>
            {list.length > 0 ? (
              <button type="button" className="btn-ghost" disabled={syncBusy || upgradeBusy || busyId !== 0} onClick={syncAll}>
                {syncBusy ? '同步中…' : (syncTargets.length ? `同步全部 ${syncTargets.length}` : '同步全部')}
              </button>
            ) : null}
            {list.length > 0 ? (
              <button type="button" className="btn-ghost" disabled={syncBusy || upgradeBusy || busyId !== 0} onClick={upgradeAll}>
                {upgradeBusy ? '升级中…' : (upgradeTargets.length ? `升级全部 ${upgradeTargets.length}` : '升级全部')}
              </button>
            ) : null}
            <button type="button" className="btn-primary" onClick={openCreate}>
              <Icon name="plus" size={15} /> 添加实例
            </button>
          </>
        }
      />
      {pollErr ? <div className="alert-row is-warn mb-4">{pollErr}</div> : null}
      {list.length > 0 && (
        <div className="lk-stats">
          <StatCard label="实例总数" icon="servers" iconTone="is-ink" value={list.length} sub={freshN ? `含未安装 ${freshN} 台` : '全部已安装 Agent'} />
          <StatCard label="在线" icon="chart" iconTone="is-ok" value={onlineN} valueTone="is-ok" sub={`在线率 ${list.length ? Math.round(onlineN * 100 / list.length) : 0}%`} />
          <StatCard label="离线" icon="warning" iconTone="is-bad" value={offlineN} valueTone="is-bad" sub={offlineN ? '需跟进处理' : (freshN ? `另有未安装 ${freshN} 台` : '全部在线')} />
        </div>
      )}
      {list.length > 0 && (
        <div className="lk-toolbar flex flex-col sm:flex-row sm:items-center gap-3 mb-4">
          <SearchInput value={q} onChange={e => setQ(e.target.value)} placeholder="搜索实例 / 地址" />
          <FilterTabs
            value={statusFilter}
            onChange={setStatusFilter}
            items={[['','全部',list.length],['online','在线',onlineN],['offline','离线',offlineN],['fresh','未安装',freshN],['upgrade','可升级',upgradeN]]}
          />
          <div className="lk-tool-note text-[12px] text-ink-mut font-mono sm:ml-auto whitespace-nowrap">
            {onlineN} 在线 / {offlineN} 离线
          </div>
        </div>
      )}
      {!ready ? (
        <div className="card overflow-hidden"><SkeletonRows /></div>
      ) : loadErr && list.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="实例加载失败" hint={loadErr} action={
            <button type="button" className="btn-primary" onClick={load}>重试</button>
          } />
        </div>
      ) : list.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="还没有实例" hint="先起一个名字，添加后把安装命令拿到机器上以 root 执行，再到节点页挂协议。" action={
            <button type="button" className="btn-primary" onClick={openCreate}><Icon name="plus" size={15} /> 添加实例</button>
          } />
        </div>
      ) : visible.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="没有匹配的实例" hint="换个关键词或筛选。" />
        </div>
      ) : (
        <SortableGrid
          items={visible}
          className="lk-grid"
          onPreview={(next) => {
            order.hold()
            setList(prev => putList('servers', spliceById(prev, next), cacheGen()))
          }}
          onCommit={(next) => order.commit(next)}
          renderItem={(s, drag) => {
            const n = nodesOf(s.id).length
            const used = (s.used_up || 0) + (s.used_down || 0)
            const st = serverStatus(s)
            const fresh = st === '未安装'
            const expired = isExpired(s.expires_at)
            const expSoon = !expired && s.expires_at && Number(s.expires_at) * 1000 < Date.now() + 7 * 86400 * 1000
            const quotaPct = s.traffic_limit ? Math.min(100, Math.floor(used * 100 / Number(s.traffic_limit))) : 0
            const cardBusy = busyId === s.id || upgradeBusy || syncBusy
            const cores = parseCores(s.cores)
            const region = regionOf(s)
            const userCount = s.user_count != null ? Number(s.user_count) : (s.users != null ? Number(s.users) : null)
            const dotCls = st === '在线' ? 'is-ok is-live' : st === '未安装' ? 'is-mute' : 'is-bad'
            const wordCls = st === '在线' ? 'is-ok' : st === '未安装' ? 'is-mute' : 'is-bad'
            const band = (() => {
              if (fresh) {
                return { tone: 'info', msg: '还没装 Agent。复制命令到机器上以 root 执行。', label: '复制安装命令', icon: 'copy', onClick: () => showInstall(s.id) }
              }
              if (s.last_error) {
                if (/nftables/i.test(s.last_error)) {
                  return { tone: 'fault', msg: s.last_error, label: s.can_push_nft ? '安装 nftables' : '先升级 Agent', disabled: cardBusy, onClick: () => nftCta(s) }
                }
                if (/wireguard-tools/i.test(s.last_error)) {
                  return { tone: 'fault', msg: s.last_error, label: s.can_push_wg ? '安装 WireGuard' : '先升级 Agent', disabled: cardBusy, onClick: () => wgCta(s) }
                }
                return { tone: 'fault', msg: s.last_error }
              }
              if (s.needs_reinstall) {
                return { tone: 'warn', msg: 'Agent 版本太旧，需要重装', label: '复制安装命令', icon: 'copy', onClick: () => showInstall(s.id) }
              }
              if (s.online && s.needs_upgrade) {
                return { tone: 'warn', msg: '有新版本可用', label: cardBusy ? '升级中…' : '一键升级', disabled: cardBusy, onClick: () => upgradeAgent(s) }
              }
              if (s.online && s.has_clock && clockDrifted(s.clock_skew_ms)) {
                return { tone: 'warn', msg: `时钟${clockOff(s.clock_skew_ms)}，SS 可能连不上`, label: '对齐时间', disabled: cardBusy, onClick: () => syncTime(s) }
              }
              return null
            })()
            const moreItems = [
                    { label: '安装命令', onSelect: () => showInstall(s.id) },
                    { label: '从 CF 同步', onSelect: () => openCF(s) },
                    { label: '改公开地址', onSelect: () => saveHost(s) },
                    { label: '编辑', hint: '名称、端口区间、到期、流量、IPv6、地区', onSelect: () => openEdit(s) },
                    {
                      label: '放行端口',
                      hint: s.can_allow_port ? '放行这台机器自己的防火墙' : (s.online ? '需先升级 Agent' : '需在线'),
                      disabled: !s.online || cardBusy,
                      onSelect: () => openAllow(s),
                    },
                    { label: '推送核心', hint: s.can_push_cores ? '安装或卸载 Xray / sing-box / Mita，也可装 WireGuard、nftables' : (s.online ? '需先升级 Agent' : '需在线'), onSelect: () => openCores(s) },
                    ...(cores.includes('wireguard') ? [{
                      label: '卸载 WireGuard',
                      danger: true,
                      hint: s.can_remove_wg ? '关掉隧道并卸掉 wg、wg-quick' : (s.online ? '需先升级 Agent' : '需在线'),
                      disabled: !s.online || cardBusy,
                      onSelect: () => removeWG(s),
                    }] : []),
                    {
                      label: '对齐时间',
                      hint: s.can_sync_time ? '偏差超过 5 秒会拨正，并尽量打开 NTP' : (s.online ? '需先升级 Agent' : '需在线'),
                      disabled: !s.online || cardBusy,
                      onSelect: () => syncTime(s),
                    },
                    {
                      label: bbrOn(s) ? '恢复系统 TCP' : '开启 BBR',
                      hint: s.can_tune_bbr ? '只改这台机器的 TCP，UDP 节点不变。客户端不用改。' : (s.online ? '需先升级 Agent' : '需在线'),
                      disabled: !s.online || cardBusy,
                      onSelect: () => tuneBBR(s),
                    },
                    { label: '流量上限', onSelect: () => saveLimit(s) },
                    {
                      label: s.disable_ipv6 ? '允许 IPv6' : '禁止 IPv6',
                      hint: s.disable_ipv6 ? '重新获取 IPv6 地址' : '立刻清掉 IPv6 地址，随时可再打开',
                      onSelect: () => toggleIPv6(s),
                    },
                    { sep: true },
                    {
                      label: '一键升级',
                      hint: s.needs_reinstall ? '版本太旧，将打开安装命令' : (s.online ? '升到面板版本并重启' : '需在线'),
                      disabled: !s.online || cardBusy,
                      onSelect: () => upgradeAgent(s),
                    },
                    { label: '轮换令牌', onSelect: () => rotateToken(s) },
                    { sep: true },
                    { label: '一键卸载', danger: true, disabled: !s.online || cardBusy, hint: s.needs_reinstall ? '版本太旧，无法远程卸载' : '同机不删面板', onSelect: () => uninstallAgent(s) },
                    { label: '删除实例', danger: true, onSelect: () => del(s.id) },
                  ]
            return (
              <div key={s.id} id={`server-card-${s.id}`} className={`lk-ecard${s.online ? '' : ' is-off'}${drag.dragging ? ' is-sorting' : ''}${String(s.id) === flashServerId ? ' lk-focus-flash' : ''}`} {...drag.itemProps}>
                <div className="lk-c-head">
                  <DragHandle drag={drag} />
                  <Flag code={region.code} source={region.source} />
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div className="lk-c-name" title={s.name}>{s.name}</div>
                    <div className="lk-c-sub">
                      {s.public_host || '未填公开地址'} · 端口 {formatPortRange(s)}
                    </div>
                    {(expired || expSoon || s.over_quota || quotaPct >= 80) ? (
                      <div style={{ display: 'flex', gap: 5, marginTop: 5, flexWrap: 'wrap' }}>
                        {expired ? <Badge tone="danger">已到期</Badge> : expSoon ? <Badge tone="warn">即将到期</Badge> : null}
                        {s.over_quota ? <Badge tone="danger">流量已满</Badge> : quotaPct >= 80 ? <Badge tone="warn">{quotaPct}%</Badge> : null}
                      </div>
                    ) : null}
                  </div>
                  <span className="lk-sp">
                    {fresh ? <span className="lk-pill is-info">未安装</span> : (
                      <><span className={`lk-dot ${dotCls}`} /><span className={`lk-status-word ${wordCls}`}>{st}</span></>
                    )}
                  </span>
                </div>
                <AlertBand band={band} />
                <div className="lk-c-body">
                  {!fresh && s.online ? <ServerDataPanel s={s} used={used} quotaPct={quotaPct} /> : null}
                  {!fresh && !s.online ? (
                    <div className="lk-usage">
                      <div className="lk-meter-line">
                        <span>已用 <b>{fmtBytes(used)}</b>{s.traffic_limit ? <> / {fmtBytes(Number(s.traffic_limit))}</> : null}</span>
                        <span>{s.traffic_limit ? `${quotaPct}%` : '不限'}</span>
                      </div>
                      <div className="lk-meter"><i className={quotaPct >= 90 ? 'is-bad' : quotaPct >= 70 ? 'is-warn' : ''} style={{ width: `${s.traffic_limit ? Math.max(quotaPct, used ? 3 : 0) : 8}%`, opacity: s.traffic_limit ? 1 : 0.35 }} /></div>
                    </div>
                  ) : null}
                  <div className="lk-c-row">
                    <span className="lk-ric is-green"><Icon name="nodes" size={17} /></span><span className="lk-rl">节点 / 用户</span>
                    <span className="lk-v"><button type="button" className="lk-anchor-link" title="跳到下方该实例的节点分组" onClick={() => document.getElementById(`node-group-${s.id}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' })}>{n} 节点</button>{userCount != null && Number.isFinite(userCount) ? ` · ${userCount} 人` : ''}</span>
                  </div>
                  {!fresh ? (
                  <div className="lk-c-row">
                    <span className="lk-ric is-blue"><Icon name="chart" size={17} /></span><span className="lk-rl">实时速率</span>
                    {s.online ? (
                      s.live ? (
                        <span className="lk-v">↑ {fmtBps(s.net_up_bps)} · ↓ {fmtBps(s.net_down_bps)}</span>
                      ) : (
                        <span className="lk-v is-mut">—</span>
                      )
                    ) : (
                      <span className="lk-v is-mut">超时{s.last_seen ? <span className="lk-reltime">最后在线 {fmtAgo(s.last_seen)}</span> : null}</span>
                    )}
                  </div>
                  ) : null}
                  {cores.length ? (
                    <div className="lk-c-row">
                      <span className="lk-ric is-beige"><Icon name="package" size={17} /></span><span className="lk-rl">核心</span>
                      <span className="lk-v">
                        {cores.map(c => (
                          c === 'wireguard' ? (
                            <button key={c} type="button" className="lk-core-tag is-wireguard" title="卸载 WireGuard" onClick={() => removeWG(s)}>WireGuard</button>
                          ) : (
                            <span key={c} className={`lk-core-tag is-${c}`}>{coreLabel(c)}</span>
                          )
                        ))}
                        {s.online && s.has_tcp && s.congestion === 'bbr' ? <span className="lk-core-tag">BBR</span> : null}
                        {s.disable_ipv6 ? <span className="lk-core-tag">IPv6 关</span> : null}
                      </span>
                    </div>
                  ) : null}
                  <div className="lk-c-row">
                    <span className="lk-ric is-amber"><Icon name="clock" size={17} /></span><span className="lk-rl">Agent / 到期</span>
                    <span className="lk-v is-mut">{s.agent_ver || '未安装'} · {fmtExpires(s.expires_at)}{s.traffic_reset_day ? ` · ${fmtResetDay(s.traffic_reset_day)}清零` : ''}</span>
                  </div>
                </div>
                <div className="lk-c-foot">
                  {s.online && !fresh ? (
                    <button type="button" className="lk-foot-btn is-primary" disabled={cardBusy} onClick={() => sync(s.id)}>
                      <Icon name="refresh" size={15} />同步
                    </button>
                  ) : (
                    <button type="button" className="lk-foot-btn is-primary" onClick={() => showInstall(s.id)}>
                      <Icon name="copy" size={15} />安装命令
                    </button>
                  )}
                  <span className="lk-foot-sep" />
                  <button type="button" className="lk-foot-btn" onClick={() => openEdit(s)}>
                    <Icon name="pencil" size={15} />编辑
                  </button>
                  <span className="lk-foot-sep" />
                  <MoreMenu label="更多" items={moreItems} />
                </div>
              </div>
            )
          }}
        />
      )}

      <Modal open={formOpen} title="添加实例" onClose={() => setFormOpen(false)} footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setFormOpen(false)}>取消</button>
          <button type="submit" form="srv-form" className="btn-primary" disabled={busy}>{busy ? '添加中…' : '添加'}</button>
        </>
      }>
        <form id="srv-form" onSubmit={create} className="space-y-3">
          <Field label="名称">
            <input className="input-field" value={name} onChange={e => setName(e.target.value)} required placeholder="香港-01" autoFocus />
          </Field>
          <Field label="公开地址" hint="客户端连接用的 IP 或域名。托管在 Cloudflare 的可直接拉取。">
            <input className="input-field" value={host} onChange={e => setHost(e.target.value)} placeholder="IP 或域名" />
          </Field>
          <Field label="端口区间" hint="这台机器上新节点不填端口时，在此区间随机。已有节点不受影响。">
            <div className="grid grid-cols-[1fr_auto_1fr] items-center gap-2">
              <input className="input-field font-mono" inputMode="numeric" value={newPortMin} onChange={e => setNewPortMin(e.target.value)} placeholder={String(DEFAULT_PORT_MIN)} />
              <span className="text-[13px] text-ink-mut">–</span>
              <input className="input-field font-mono" inputMode="numeric" value={newPortMax} onChange={e => setNewPortMax(e.target.value)} placeholder={String(DEFAULT_PORT_MAX)} />
            </div>
          </Field>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Field label="到期时间" hint="这台机器的租期。留空不限。">
              <input className="input-field font-mono" type="date" value={newExpires} onChange={e => setNewExpires(e.target.value)} />
            </Field>
            <Field label="流量每月重置" hint="0 = 不提醒。">
              <input className="input-field font-mono" type="number" min="0" max="31" value={newResetDay} onChange={e => setNewResetDay(e.target.value)} />
            </Field>
          </div>
          <label className="flex items-start gap-2 text-[13px] text-ink-soft select-none">
            <input type="checkbox" className="mt-0.5" checked={newDisableIpv6} onChange={e => setNewDisableIpv6(e.target.checked)} />
            <span>
              <span className="font-medium text-ink">禁止 IPv6</span>
              <span className="block text-[12px] text-ink-mut mt-0.5">装上 Agent 后关掉 IPv6 地址。随时可在菜单里打开或关闭。</span>
            </span>
          </label>
          <button type="button" className="row-act" onClick={() => openCF(null)}>从 CF 同步</button>
        </form>
      </Modal>

      <Modal open={!!editSrv} title="编辑实例" onClose={() => setEditSrv(null)} footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setEditSrv(null)}>取消</button>
          <button type="submit" form="srv-edit-form" className="btn-primary" disabled={busy}>{busy ? '保存中…' : '保存'}</button>
        </>
      }>
        <form id="srv-edit-form" onSubmit={saveEdit} className="space-y-3">
          <Field label="名称">
            <input className="input-field" value={edit.name} onChange={e => setEdit({ ...edit, name: e.target.value })} required autoFocus />
          </Field>
          <Field label="公开地址">
            <input className="input-field" value={edit.host} onChange={e => setEdit({ ...edit, host: e.target.value })} placeholder="IP 或域名" />
          </Field>
          <Field label="地区" hint="卡片上的国旗按这里显示。手动选了就不再被 IP 自动识别覆盖；选回「自动识别」则跟随公网 IP 归属地。">
            <select className="input-field" value={edit.region} onChange={e => setEdit({ ...edit, region: e.target.value })}>
              <option value="">
                自动识别{editSrv?.region_auto ? `（当前：${regionName(editSrv.region_auto)} ${String(editSrv.region_auto).toUpperCase()}）` : editSrv?.region_effective ? `（当前：${regionName(editSrv.region_effective)} ${String(editSrv.region_effective).toUpperCase()}）` : '（当前：未知）'}
              </option>
              {REGIONS.map(r => (
                <option key={r.code} value={r.code}>{r.name} {r.code}</option>
              ))}
              {edit.region && !REGIONS.some(r => r.code === edit.region) ? (
                <option value={edit.region}>{regionName(edit.region)} {edit.region}</option>
              ) : null}
            </select>
          </Field>
          <Field label="端口区间" hint="新节点不填端口时在此区间随机。手动填的端口不受限。">
            <div className="grid grid-cols-[1fr_auto_1fr] items-center gap-2">
              <input className="input-field font-mono" inputMode="numeric" value={edit.min} onChange={e => setEdit({ ...edit, min: e.target.value })} />
              <span className="text-[13px] text-ink-mut">–</span>
              <input className="input-field font-mono" inputMode="numeric" value={edit.max} onChange={e => setEdit({ ...edit, max: e.target.value })} />
            </div>
          </Field>
          <Field label="流量上限 G" hint="留空 = 不限。已用流量按这台机器上的线路累计。">
            <input className="input-field font-mono" type="number" min="0" step="0.1" value={edit.gb} onChange={e => setEdit({ ...edit, gb: e.target.value })} />
          </Field>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Field label="到期时间">
              <input className="input-field font-mono" type="date" value={edit.expires} onChange={e => setEdit({ ...edit, expires: e.target.value })} />
            </Field>
            <Field label="流量每月重置日" hint="0 = 未设置">
              <input className="input-field font-mono" type="number" min="0" max="31" value={edit.resetDay} onChange={e => setEdit({ ...edit, resetDay: e.target.value })} />
            </Field>
          </div>
          <label className="flex items-start gap-2 text-[13px] text-ink-soft select-none">
            <input type="checkbox" className="mt-0.5" checked={!!edit.disableIpv6} onChange={e => setEdit({ ...edit, disableIpv6: e.target.checked })} />
            <span>
              <span className="font-medium text-ink">禁止 IPv6</span>
              <span className="block text-[12px] text-ink-mut mt-0.5">关掉后没有 IPv6 地址；取消勾选会重新获取。随时可改。</span>
            </span>
          </label>
        </form>
      </Modal>

      <Modal open={!!allowSrv} title="放行端口" onClose={() => setAllowSrv(null)} footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setAllowSrv(null)}>取消</button>
          <button type="submit" form="srv-allow-form" className="btn-primary" disabled={busy}>{busy ? '放行中…' : '放行'}</button>
        </>
      }>
        {allowSrv ? (
          <form id="srv-allow-form" onSubmit={submitAllow} className="space-y-3">
            <p className="text-[13px] text-ink-mut leading-relaxed">
              只改 {allowSrv.name} 自己的防火墙：已启用的 ufw、firewalld，或策略是 DROP 的 iptables / nftables。
              服务商安全组（例如 Hostdare）不在这台机器上，面板改不到，要去服务商后台放行。
            </p>
            {nodesOf(allowSrv.id).some(x => Number(x.port) > 0) ? (
              <div className="flex flex-wrap gap-1.5">
                {[...new Set(nodesOf(allowSrv.id).map(x => Number(x.port)).filter(p => p > 0))].map(p => (
                  <button key={p} type="button" className={`chip${String(p) === String(allowPort) ? ' is-on' : ''}`} onClick={() => setAllowPort(String(p))}>{p}</button>
                ))}
              </div>
            ) : null}
            <Field label="端口">
              <input className="input-field font-mono" inputMode="numeric" value={allowPort} onChange={e => setAllowPort(e.target.value)} placeholder="40611" required autoFocus />
            </Field>
            <Field label="协议">
              <select className="input-field" value={allowProto} onChange={e => setAllowProto(e.target.value)}>
                <option value="both">TCP 和 UDP</option>
                <option value="tcp">仅 TCP</option>
                <option value="udp">仅 UDP</option>
              </select>
            </Field>
          </form>
        ) : null}
      </Modal>

      <Modal open={!!coreSrv} title="推送核心" onClose={() => setCoreSrv(null)} footer={
        <button type="button" className="btn-ghost" onClick={() => setCoreSrv(null)}>关闭</button>
      }>
        {coreSrv ? (
          <div className="space-y-4">
            <p className="text-[13px] text-ink-mut">
              把内核装到 {coreSrv.name}。不用的可以卸掉。WireGuard 和 nftables 也在这里装。国内机器需先在安装命令里勾选 GitHub 镜像。
            </p>
            {!coreSrv.online ? (
              <div className="notice">Agent 不在线，无法推送或卸载。</div>
            ) : (
              <>
                {!coreSrv.can_push_cores ? (
                  <div className="notice">该 Agent 还不支持推送核心。请先用菜单里的「一键升级」升到当前面板版本。</div>
                ) : (
                  <>
                    <Field label="选择核心">
                      <div className="flex gap-2">
                        <select className="input-field" value={corePick} onChange={e => setCorePick(e.target.value)}>
                          {CORE_OPTIONS.map(c => (
                            <option key={c.id} value={c.id}>{c.label}</option>
                          ))}
                        </select>
                        <button type="button" className="btn-primary shrink-0" disabled={busy || !!pkgKind} onClick={pushCore}>
                          {busy ? '推送中…' : '推送'}
                        </button>
                      </div>
                    </Field>
                    <div>
                      <div className="text-[12px] font-medium text-ink-soft mb-1">已安装</div>
                      {parseCores(coreSrv.cores).length === 0 ? (
                        <div className="text-[13px] text-ink-mut py-2">还没有探测到内核。</div>
                      ) : parseCores(coreSrv.cores).map(c => (
                        <div key={c} className="core-installed">
                          <span className={`core-tag is-${c}`}>{coreLabel(c)}</span>
                          <button type="button" className="row-act" style={{ color: 'var(--color-danger)' }} disabled={busy || !!pkgKind} onClick={() => c === 'wireguard' ? removeWG(coreSrv) : removeCore(c)}>卸载</button>
                        </div>
                      ))}
                    </div>
                  </>
                )}
                <div>
                  <div className="text-[12px] font-medium text-ink-soft mb-1">系统组件</div>
                  <div className="core-installed">
                    <div className="min-w-0">
                      <div className="text-[13px]">WireGuard</div>
                      <div className="text-[12px] text-ink-mut">安装 wg 和 wg-quick。已装则跳过</div>
                    </div>
                    <button type="button" className="btn-primary h-8 shrink-0" disabled={busy || !!pkgKind} onClick={() => installPkg('wg', coreSrv)}>
                      {pkgKind === 'wg' ? '安装中…' : '安装'}
                    </button>
                  </div>
                  <div className="core-installed">
                    <div className="min-w-0">
                      <div className="text-[13px]">nftables</div>
                      <div className="text-[12px] text-ink-mut">拒绝中国 IP 需要。已装则跳过</div>
                    </div>
                    <button type="button" className="btn-primary h-8 shrink-0" disabled={busy || !!pkgKind} onClick={() => installPkg('nft', coreSrv)}>
                      {pkgKind === 'nft' ? '安装中…' : '安装'}
                    </button>
                  </div>
                </div>
              </>
            )}
          </div>
        ) : null}
      </Modal>

      <Modal open={!!install} title="一键安装 Agent" onClose={() => setInstall(null)} wide footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setInstall(null)}>关闭</button>
          <button type="button" className="btn-primary" onClick={async () => {
            try { await copyText(installCmd); toast('已复制') }
            catch { toast('浏览器不允许自动复制，请手动选中命令', 'error') }
          }}>
            <Icon name="copy" size={15} /> 复制
          </button>
        </>
      }>
        <p className="text-[13px] text-ink-mut mb-3">在实例上以 root 执行。明文 http 会自动带 --insecure。</p>
        <pre className="text-[12px] font-mono bg-raised p-3 overflow-x-auto whitespace-pre-wrap">{installCmd}</pre>
        <label className="flex items-start gap-2 mt-3 text-[13px] text-ink-soft">
          <input type="checkbox" className="mt-0.5" checked={cnInstall} onChange={e => setCnInstall(e.target.checked)} />
          <span>
            <span className="font-medium text-ink">国内机器</span>
            <span className="block text-[12px] text-ink-mut mt-0.5">安装脚本和 Agent 都从 GitHub 镜像下载，不依赖这台机器访问面板。内核下载也走镜像。装好后 Agent 仍要能连上面板。</span>
          </span>
        </label>
        {cnInstall ? (
          <div className="mt-3">
            <Field label="镜像地址" hint="国内可访问的 GitHub 前缀，一般不用改。">
              <input className="input-field font-mono" value={ghProxy} onChange={e => setGhProxy(e.target.value)} spellCheck={false} autoComplete="off" />
            </Field>
          </div>
        ) : null}
      </Modal>

      <Modal open={cfOpen} title="从 Cloudflare 同步域名" onClose={() => setCfOpen(false)} wide footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setCfOpen(false)}>取消</button>
          <button type="button" className="btn-primary" disabled={busy || cfLoading || !cfPick} onClick={() => applyCF()}>
            {busy ? '保存中…' : (cfServer?.id ? '设为公开地址' : '填入')}
          </button>
        </>
      }>
        <p className="text-[12px] text-ink-mut leading-relaxed mb-3">
          列出 Token 下已托管的域名。指向这台机器 IP 的会排在前面。橙云代理的记录 REALITY 可能连不上，TLS 节点一般没问题。
        </p>
        {cfLoading ? (
          <div className="text-[13px] text-ink-mut py-6 text-center">正在从 Cloudflare 拉取…</div>
        ) : cfErr ? (
          <div>
            <div className="notice">{cfErr}</div>
            {String(cfErr).includes('Token') ? (
              <a href="/settings?tab=certs" className="row-act mt-3 inline-block">去设置保存 Token</a>
            ) : null}
          </div>
        ) : (
          <>
            {cfDomains.length > 6 ? (
              <div className="mb-3">
                <SearchInput value={cfFilter} onChange={e => setCfFilter(e.target.value)} placeholder="筛选域名" />
              </div>
            ) : null}
            {(() => {
              const needle = cfFilter.trim().toLowerCase()
              const shown = !needle ? cfDomains : cfDomains.filter(d =>
                d.name.includes(needle) || (d.zone || '').includes(needle) || (d.content || '').includes(needle)
              )
              if (!shown.length) {
                return <Empty title="没有可拉取的域名" hint="先把域名 NS 指到 Cloudflare，并确认 Token 绑了这个区。" />
              }
              const selected = cfDomains.find(d => d.name === cfPick)
              return (
                <>
                  <div className="space-y-1.5 max-h-[50vh] overflow-y-auto pr-0.5">
                    {shown.map(d => {
                      const on = cfPick === d.name
                      return (
                        <button
                          type="button"
                          key={d.name}
                          className={`node-pick ${on ? 'is-on' : ''}`}
                          aria-pressed={on}
                          onClick={() => setCfPick(d.name)}
                          onDoubleClick={() => applyCF(d.name)}
                        >
                          <span className={`node-check ${on ? 'is-on' : ''}`}>{on ? '✓' : ''}</span>
                          <span className="min-w-0 flex-1 text-left">
                            <span className="flex items-center gap-1.5 flex-wrap">
                              <span className="text-[13px] font-medium font-mono">{d.name}</span>
                              {d.matched ? <Badge tone="ok">指向本机</Badge> : null}
                              {d.proxied ? <Badge tone="muted">已代理</Badge> : null}
                            </span>
                            <span className="block text-[12px] text-ink-mut mt-0.5 font-mono truncate">
                              {[d.type, d.content].filter(Boolean).join(' · ') || d.zone || 'Zone'}
                            </span>
                          </span>
                        </button>
                      )
                    })}
                  </div>
                  {selected?.proxied ? (
                    <p className="text-[12px] mt-3" style={{ color: 'var(--color-danger)' }}>
                      这条开了 Cloudflare 代理（橙云）。REALITY 需要 DNS only；TLS 节点可以走橙云。
                    </p>
                  ) : null}
                </>
              )
            })()}
          </>
        )}
      </Modal>
      <Modal
        open={syncBusy || !!syncReport}
        title={syncReport ? '同步结果' : '正在同步'}
        onClose={() => { if (!syncBusy) setSyncReport(null) }}
        footer={syncReport ? <button type="button" className="btn-ghost" onClick={() => setSyncReport(null)}>关闭</button> : null}
      >
        {syncReport ? (
          <>
            <p className="text-[13px] mb-3">
              已下发 {syncReport.synced || 0} 台
              {syncReport.failed ? `，失败 ${syncReport.failed} 台` : ''}
              {syncReport.skipped ? `，跳过 ${syncReport.skipped} 台` : ''}。
            </p>
            <UpgradeReportList report={syncReport} />
          </>
        ) : (
          <p className="text-[13px] text-ink-mut leading-relaxed">正在把当前配置下发到在线实例。配置没变的机器不会重启内核。</p>
        )}
      </Modal>
      <Modal
        open={upgradeBusy || !!upgradeReport || !!upgradeNote}
        title={upgradeReport || upgradeNote ? '升级结果' : '正在升级'}
        onClose={() => { if (!upgradeBusy) { setUpgradeReport(null); setUpgradeNote('') } }}
        footer={upgradeReport || upgradeNote ? <button type="button" className="btn-ghost" onClick={() => { setUpgradeReport(null); setUpgradeNote('') }}>关闭</button> : null}
      >
        {upgradeReport ? (
          <>
            <p className="text-[13px] mb-3">
              已升级 {upgradeReport.upgraded || 0} 台
              {upgradeReport.failed ? `，失败 ${upgradeReport.failed} 台` : ''}
              {upgradeReport.skipped ? `，跳过 ${upgradeReport.skipped} 台` : ''}。
            </p>
            <UpgradeReportList report={upgradeReport} />
          </>
        ) : upgradeNote ? (
          <p className="text-[13px] leading-relaxed">{upgradeNote}</p>
        ) : (
          <p className="text-[13px] text-ink-mut leading-relaxed">升级已在面板后台执行，几台一起升，升级后 Agent 会自动重启，线路会断几十秒。结果出来后会显示在这里。</p>
        )}
      </Modal>
    </div>
  )
}

function UpgradeReportList({ report }) {
  const rows = (report?.results || []).filter(row => row.status !== 'skipped' || row.code === 'agent_too_old' || row.code === 'offline')
  if (!rows.length) return null
  return (
    <div className="max-h-[360px] overflow-auto">
      {rows.map(row => (
        <div key={row.id} className="flex items-baseline gap-2 py-2 border-b border-[var(--color-line-soft)] min-w-0">
          <span className="text-[13px] font-medium shrink-0">{row.name}</span>
          <span className={`text-[12px] truncate ${row.status === 'failed' ? 'text-[var(--color-danger)]' : 'text-ink-mut'}`}>
            {row.status === 'upgraded' ? '已升级，正在重启' : row.status === 'synced' ? '已下发' : row.status === 'running' ? '升级中…' : row.status === 'pending' ? '排队中' : (row.error || row.status)}
          </span>
        </div>
      ))}
    </div>
  )
}





