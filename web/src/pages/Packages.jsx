import { useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api } from '../lib/api'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { spliceById } from '../lib/cardOrder'
import { DragHandle, SortableGrid, useCardOrder } from '../components/SortableGrid'
import { asArray } from '../lib/safe'
import { useToast, useDialog } from '../components/Layout'
import { Field, FilterTabs, Icon, Modal, MoreMenu, PageHead, SearchInput, SkeletonRows, StatusWord } from '../components/ui'
import { Capsule, EmptyState } from '../components/kit'
import { NodePreviewList } from '../components/NodePreview'
import { catsForPreset, SubRulePicker, userRulePresets } from '../components/SubRules'
import { SpeedField } from '../components/SpeedField'
import { formatSpeedLimit, kbpsFromForm, speedFormFromKbps } from '../lib/speed'

const emptyForm = {
  name: '', remark: '', user_guide: '', price: '', gb: '', direction: 'oneway', reset_mode: 'anniversary', inbound_ids: [], transit_ids: [], forward_ids: [], multipliers: {},
  speed_value: '', speed_unit: 'mbps', sub_rule_preset: '', sub_rule_categories: [],
  site_filter_mode: '', site_deny_categories: [], site_deny_domains: '',
  leak_protect: false,
}

const siteFilterTabs = [
  ['', '不限制'],
  ['deny', '禁止这些'],
  ['allow', '只允许这些'],
]

const siteDenyGroupOrder = ['社交', '视频', 'AI', '工具']

function catalogGroups(catalog) {
  const by = {}
  for (const c of catalog || []) {
    const g = c.group || '其它'
    if (!by[g]) by[g] = []
    by[g].push(c)
  }
  const order = [...siteDenyGroupOrder]
  for (const g of Object.keys(by)) {
    if (!order.includes(g)) order.push(g)
  }
  return order.filter(g => by[g]?.length).map(g => [g, by[g]])
}

function parseDenyLines(text) {
  return String(text || '').split(/[\s,;]+/).map(s => s.trim()).filter(Boolean)
}

function ruleLine(preset) {
  const hit = userRulePresets.find(([id]) => id === (preset || ''))
  return hit ? hit[1] : (preset || '跟随全局')
}

function accessLine(p) {
  const n = (p.site_deny_categories?.length || 0) + (p.site_deny_domains?.length || 0)
  if (p.site_filter_mode === 'allow') return n ? `只允许 ${n} 项` : '只允许'
  if (p.site_filter_mode === 'deny') return n ? `禁止 ${n} 项` : '禁止'
  return '不限制'
}

function speedLine(p) {
  return p.speed_limit > 0 ? formatSpeedLimit(p.speed_limit) : '不限'
}

function canTransit(n) {
  if (!n || Number(n.owner_user_id)) return false
  if (!n.profile || n.profile === 'port-forward' || n.profile === 'wireguard') return false
  if (n.line_kind === 'chain' || n.exit_uri) return false
  if (n.user_facing === false) return false
  return true
}

function protoShort(profile) {
  switch (profile) {
    case 'vless-reality-vision': return 'Vision'
    case 'vless-reality': return 'REALITY'
    case 'vless-xhttp-tls': return 'XHTTP'
    case 'vless-reality-xhttp': return 'XHTTP+REALITY'
    case 'trojan-tls': return 'Trojan'
    case 'ss2022': return 'SS2022'
    case 'anytls': return 'AnyTLS'
    case 'hysteria2': return 'Hysteria2'
    case 'mieru': return 'Mieru'
    case 'socks5': return 'SOCKS5'
    case 'wireguard': return 'WireGuard'
    case 'port-forward': return '中转'
    default: return profile || ''
  }
}

function selectedInboundIds(pkg, ins = []) {
  const iids = Array.isArray(pkg.inbound_ids) ? pkg.inbound_ids.map(Number).filter(Boolean) : []
  if (iids.length) return iids
  const sids = Array.isArray(pkg.server_ids) ? pkg.server_ids.map(Number).filter(Boolean) : []
  if (sids.length) return ins.filter(x => sids.includes(Number(x.server_id)) && !Number(x.owner_user_id)).map(x => Number(x.id))
  return []
}

function packageNodes(p, ins, servers) {
  const iids = Array.isArray(p.inbound_ids) ? p.inbound_ids.map(Number).filter(Boolean) : []
  const sids = Array.isArray(p.server_ids) ? p.server_ids.map(Number).filter(Boolean) : []
  let nodes = []
  if (iids.length) nodes = iids.map(id => ins.find(x => Number(x.id) === id)).filter(Boolean)
  else if (sids.length) nodes = ins.filter(x => sids.includes(Number(x.server_id)))
  else return { all: true, count: 0, servers: [], names: [], lines: [] }
  nodes = nodes.filter(n => n && n.profile !== 'port-forward' && n.user_facing !== false && !Number(n.owner_user_id))

  const seen = new Set()
  const serverNames = []
  for (const n of nodes) {
    const sid = Number(n.server_id)
    if (seen.has(sid)) continue
    seen.add(sid)
    const s = servers.find(x => Number(x.id) === sid)
    const label = s?.name || n.server_name || ''
    if (label) serverNames.push(label)
  }
  const multById = {}
  if (iids.length && Array.isArray(p.multipliers)) {
    iids.forEach((id, i) => { multById[id] = Number(p.multipliers[i]) })
  }
  const transit = new Set(Array.isArray(p.transit_ids) ? p.transit_ids.map(Number) : [])
  return {
    all: false,
    count: nodes.length || iids.length || sids.length,
    servers: serverNames,
    names: nodes.map(n => n.name).filter(Boolean),
    lines: nodes.map(n => {
      const mult = multById[n.id]
      return {
        id: n.id,
        name: n.name || '',
        proto: protoShort(n.profile),
        mult: mult > 0 && mult !== 1 ? mult : 0,
        transit: transit.has(Number(n.id)),
      }
    }),
  }
}

function trafficLabel(bytes) {
  if (!bytes) return '不限'
  const gb = bytes / 1024 / 1024 / 1024
  const n = Math.round(gb * 1000) / 1000
  return `${n} G`
}

function Metric({ label, value, plain, onClick, title }) {
  if (onClick) {
    return (
      <button type="button" className="metric metric-btn" onClick={onClick} title={title || label} aria-label={title || label}>
        <span className="metric-k">{label}</span>
        <span className={`metric-v${plain ? ' is-plain' : ''}`}>
          {value}
          <span className="metric-affordance">查看</span>
        </span>
      </button>
    )
  }
  return (
    <div className="metric">
      <span className="metric-k">{label}</span>
      <span className={`metric-v${plain ? ' is-plain' : ''}`}>{value}</span>
    </div>
  )
}

function packageUserList(users, packageId) {
  return (users || []).filter(u => u.role !== 'admin' && Number(u.package_id) === Number(packageId))
}

export default function Packages() {
  const toast = useToast()
  const dialog = useDialog()
  const [list, setList] = useState(() => asArray(peekList('packages')))
  const [servers, setServers] = useState(() => asArray(peekList('servers')))
  const [ins, setIns] = useState(() => asArray(peekList('inbounds')))
  const [users, setUsers] = useState(() => asArray(peekList('users')))
  const [forwards, setForwards] = useState([])
  const [userPkg, setUserPkg] = useState(null)
  const [ready, setReady] = useState(() => peekList('packages') !== undefined)
  const [f, setF] = useState(emptyForm)
  const [editId, setEditId] = useState(0)
  const [formOpen, setFormOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [q, setQ] = useState('')
  const [searchParams] = useSearchParams()
  const [pkgQ, setPkgQ] = useState(() => searchParams.get('q') || '')
  const [billFilter, setBillFilter] = useState('')
  const [view, setView] = useState(() => localStorage.getItem('lk-pkg-view') || 'card')
  const [previewPkg, setPreviewPkg] = useState(null)
  const [previewData, setPreviewData] = useState(null)
  const [previewErr, setPreviewErr] = useState('')
  const [previewLoading, setPreviewLoading] = useState(false)
  const previewSeq = useRef(0)
  const [ruleCatalog, setRuleCatalog] = useState([])
  const [denyCatalog, setDenyCatalog] = useState([])
  const [globalCats, setGlobalCats] = useState([])
  const [loadErr, setLoadErr] = useState('')
  const loadRef = useRef(() => {})
  const order = useCardOrder('packages', () => loadRef.current())

  // FE-03：已停留在本页时再跳 ?q=<套餐名>（⌘K 套餐直达）要同步搜索词；
  // 参数缺席时不覆盖手动输入。
  const pkgQParamSeen = useRef(searchParams.get('q'))
  useEffect(() => {
    const qv = searchParams.get('q')
    if (qv !== pkgQParamSeen.current) {
      pkgQParamSeen.current = qv
      if (qv != null) setPkgQ(qv)
    }
  }, [searchParams])

  const load = async () => {
    const started = order.generation()
    try {
      const g = cacheGen()
      const [a, b, c, d, e] = await Promise.all([api.get('/packages'), api.get('/servers'), api.get('/inbounds'), api.get('/users'), api.get('/traffic-forwards')])
      setList(prev => putList('packages', order.applyIncoming(prev, asArray(a.packages), started), g))
      setServers(putList('servers', asArray(b.servers), g))
      setIns(putList('inbounds', asArray(c.inbounds), g))
      setUsers(putList('users', asArray(d.users), g))
      setForwards(asArray(e.forwards))
      setLoadErr('')
      setReady(true)
    } catch (e) {
      setLoadErr(e.message || '加载失败')
      toast(e.message, 'error')
      setReady(true)
    }
  }
  loadRef.current = load
  useEffect(() => { load() }, [])
  useEffect(() => {
    api.get('/settings').then(d => {
      const gp = d.sub_rule_preset || 'balanced'
      const list = Array.isArray(d.sub_rule_catalog) ? d.sub_rule_catalog : []
      setRuleCatalog(list)
      setGlobalCats(Array.isArray(d.sub_rule_categories) ? d.sub_rule_categories : catsForPreset(gp, list))
      setDenyCatalog(Array.isArray(d.site_deny_catalog) ? d.site_deny_catalog : [])
    }).catch(() => {})
  }, [])

  const toggleForward = (id) => {
    const n = Number(id)
    setF(prev => {
      const cur = (prev.forward_ids || []).map(Number)
      const has = cur.includes(n)
      return { ...prev, forward_ids: has ? cur.filter(x => x !== n) : [...cur, n] }
    })
  }

  const toggleNode = (id) => {
    const n = Number(id)
    setF(prev => {
      const has = prev.inbound_ids.includes(n)
      const inbound_ids = has ? prev.inbound_ids.filter(x => x !== n) : [...prev.inbound_ids, n]
      const transit_ids = has
        ? (prev.transit_ids || []).filter(x => Number(x) !== n)
        : (prev.transit_ids || [])
      return { ...prev, inbound_ids, transit_ids }
    })
  }

  const toggleTransit = (id) => {
    const n = Number(id)
    setF(prev => {
      const cur = (prev.transit_ids || []).map(Number)
      const has = cur.includes(n)
      return { ...prev, transit_ids: has ? cur.filter(x => x !== n) : [...cur, n] }
    })
  }

  const toggleServerNodes = (ids) => {
    setF(prev => {
      const set = new Set(prev.inbound_ids)
      const allOn = ids.length && ids.every(id => set.has(id))
      if (allOn) ids.forEach(id => set.delete(id))
      else ids.forEach(id => set.add(id))
      return {
        ...prev,
        inbound_ids: [...set],
        transit_ids: (prev.transit_ids || []).map(Number).filter(id => set.has(id)),
      }
    })
  }

  const resetForm = () => {
    setEditId(0)
    setF(emptyForm)
    setQ('')
  }

  const openCreate = () => {
    resetForm()
    setFormOpen(true)
  }

  const startEdit = (p) => {
    const speed = speedFormFromKbps(p.speed_limit)
    setEditId(p.id)
    setQ('')
    setF({
      name: p.name || '',
      remark: p.remark || '',
      user_guide: p.user_guide || '',
      price: p.price_cents ? String(p.price_cents / 100) : '',
      gb: p.traffic_bytes ? String(Math.round((p.traffic_bytes / 1024 / 1024 / 1024) * 1000) / 1000) : '',
      direction: p.direction || 'oneway',
      inbound_ids: selectedInboundIds(p, ins),
      transit_ids: Array.isArray(p.transit_ids) ? p.transit_ids.map(Number).filter(Boolean) : [],
      forward_ids: Array.isArray(p.forward_ids) ? p.forward_ids.map(Number).filter(Boolean) : [],
      multipliers: Object.fromEntries((selectedInboundIds(p, ins) || []).map((id, i) => [id, p.multipliers?.[i] ?? 1])),
      speed_value: speed.value,
      speed_unit: speed.unit,
      sub_rule_preset: p.sub_rule_preset || '',
      sub_rule_categories: Array.isArray(p.sub_rule_categories) ? p.sub_rule_categories : [],
      site_filter_mode: p.site_filter_mode || '',
      site_deny_categories: Array.isArray(p.site_deny_categories) ? p.site_deny_categories : [],
      site_deny_domains: Array.isArray(p.site_deny_domains) ? p.site_deny_domains.join('\n') : '',
      reset_mode: p.reset_mode === 'anniversary' ? 'anniversary' : '',
      leak_protect: !!p.leak_protect,
    })
    setFormOpen(true)
  }

  const closeForm = () => {
    setFormOpen(false)
    resetForm()
  }

  const save = async (e) => {
    e.preventDefault()
    const name = f.name.trim()
    if (!name) { toast('请填写名称', 'error'); return }
    if (!f.inbound_ids.length && !(f.forward_ids || []).length) {
      toast('请勾选节点或流量中转', 'error')
      return
    }
    const gbRaw = String(f.gb).trim()
    const gb = gbRaw === '' ? 0 : Number(gbRaw)
    if (!Number.isFinite(gb) || gb < 0) { toast('流量无效', 'error'); return }
    const priceRaw = String(f.price ?? '').trim()
    const priceYuan = priceRaw === '' ? 0 : Number(priceRaw)
    if (!Number.isFinite(priceYuan) || priceYuan < 0) { toast('价格无效', 'error'); return }
    const speed = kbpsFromForm(f.speed_value, f.speed_unit)
    if (!Number.isFinite(speed)) { toast('限速无效', 'error'); return }
    const mode = f.site_filter_mode || ''
    const domains = mode ? parseDenyLines(f.site_deny_domains) : []
    if (mode && domains.length > 50) { toast('自定义域名最多 50 个', 'error'); return }
    if (mode === 'allow' && !f.site_deny_categories.length && !domains.length) {
      toast('只允许至少选一个网站', 'error')
      return
    }
    setBusy(true)
    const body = {
      name,
      remark: f.remark.trim(),
      user_guide: f.user_guide || '',
      price_cents: Math.round(priceYuan * 100),
      traffic_bytes: Math.round(gb * 1024 * 1024 * 1024),
      cycle_days: 0,
      direction: f.direction,
      reset_mode: f.reset_mode === 'anniversary' ? 'anniversary' : 'none',
      inbound_ids: f.inbound_ids,
      forward_ids: (f.forward_ids || []).map(Number).filter(Boolean),
      transit_ids: f.inbound_ids.filter(id => (f.transit_ids || []).map(Number).includes(Number(id))),
      multipliers: f.inbound_ids.map(id => {
        const n = Number(f.multipliers?.[id])
        return Number.isFinite(n) && n > 0 ? n : 1
      }),
      speed_limit: speed,
      sub_rule_preset: f.sub_rule_preset || '',
      sub_rule_categories: f.sub_rule_preset ? f.sub_rule_categories : [],
      site_filter_mode: mode,
      site_deny_categories: mode ? f.site_deny_categories : [],
      site_deny_domains: mode ? domains : [],
      leak_protect: !!f.leak_protect,
    }
    const wasEdit = !!editId
    try {
      if (wasEdit) await api.put(`/packages/${editId}`, body)
      else await api.post('/packages', body)
      closeForm()
      toast(wasEdit ? '已保存' : '已创建')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const del = async (id) => {
    if (!(await dialog.confirm({ title: '删除套餐', message: '还有客户绑定时不能删除。', danger: true }))) return
    try {
      await api.del(`/packages/${id}`)
      if (editId === id) closeForm()
      load()
    } catch (e) { toast(e.message, 'error') }
  }

  const closePreview = () => {
    previewSeq.current += 1
    setPreviewPkg(null)
    setPreviewLoading(false)
  }

  // FE-05：预览请求带序号守卫，快速连点 A、B 时 A 的迟到响应不得覆盖 B。
  const openPreview = async (p) => {
    const seq = ++previewSeq.current
    setPreviewPkg(p)
    setPreviewData(null)
    setPreviewErr('')
    setPreviewLoading(true)
    try {
      const d = await api.get(`/packages/${p.id}/nodes`)
      if (seq !== previewSeq.current) return
      setPreviewData(d)
    } catch (e) {
      if (seq !== previewSeq.current) return
      setPreviewErr(e.message || '加载失败')
    } finally {
      if (seq === previewSeq.current) setPreviewLoading(false)
    }
  }

  const pickableIns = useMemo(
    () => ins.filter(x => x.profile !== 'port-forward' && x.user_facing !== false && !Number(x.owner_user_id)),
    [ins],
  )

  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase()
    if (!needle) return pickableIns
    return pickableIns.filter(x => {
      const hay = `${x.name || ''} ${x.profile || ''} ${x.protocol || ''} ${x.port || ''} ${x.server_name || ''} ${x.server_host || ''}`.toLowerCase()
      return hay.includes(needle)
    })
  }, [pickableIns, q])

  const groups = useMemo(() => {
    const by = new Map()
    for (const s of servers) by.set(Number(s.id), { server: s, nodes: [] })
    for (const n of filtered) {
      const sid = Number(n.server_id)
      let g = by.get(sid)
      if (!g) {
        g = {
          server: { id: sid, name: n.server_name || '未命名', public_host: n.server_host || '', online: !!n.server_online },
          nodes: [],
        }
        by.set(sid, g)
      }
      g.nodes.push(n)
    }
    return [...by.values()].filter(g => g.nodes.length)
  }, [servers, filtered])

  return (
    <div>
      <PageHead
        title="套餐"
        actions={
          <button type="button" className="btn-primary" onClick={openCreate}>
            <Icon name="plus" size={15} /> 新建套餐
          </button>
        }
      />
      {!ready ? (
        <div className="card overflow-hidden"><SkeletonRows /></div>
      ) : loadErr && list.length === 0 ? (
        <div className="card overflow-hidden">
          <EmptyState title="套餐加载失败" hint={loadErr} action={
            <button type="button" className="btn-primary" onClick={load}>重试</button>
          } />
        </div>
      ) : list.length === 0 ? (
        <div className="card overflow-hidden">
          <EmptyState title="暂无套餐" hint="勾选节点，再把套餐绑给用户。" action={
            <button type="button" className="btn-primary" onClick={openCreate}><Icon name="plus" size={15} /> 新建套餐</button>
          } />
        </div>
      ) : (
        <>
        <div className="flex flex-col sm:flex-row sm:items-center gap-3 mb-4">
          <SearchInput value={pkgQ} onChange={e => setPkgQ(e.target.value)} placeholder="搜索套餐 / 备注" />
          <FilterTabs value={billFilter} onChange={setBillFilter} items={[
            ['', '全部计费', list.length],
            ['oneway', '单向', list.filter(p => p.direction !== 'twoway').length],
            ['twoway', '双向', list.filter(p => p.direction === 'twoway').length],
          ]} />
          <div className="seg sm:ml-auto" role="group" aria-label="视图">
            <button type="button" className={`seg-item${view === 'card' ? ' is-on' : ''}`} onClick={() => { setView('card'); localStorage.setItem('lk-pkg-view', 'card') }}>卡片</button>
            <button type="button" className={`seg-item${view === 'list' ? ' is-on' : ''}`} onClick={() => { setView('list'); localStorage.setItem('lk-pkg-view', 'list') }}>列表</button>
          </div>
        </div>
        {(() => {
          const needle = pkgQ.trim().toLowerCase()
          const shown = list.filter(p => (!billFilter || (p.direction || 'oneway') === billFilter) && (!needle || `${p.name} ${p.remark || ''}`.toLowerCase().includes(needle)))
          if (shown.length === 0) return <div className="card overflow-hidden"><EmptyState title="没有匹配的套餐" hint="换个关键词或计费筛选。" /></div>
          if (view === 'card') return (
            <div className="pkg-grid">
              {shown.map(p => {
                const meta = packageNodes(p, ins, servers)
                const n = packageUserList(users, p.id).length
                return (
                  <div key={p.id} className="card pkg-card">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="pkg-name truncate">{p.name}</div>
                        <div className="pkg-remark truncate">{p.remark || meta.servers.join(' · ') || '暂无备注'}</div>
                      </div>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, flex: 'none' }}>
                        <span className="pk-status"><i />已上架</span>
                        <span className="uc-f-ic uc-f-menu">
                          <MoreMenu iconOnly items={[
                            { label: '编辑', onSelect: () => startEdit(p) },
                            { label: '预览', onSelect: () => openPreview(p) },
                            { label: '删除', danger: true, onSelect: () => del(p.id) },
                          ]} />
                        </span>
                      </span>
                    </div>
                    <div style={{ fontSize: 'var(--fs-label)', fontWeight: 500, color: 'var(--color-ink-mut)', lineHeight: 1.5, marginTop: 4, fontVariantNumeric: 'tabular-nums' }}>
                      {p.price_cents ? <>价格 ¥{Number.isInteger(p.price_cents / 100) ? p.price_cents / 100 : (p.price_cents / 100).toFixed(2)}/{p.reset_mode === 'anniversary' ? '月' : '周期'}</> : '价格 未设置'}
                    </div>
                    {(() => {
                      const tParts = trafficLabel(p.traffic_bytes).split(' ')
                      const resetTxt = p.reset_mode === 'anniversary' ? '按开通日清零' : '不清零'
                      return (
                        <div className="pk-hero" style={{ marginTop: 12 }}>
                          <div>
                            <div className="pk-hero-lab">流量</div>
                            <div className="pk-hero-num"><b>{tParts[0]}</b>{tParts[1] ? <span>{tParts[1]}</span> : null}</div>
                          </div>
                          <div className="pk-hero-r">
                            <span className="pk-bill">{p.direction === 'twoway' ? '双向计费' : '单向计费'}</span>
                            <span className="pk-hero-sub">{resetTxt}</span>
                          </div>
                        </div>
                      )
                    })()}
                    <div className="pk-checks" style={{ marginTop: 12 }}>
                      <span className="pk-check"><i><Icon name="check" size={10} /></i>{p.speed_limit > 0 ? `限速 ${speedLine(p)}` : '不限速'}</span>
                      <span className="pk-check"><i><Icon name="check" size={10} /></i>{ruleLine(p.sub_rule_preset)}</span>
                      <span className="pk-check"><i><Icon name="check" size={10} /></i>{p.reset_mode === 'anniversary' ? '按开通日清零' : '流量不清零'}</span>
                    </div>
                    <div className="uc-rows">
                      <div className="uc-row">
                        <span className="lk-ric is-amber"><Icon name="clock" size={17} /></span>
                        <span className="uc-rl">清零</span>
                        <span className="uc-rv2"><b>{p.reset_mode === 'anniversary' ? '按开通日清零' : '不清零'} · {p.speed_limit > 0 ? `限速 ${speedLine(p)}` : '不限速'}</b></span>
                      </div>
                      <div className="uc-row">
                        <span className="lk-ric is-green"><Icon name="nodes" size={17} /></span>
                        <span className="uc-rl">可用节点</span>
                        <span className="uc-rv2"><b>{meta.all ? '还没选节点' : `${meta.count} 个 · ${ruleLine(p.sub_rule_preset)}`}</b></span>
                      </div>
                      {accessLine(p) !== '不限制' ? (
                        <div className="uc-row">
                          <span className="lk-ric is-beige"><Icon name="shield" size={17} /></span>
                          <span className="uc-rl">访问限制</span>
                          <span className="uc-rv2"><b>{accessLine(p)}</b></span>
                        </div>
                      ) : null}
                      <div className="uc-row">
                        <span className="lk-ric is-purple"><Icon name="users" size={17} /></span>
                        <span className="uc-rl">在用用户</span>
                        <span className="uc-rv2">
                          <span className="pk-heat" aria-hidden="true">{[5, 8, 11, 13].map((h, i) => <i key={i} className={i < Math.min(4, n) ? 'is-on' : ''} style={{ height: h }} />)}</span>
                          <span className="pk-heat-lab">热度</span>
                          <b><button type="button" className="r-linkbtn" title="查看用这个套餐的用户" onClick={() => setUserPkg(p)}>{n}</button> 人</b>
                        </span>
                      </div>
                    </div>
                    <div className="pkg-card-foot">
                      <button type="button" className="uc-f-main" onClick={() => startEdit(p)}><Icon name="pencil" size={15} /> 编辑</button>
                      <button type="button" className="uc-f-sec" onClick={() => openPreview(p)}><Icon name="eye" size={16} /> 预览</button>
                    </div>
                  </div>
                )
              })}
            </div>
          )
          return null
        })()}
        {view === 'list' && (
        <div className="row-wrap is-scroll">
        <div className="row-head row-pkg">
          <div>套餐</div><div className="r-num">流量</div><div>计费</div><div className="r-num">节点</div>
          <div className="r-num">用户</div><div>清零</div><div>限速</div><div>分流</div>
          <div>访问</div><div>防泄漏</div><div></div>
        </div>
        <SortableGrid
          items={list.filter(p => (!billFilter || (p.direction || 'oneway') === billFilter) && (!pkgQ.trim() || `${p.name} ${p.remark || ''}`.toLowerCase().includes(pkgQ.trim().toLowerCase())))}
          className="machine-grid row-table row-pkg"
          onPreview={(next) => {
            order.hold()
            setList(prev => putList('packages', spliceById(prev, next), cacheGen()))
          }}
          onCommit={(next) => order.commit(next)}
          renderItem={(p, drag) => {
            const pkgUsers = packageUserList(users, p.id)
            const n = pkgUsers.length
            const meta = packageNodes(p, ins, servers)
            const fwLines = (p.forward_ids || []).map(id => forwards.find(x => Number(x.id) === Number(id))).filter(Boolean)
            const nodeTip = meta.names.length ? meta.names.join('、') : (meta.servers.join(' · ') || undefined)
            return (
              <div key={p.id} className={`row-item is-pkg${drag.dragging ? ' is-sorting' : ''}`} {...drag.itemProps}>
                <div className="r-name">
                  <DragHandle drag={drag} />
                  <div className="min-w-0 flex-1">
                    <div className="r-title"><span className="machine-name truncate">{p.name}</span></div>
                    <div className="r-sub">
                      <span className="truncate" title={nodeTip}>{p.remark || meta.servers.join(' · ') || (meta.all ? '还没选节点' : '暂无备注')}</span>
                      {fwLines.length ? <span>流量中转 {fwLines.length}</span> : null}
                    </div>
                  </div>
                </div>
                <div className="r-cell r-num">{trafficLabel(p.traffic_bytes)}</div>
                <div className="r-cell">{p.direction === 'twoway' ? '双向' : '单向'}</div>
                <div className="r-cell r-num" title={nodeTip}>{meta.all ? '0' : String(meta.count)}</div>
                <div className="r-cell r-num">
                  <button type="button" className="r-linkbtn" title="查看用这个套餐的用户" onClick={(e) => { e.stopPropagation(); setUserPkg(p) }}>{n}</button>
                </div>
                <div className="r-cell">{p.reset_mode === 'anniversary' ? '按开通日' : '不清零'}</div>
                <div className="r-cell">{speedLine(p)}</div>
                <div className="r-cell">{ruleLine(p.sub_rule_preset)}</div>
                <div className="r-cell">{accessLine(p)}</div>
                <div className="r-cell">{p.leak_protect ? '开' : '关'}</div>
                <div className="r-cell r-acts">
                  <button type="button" className="row-act" onClick={() => openPreview(p)}>预览</button>
                  <MoreMenu iconOnly items={[
                    { label: '编辑', onSelect: () => startEdit(p) },
                    { label: '预览', onSelect: () => openPreview(p) },
                    { label: '删除', danger: true, onSelect: () => del(p.id) },
                  ]} />
                </div>
              </div>
            )
          }}
        />
        </div>
        )}
        </>
      )}
      <Modal open={formOpen} title={editId ? '编辑套餐' : '新建套餐'} onClose={closeForm} size="lg" footer={
        <>
          <button type="button" className="btn-ghost" onClick={closeForm}>取消</button>
          <button type="submit" form="pkg-form" className="btn-primary" disabled={busy}>{busy ? '保存中…' : (editId ? '保存' : '创建')}</button>
        </>
      }>
        <form id="pkg-form" onSubmit={save} className="space-y-4">
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <Field label="名称">
              <input className="input-field" value={f.name} onChange={e => setF({ ...f, name: e.target.value })} required autoFocus />
            </Field>
            <Field label={f.reset_mode === 'anniversary' ? '每月流量 G' : '流量 G'} hint="留空 = 不限">
              <input className="input-field font-mono" type="number" min="0" step="0.1" value={f.gb} onChange={e => setF({ ...f, gb: e.target.value })} />
            </Field>
            <div>
              <div className="text-[12px] font-medium text-ink-soft mb-1.5">计费</div>
              <div className="seg" role="group" aria-label="计费">
                <button type="button" className={`seg-item${f.direction === 'oneway' ? ' is-on' : ''}`} onClick={() => setF({ ...f, direction: 'oneway' })}>单向</button>
                <button type="button" className={`seg-item${f.direction === 'twoway' ? ' is-on' : ''}`} onClick={() => setF({ ...f, direction: 'twoway' })}>双向</button>
              </div>
              <div className="text-[12px] text-ink-mut mt-1.5">{f.direction === 'twoway' ? '上行 + 下行计入额度' : '只计下行'}</div>
            </div>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="价格（元）" hint="留空 = 未设置价格。只作展示与记录，不参与计费。">
            <input className="input-field font-mono" type="number" min="0" step="0.01" value={f.price} onChange={e => setF({ ...f, price: e.target.value })} placeholder="例如 29.90" />
          </Field>
          <Field label="备注（仅管理员可见）" hint="只在管理面板显示，永远不会出现在用户侧">
            <input className="input-field" maxLength={200} value={f.remark} onChange={e => setF({ ...f, remark: e.target.value })} placeholder="例如：月付家宽，不写进订阅" />
          </Field>
          </div>
          <Field label="使用说明（用户可见，会随配置下发）" hint="显示在用户的订阅页和「我的节点」页，并印在 WireGuard 配置文件的开头。纯文本，可换行；改完老用户刷新即见新版。订阅链接本身带不了文字。">
            <textarea
              className="input-field"
              rows={5}
              maxLength={2000}
              value={f.user_guide}
              onChange={e => setF({ ...f, user_guide: e.target.value })}
              placeholder={'例如：\n1. 先装官方 WireGuard 客户端，导入本页复制的配置。\n2. 自备前置：在「我的节点」页给节点填前置地址，订阅会自动用新地址。\n3. 连不上先重启客户端，还不行再找管理员。'}
            />
            <div className="text-[12px] text-ink-mut mt-1">{(f.user_guide || '').length} / 2000</div>
          </Field>
          <div>
            <div className="text-[12px] font-medium text-ink-soft mb-1.5">每月清零</div>
            <div className="seg" role="group" aria-label="每月清零">
              <button type="button" className={`seg-item${f.reset_mode === 'anniversary' ? ' is-on' : ''}`} onClick={() => setF({ ...f, reset_mode: 'anniversary' })}>按开通日</button>
              <button type="button" className={`seg-item${f.reset_mode !== 'anniversary' ? ' is-on' : ''}`} onClick={() => setF({ ...f, reset_mode: '' })}>不清零</button>
            </div>
            <div className="text-[12px] text-ink-mut mt-1.5">
              {f.reset_mode === 'anniversary'
                ? '新开的号记下今天是几号，以后每月这一天清已用流量。首月按整月计。已有用户不会自动改。'
                : '不按月清零。保存后已有用户的重置日也不会被改掉。'}
            </div>
          </div>
          <div>
            <div className="pkg-section-head">
              <div>
                <div className="text-[12px] font-medium text-ink-soft">节点</div>
                <div className="text-[12px] text-ink-mut mt-0.5">
                  {f.inbound_ids.length ? `已选 ${f.inbound_ids.length} / ${pickableIns.length}` : '请勾选节点，不选则套餐里没有节点'}
                  {(f.transit_ids || []).length ? `，其中 ${(f.transit_ids || []).length} 个可当中转入口` : ''}
                </div>
                <div className="text-[12px] text-ink-mut mt-0.5">
                  勾上「中转」后，这个节点所在的机器可以给套餐用户当入口。用户自己建链式和端口转发，只在他自己的账号里，流量也算他的。不勾则还是普通订阅节点。
                </div>
              </div>
              <div className="flex gap-2 shrink-0">
                {filtered.length > 0 && (
                  <button type="button" className="row-act" onClick={() => setF(prev => {
                    const ids = filtered.map(x => Number(x.id))
                    const keep = new Set(ids)
                    return { ...prev, inbound_ids: ids, transit_ids: (prev.transit_ids || []).map(Number).filter(id => keep.has(id)) }
                  })}>全选</button>
                )}
                {f.inbound_ids.length > 0 && (
                  <button type="button" className="row-act" onClick={() => setF({ ...f, inbound_ids: [], transit_ids: [] })}>清空</button>
                )}
              </div>
            </div>
            {pickableIns.length > 6 && (
              <div className="mb-2">
                <SearchInput value={q} onChange={e => setQ(e.target.value)} placeholder="搜索节点 / 协议 / 端口" />
              </div>
            )}
            {pickableIns.length === 0 ? (
              <div className="text-[13px] text-ink-mut py-3">还没有节点。先到「节点」增加节点。</div>
            ) : groups.length === 0 ? (
              <div className="text-[13px] text-ink-mut py-3">没有匹配的节点。</div>
            ) : (
              <div className="pkg-pick-list">
                {groups.map(g => {
                  const ids = g.nodes.map(x => Number(x.id))
                  const picked = ids.filter(id => f.inbound_ids.includes(id)).length
                  const allOn = picked === ids.length && ids.length > 0
                  return (
                    <div key={g.server.id} className="pkg-group">
                      <button
                        type="button"
                        className="pkg-group-head"
                        onClick={() => toggleServerNodes(ids)}
                        aria-pressed={allOn}
                      >
                        <div className="min-w-0 flex items-center gap-2">
                          <span className="pkg-server truncate">{g.server.name}</span>
                          <StatusWord online={!!g.server.online} />
                          <span className="text-[12px] text-ink-mut font-mono truncate">{g.server.public_host || ''}</span>
                        </div>
                        <span className="text-[12px] text-ink-mut tabular-nums shrink-0">
                          {picked}/{ids.length}
                        </span>
                      </button>
                      {g.nodes.map(n => {
                        const on = f.inbound_ids.includes(Number(n.id))
                        return (
                          <div key={n.id} className={`pkg-node${on ? ' is-on' : ''}`}>
                            <button
                              type="button"
                              className="pkg-node-hit"
                              onClick={() => toggleNode(n.id)}
                              aria-pressed={on}
                            >
                              <span className={`node-check${on ? ' is-on' : ''}`} aria-hidden>{on ? <Icon name="check" size={12} /> : null}</span>
                              <span className="pkg-node-copy">
                                <span className="pkg-node-title">
                                  <span className={`pkg-node-name truncate${n.enabled === false ? ' text-ink-mut' : ''}`}>{n.name}</span>
                                  {n.line_kind === 'chain' ? <Capsule tone="muted">链式</Capsule> : null}
                                  {n.enabled === false ? <Capsule tone="muted">停用</Capsule> : null}
                                </span>
                                <span className="pkg-node-meta">
                                  <span>{protoShort(n.profile)}</span>
                                  <span className="pkg-node-port">:{n.port}</span>
                                </span>
                              </span>
                            </button>
                            {on ? (
                              <div className="pkg-node-acts" onClick={e => e.stopPropagation()}>
                                {canTransit(n) ? (
                                  <button
                                    type="button"
                                    className={`pkg-transit${(f.transit_ids || []).map(Number).includes(Number(n.id)) ? ' is-on' : ''}`}
                                    aria-pressed={(f.transit_ids || []).map(Number).includes(Number(n.id))}
                                    onClick={() => toggleTransit(n.id)}
                                  >
                                    中转
                                  </button>
                                ) : null}
                                <label className="pkg-mult-wrap">
                                  倍率
                                  <input
                                    className="input-field pkg-mult tabular-nums"
                                    type="number"
                                    min="0.1"
                                    step="0.1"
                                    aria-label={`${n.name} 倍率`}
                                    value={f.multipliers?.[n.id] ?? 1}
                                    onChange={e => setF(prev => ({ ...prev, multipliers: { ...prev.multipliers, [n.id]: e.target.value } }))}
                                  />
                                </label>
                              </div>
                            ) : null}
                          </div>
                        )
                      })}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
          <div>
            <div className="pkg-section-head">
              <div>
                <div className="text-[12px] font-medium text-ink-soft">流量中转</div>
                <div className="text-[12px] text-ink-mut mt-0.5">
                  {(f.forward_ids || []).length ? `已选 ${(f.forward_ids || []).length} / ${forwards.length}` : '可选。勾选后订阅地址换成入口，协议和账号仍是落地节点的。'}
                </div>
              </div>
            </div>
            {forwards.length === 0 ? (
              <div className="text-[13px] text-ink-mut py-3">还没有流量中转。先到「中转」新建。</div>
            ) : (
              <div className="pkg-pick-list">
                {forwards.map(fw => {
                  const on = (f.forward_ids || []).map(Number).includes(Number(fw.id))
                  const path = [fw.entry_server_name, ...(fw.hops || []).map(h => h.server_name), fw.landing_name].filter(Boolean).join(' → ')
                  return (
                    <div key={fw.id} className={`pkg-node${on ? ' is-on' : ''}`}>
                      <button type="button" className="pkg-node-hit" onClick={() => toggleForward(fw.id)} aria-pressed={on}>
                        <span className={`node-check${on ? ' is-on' : ''}`} aria-hidden>{on ? <Icon name="check" size={12} /> : null}</span>
                        <span className="pkg-node-copy">
                          <span className="pkg-node-title">
                            <span className="pkg-node-name truncate">{fw.name || '流量中转'}</span>
                            {fw.enabled === false ? <Capsule tone="muted">停用</Capsule> : null}
                          </span>
                          <span className="pkg-node-meta">
                            <span>{path || '流量中转'}</span>
                            {fw.entry_port ? <span className="pkg-node-port">:{fw.entry_port}</span> : null}
                          </span>
                        </span>
                      </button>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
          <label className="flex items-start gap-2 text-[13px] text-ink-soft select-none">
            <input type="checkbox" className="mt-0.5" checked={!!f.leak_protect} onChange={e => setF({ ...f, leak_protect: e.target.checked })} />
            <span>
              <span className="font-medium text-ink">防泄漏</span>
              <span className="block text-[12px] text-ink-mut mt-0.5">打开后，Clash Meta 和 sing-box 会走 TUN，DNS 和未匹配流量进代理。这个套餐里已有的用户，下次刷新订阅就会生效。需要客户端管理员权限。局域网仍直连，打印机可能要重新设一下。URI、小火箭、v2rayN 不受影响。</span>
            </span>
          </label>
          <div>
            <div className="text-[12px] font-medium text-ink-soft">开户默认</div>
            <p className="text-[12px] text-ink-mut mt-0.5 mb-3">只对之后开户或换套餐生效，不会改已经开好的用户。</p>
            <div className="space-y-4">
              <SpeedField
                value={f.speed_value}
                unit={f.speed_unit}
                onChange={next => setF({ ...f, speed_value: next.value, speed_unit: next.unit })}
                hint="留空 = 不限"
              />
              <div>
                <div className="text-[12px] font-medium text-ink-soft mb-1.5">分流规则</div>
                <p className="text-[12px] text-ink-mut mb-2">空则跟随「分流」的全局规则。只影响 Clash Meta / sing-box。</p>
                <SubRulePicker
                  preset={f.sub_rule_preset}
                  cats={f.sub_rule_preset ? f.sub_rule_categories : globalCats}
                  catalog={ruleCatalog}
                  onPreset={(id) => {
                    setF(prev => ({
                      ...prev,
                      sub_rule_preset: id,
                      sub_rule_categories: !id ? [] : (id === 'custom' ? prev.sub_rule_categories : catsForPreset(id, ruleCatalog)),
                    }))
                  }}
                  onToggle={(name) => {
                    setF(prev => {
                      const cur = prev.sub_rule_categories || []
                      const next = cur.includes(name) ? cur.filter(x => x !== name) : [...cur, name]
                      return { ...prev, sub_rule_preset: 'custom', sub_rule_categories: next }
                    })
                  }}
                  items={userRulePresets}
                />
              </div>
              <div>
                <div className="text-[12px] font-medium text-ink-soft mb-1.5">访问限制</div>
                <p className="text-[12px] text-ink-mut mb-2">在节点上拦截。Mieru 无效。</p>
                <FilterTabs
                  value={f.site_filter_mode}
                  onChange={(mode) => setF({ ...f, site_filter_mode: mode })}
                  items={siteFilterTabs}
                />
                {f.site_filter_mode ? (
                  <div className="space-y-4 mt-3">
                    {catalogGroups(denyCatalog).map(([g, items]) => (
                      <div key={g}>
                        <div className="kicker mb-2">{g}</div>
                        <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
                          {items.map(c => {
                            const on = f.site_deny_categories.includes(c.name)
                            return (
                              <button
                                key={c.name}
                                type="button"
                                className={`node-pick ${on ? 'is-on' : ''}`}
                                onClick={() => setF(prev => ({
                                  ...prev,
                                  site_deny_categories: on
                                    ? prev.site_deny_categories.filter(x => x !== c.name)
                                    : [...prev.site_deny_categories, c.name],
                                }))}
                              >
                                <span className={`node-check ${on ? 'is-on' : ''}`}>{on ? '✓' : ''}</span>
                                <span className="text-[13px] leading-snug">{c.label}</span>
                              </button>
                            )
                          })}
                        </div>
                      </div>
                    ))}
                    <Field label="自定义域名" hint="每行一个，域名或 IP。最多 50 个。">
                      <textarea
                        className="input-field"
                        rows={3}
                        value={f.site_deny_domains}
                        onChange={e => setF({ ...f, site_deny_domains: e.target.value })}
                        placeholder="example.com"
                      />
                    </Field>
                  </div>
                ) : null}
              </div>
            </div>
          </div>
        </form>
      </Modal>
      <Modal open={!!previewPkg} title={previewPkg ? `${previewPkg.name} 的节点` : '预览'} onClose={closePreview} size="lg" footer={
        <button type="button" className="btn-ghost" onClick={closePreview}>关闭</button>
      }>
        <p className="text-[12px] text-ink-mut mb-3">只读预览这个套餐进订阅的节点，不是管理员自己的订阅。</p>
        <NodePreviewList data={previewData} error={previewErr} loading={previewLoading} />
      </Modal>
      <Modal open={!!userPkg} title={userPkg ? `${userPkg.name} 的用户` : '用户'} onClose={() => setUserPkg(null)} footer={
        <button type="button" className="btn-ghost" onClick={() => setUserPkg(null)}>关闭</button>
      }>
        {userPkg ? (() => {
          const rows = packageUserList(users, userPkg.id)
          if (!rows.length) return <div className="text-[13px] text-ink-mut py-2">还没有用户用这个套餐。</div>
          return (
            <div className="pkg-user-list">
              {rows.map(u => (
                <div key={u.id} className="pkg-user-row">
                  <span className="pkg-user-name">{u.username}</span>
                  {u.remark ? <span className="pkg-user-remark">{u.remark}</span> : null}
                  {u.enabled === false ? <Capsule tone="muted">停用</Capsule> : null}
                </div>
              ))}
            </div>
          )
        })() : null}
      </Modal>
    </div>
  )
}




