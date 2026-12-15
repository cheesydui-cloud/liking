import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'
import { api } from '../lib/api'
import { noteApply } from '../lib/applyNote'
import { copyText } from '../lib/copy'
import { formatPortRange, serverPortRange } from '../lib/ports'
import { isPanelNode, nodeStatus, serverHasCore } from '../lib/status'
import { landingText } from '../lib/forwards'
import { useToast, useDialog } from '../components/Layout'
import { coreLabel } from '../lib/display'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { spliceById } from '../lib/cardOrder'
import { DragHandle, SortableGrid, useCardOrder } from '../components/SortableGrid'
import { startPoll } from '../lib/poll'
import { createOpLock } from '../lib/opLock'
import { asArray, isAbort } from '../lib/safe'
import { DEST_PRESETS, destHostOf, destLabel, formatDest, serverIsOnline, sortDests } from '../lib/dest'
import { Field, FilterTabs, Icon, Modal, MoreMenu, PageHead, SearchInput, SkeletonRows, fmtBps, fmtBytes, fmtDateShort } from '../components/ui'
import Flag, { regionOf } from '../components/Flag'
import { daily7Of } from '../lib/cardBits'
import { Capsule, EmptyState, Ring, SparkBars, StatCard } from '../components/kit'

function DestPicker({ value, onChange, server }) {
  const toast = useToast()
  const box = useRef(null)
  const probedKey = useRef('')
  const destsRef = useRef([])
  const abortRef = useRef(null)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [rows, setRows] = useState({})
  const online = serverIsOnline(server)
  const sid = Number(server?.id) || 0

  const dests = useMemo(() => {
    const seen = new Set()
    const out = []
    const add = (d) => {
      const x = formatDest(d)
      if (!x || seen.has(x)) return
      seen.add(x)
      out.push(x)
    }
    DEST_PRESETS.forEach(add)
    add(value)
    return out
  }, [value])
  destsRef.current = dests

  const probe = async (force) => {
    if (!sid || !online) return
    const key = String(sid)
    if (!force && probedKey.current === key) return
    abortRef.current?.abort()
    const ac = new AbortController()
    abortRef.current = ac
    setBusy(true)
    try {
      const d = await api.post(`/servers/${sid}/dest-probe`, { dests: destsRef.current }, ac.signal)
      if (ac.signal.aborted) return
      const map = {}
      for (const r of asArray(d.results)) {
        map[formatDest(r.dest || r.host)] = r
      }
      setRows(map)
      probedKey.current = key
    } catch (e) {
      if (isAbort(e) || ac.signal.aborted) return
      if (force) toast(e.message, 'error')
    } finally {
      if (abortRef.current === ac) setBusy(false)
    }
  }

  useEffect(() => {
    probedKey.current = ''
    setRows({})
    abortRef.current?.abort()
    setBusy(false)
  }, [server?.id])

  useEffect(() => {
    if (open && online) probe(false)
  }, [open, sid, online])

  useEffect(() => {
    const onDoc = (e) => {
      if (box.current && !box.current.contains(e.target)) setOpen(false)
    }
    const onKey = (e) => { if (e.key === 'Escape') setOpen(false) }
    document.addEventListener('mousedown', onDoc)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDoc)
      document.removeEventListener('keydown', onKey)
    }
  }, [])

  useEffect(() => () => abortRef.current?.abort(), [])

  const sorted = useMemo(() => sortDests(dests, rows), [dests, rows])

  return (
    <div ref={box}>
      <div className="dest-picker-row">
        <input
          className="input-field font-mono"
          value={value}
          onChange={e => onChange(e.target.value)}
          onFocus={() => setOpen(true)}
          placeholder="azure.microsoft.com:443"
          autoComplete="off"
          spellCheck={false}
        />
        <button
          type="button"
          className="row-act dest-picker-probe"
          disabled={!online || busy}
          onClick={() => { setOpen(true); probe(true) }}
        >
          {busy ? '测量中…' : '测延迟'}
        </button>
      </div>
      {open ? (
        <div className="dest-menu">
          {sorted.map(d => {
            const host = destHostOf(d)
            const r = rows[d]
            return (
              <button
                type="button"
                key={d}
                className={`dest-menu-item${formatDest(value) === d ? ' is-on' : ''}`}
                onClick={() => { onChange(d); setOpen(false) }}
              >
                <span className="font-mono truncate min-w-0">{destLabel(host, r, busy)}</span>
              </button>
            )
          })}
        </div>
      ) : null}
    </div>
  )
}

const FINGERPRINTS = ['safari', 'ios', 'chrome', 'firefox', 'android', 'edge', 'qq', 'random', 'randomized']
const DEFAULT_FINGERPRINT = 'safari'

const emptyLine = {
  server_id: 0, name: '', profile: 'vless-reality-vision', port: '', listen: '0.0.0.0',
  line_kind: 'direct', exit_inbound_id: 0, exit_uri: '', cert_id: 0, enabled: true, reject_cn: false,
  dest: 'www.cloudflare.com:443', sni: '', path: '', host: '', mode: 'auto',
  method: '2022-blake3-aes-256-gcm', transport: 'BOTH',
  obfs: true, masquerade: 'https://www.cloudflare.com', up_mbps: '', down_mbps: '',
  wg_network: '10.7.0.0/24', wg_address: '10.7.0.1/24', ts_hostname: '',
  fingerprint: DEFAULT_FINGERPRINT, short_ids: '', xver: 0, spider_x: '',
  min_version: '1.3', alpn: 'h2,http/1.1', reject_unknown_sni: true,
  rotate_keys: false, settings: {},
}

function csv(s) {
  return String(s || '').split(/[,\s]+/).map(x => x.trim()).filter(Boolean)
}

function isReality(profile) {
  return String(profile).startsWith('vless-reality')
}

function needsTLS(profile) {
  return profile === 'vless-xhttp-tls' || profile === 'trojan-tls' || profile === 'anytls'
}

function usedPortsText(server, list, excludeId = 0) {
  const serverId = server?.id
  const { min, max } = serverPortRange(server)
  const ports = list
    .filter(x => Number(x.server_id) === Number(serverId) && Number(x.id) !== Number(excludeId))
    .map(x => x.port)
  const used = ports.length ? `已用 ${[...new Set(ports)].sort((a, b) => a - b).join('、')}` : '这台实例还没有节点'
  return `不填则在 ${min}–${max} 随机，避开已用端口。${used}`
}

function parseWGNet(s) {
  const [ip, bits] = String(s || '').trim().split('/')
  const parts = ip.split('.').map(Number)
  const prefix = Number(bits)
  if (parts.length !== 4 || parts.some(n => !Number.isInteger(n) || n < 0 || n > 255)) return null
  if (!Number.isInteger(prefix) || prefix < 0 || prefix > 32) return null
  const num = parts[0] * 16777216 + parts[1] * 65536 + parts[2] * 256 + parts[3]
  const mask = prefix === 0 ? 0 : (0xffffffff << (32 - prefix)) >>> 0
  return { num: (num & mask) >>> 0, mask }
}

function wgNetsOverlap(a, b) {
  if (!a || !b) return false
  return (b.num & a.mask) === a.num || (a.num & b.mask) === b.num
}

function nextWireGuardNet(list) {
  const used = (list || [])
    .filter(x => x?.profile === 'wireguard')
    .map(x => parseWGNet(inboundSettings(x).network || '10.7.0.0/24'))
    .filter(Boolean)
  for (let oct = 7; oct <= 255; oct++) {
    const base = 10 * 16777216 + oct * 65536
    const cand = { num: base >>> 0, mask: 0xffffff00 }
    if (used.some(n => wgNetsOverlap(cand, n))) continue
    const ip = (n) => [n >>> 24, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join('.')
    return {
      wg_network: `${ip(base)}/24`,
      wg_address: `${ip(base + 1)}/24`,
    }
  }
  return { wg_network: '10.7.0.0/24', wg_address: '10.7.0.1/24' }
}

function inboundSettings(inb) {
  const st = inb?.settings
  if (!st) return {}
  if (typeof st === 'string') {
    try { return JSON.parse(st) || {} } catch { return {} }
  }
  return st
}

function inboundParamRows(inb) {
  const st = inboundSettings(inb)
  const short = Array.isArray(st.short_ids) ? st.short_ids.filter(Boolean).join(',') : (st.short_id || '')
  const names = Array.isArray(st.server_names) ? st.server_names.filter(Boolean).join(',') : ''
  const alpn = Array.isArray(st.alpn) ? st.alpn.filter(Boolean).join(',') : st.alpn
  return [
    ['名称', inb.name],
    ['节点', [inb.server_name, inb.server_host].filter(Boolean).join(' ')],
    ['协议', inb.profile],
    ['端口', String(inb.port || '')],
    ['dest', st.dest],
    ['server_names', names],
    ['sni', st.sni],
    ['path', st.path],
    ['host', st.host],
    ['mode', st.mode],
    ['public_key', inb.profile === 'wireguard' ? '' : st.public_key],
    ['short_id', short],
    ['fingerprint', st.fingerprint],
    ['spider_x', st.spider_x],
    ['xver', st.xver === 0 || st.xver ? String(st.xver) : ''],
    ['min_version', st.min_version],
    ['alpn', alpn],
    ['reject_unknown_sni', st.reject_unknown_sni === false ? '否' : (st.reject_unknown_sni ? '是' : '')],
    ['method', st.method],
    ['server_password', st.server_password],
    ['transport', st.transport],
    ['隧道网段', st.network],
    ['本机地址', st.address],
    ['本机公钥', st.public_key && inb.profile === 'wireguard' ? st.public_key : ''],
    ['obfs', st.obfs === true ? 'salamander' : (st.obfs === false ? '关' : '')],
    ['obfs_password', st.obfs_password],
    ['masquerade', st.masquerade],
    ['up_mbps', st.up_mbps ? String(st.up_mbps) : ''],
    ['down_mbps', st.down_mbps ? String(st.down_mbps) : ''],
    ['dest_host', st.dest_host],
    ['dest_port', st.dest_port],
    ['network', inb.profile === 'wireguard' ? '' : st.network],
  ].filter(([, v]) => v)
}

function hasAdvanced(st) {
  if (!st) return false
  if (st.fingerprint && st.fingerprint !== 'safari' && st.fingerprint !== 'chrome') return true
  if (Array.isArray(st.short_ids) && st.short_ids.length > 1) return true
  if (st.min_version && st.min_version !== '1.3') return true
  if (st.reject_unknown_sni === false) return true
  if (Number(st.xver) > 0) return true
  if (st.spider_x) return true
  if (st.host) return true
  if (st.mode && st.mode !== 'auto') return true
  if (st.obfs === false) return true
  if (st.masquerade && st.masquerade !== 'https://www.cloudflare.com') return true
  if (Number(st.up_mbps) > 0 || Number(st.down_mbps) > 0) return true
  const alpn = Array.isArray(st.alpn) ? st.alpn.join(',') : String(st.alpn || '')
  if (alpn && alpn !== 'h2,http/1.1') return true
  if (st.listen && st.listen !== '0.0.0.0') return true
  const destHost = destHostOf(st.dest || '')
  if (String(st.sni || '').trim() && String(st.sni).trim() !== destHost) return true
  const names = Array.isArray(st.server_names) ? st.server_names.filter(Boolean) : []
  if (names.length > 1 || names.some(n => n !== destHost)) return true
  return false
}

function inboundParamLines(inb) {
  return inboundParamRows(inb).map(([k, v]) => `${k} ${v}`).join('\n')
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
    case 'tailscale': return 'Tailscale'
    case 'port-forward': return '中转'
    default: return profile || ''
  }
}

const PROTO_TONES = [
  [/vless/, 'proto-vless'], [/trojan/, 'proto-trojan'], [/ss2022|shadowsocks/, 'proto-ss'],
  [/hysteria/, 'proto-hy2'], [/anytls/, 'proto-anytls'], [/mieru/, 'proto-mieru'],
  [/wireguard/, 'proto-wg'], [/socks/, 'proto-socks'], [/tailscale/, 'proto-ts'],
]
function protoTone(profile) {
  const hit = PROTO_TONES.find(([re]) => re.test(String(profile || '')))
  return hit ? hit[1] : 'proto-socks'
}
// 自动样本年龄文案（ts 为 unix 秒，同中转页 autoAgeText 口径）：「自动 · N 分钟前」。
function autoAgeText(ts) {
  const t = Number(ts)
  if (!t || !Number.isFinite(t)) return '自动'
  const mins = Math.max(0, Math.floor((Date.now() / 1000 - t) / 60))
  return `自动 · ${mins} 分钟前`
}

function splitBps(v) {
  const parts = String(fmtBps(v)).split(' ')
  return { num: parts[0], unit: parts.slice(1).join(' ') }
}
function rateBarPct(v) {
  const mbps = (Number(v) || 0) / (1024 * 1024)
  return Math.max(0, Math.min(100, Math.round(mbps / 7)))
}
function nodeCardStatus(st) {
  if (st === '正常') return { dot: 'is-ok is-live', word: 'is-ok', text: '在线' }
  if (st === '离线') return { dot: 'is-bad', word: 'is-bad', text: '离线' }
  if (st === '故障') return { dot: 'is-bad', word: 'is-bad', text: '故障' }
  if (st === '流量已满') return { dot: 'is-warn', word: 'is-warn', text: '流量已满' }
  if (st === '未安装') return { dot: 'is-warn', word: 'is-warn', text: '未安装' }
  return { dot: 'is-mute', word: 'is-mute', text: st }
}

function coreId(core) {
  return String(core || 'xray').toLowerCase().replace(/sing-box/g, 'singbox')
}

function formFromInbound(inb) {
  const st = inboundSettings(inb)
  const names = Array.isArray(st.server_names) ? st.server_names.filter(Boolean).join(',') : ''
  const alpn = Array.isArray(st.alpn) ? st.alpn.filter(Boolean).join(',') : (st.alpn || 'h2,http/1.1')
  const short = Array.isArray(st.short_ids) ? st.short_ids.filter(Boolean).join(',') : (st.short_id || '')
  return {
    server_id: inb.server_id,
    name: inb.name || '',
    profile: inb.profile,
    port: inb.port,
    listen: inb.listen || '0.0.0.0',
    line_kind: inb.line_kind || 'direct',
    exit_inbound_id: inb.exit_inbound_id || 0,
    exit_uri: inb.exit_uri || '',
    cert_id: inb.cert_id || 0,
    enabled: inb.enabled !== false,
    reject_cn: !!inb.reject_cn,
    dest: st.dest || 'www.cloudflare.com:443',
    sni: names || st.sni || '',
    path: st.path || '',
    host: st.host || '',
    mode: st.mode || 'auto',
    method: st.method || '2022-blake3-aes-256-gcm',
    transport: st.transport || 'BOTH',
    obfs: st.obfs !== false,
    masquerade: st.masquerade || 'https://www.cloudflare.com',
    up_mbps: st.up_mbps || '',
    down_mbps: st.down_mbps || '',
    fingerprint: st.fingerprint || DEFAULT_FINGERPRINT,
    short_ids: short,
    xver: st.xver ?? 0,
    spider_x: st.spider_x || '',
    min_version: st.min_version || '1.3',
    alpn: alpn || 'h2,http/1.1',
    reject_unknown_sni: st.reject_unknown_sni !== false,
    rotate_keys: false,
    wg_network: st.network || '10.7.0.0/24',
    wg_address: st.address || '10.7.0.1/24',
    ts_hostname: st.hostname || '',
    settings: st,
  }
}

export default function Nodes() {
  const toast = useToast()
  const dialog = useDialog()
  const [params, setParams] = useSearchParams()
  const serverQ = params.get('server') || ''
  const focusNodeId = params.get('focus-node') || ''
  // 值班台「节点延迟劣化」落点：?degraded=<id1,id2,...>，命中的入站 id 集合。
  const degradedParam = params.get('degraded') || ''
  const degradedIds = useMemo(() => new Set(
    degradedParam.split(',').map(x => Number(x.trim())).filter(n => Number.isFinite(n) && n > 0),
  ), [degradedParam])
  const [degradedOnly, setDegradedOnly] = useState(false)
  const [degradedDismissed, setDegradedDismissed] = useState(false)
  const [flashNodeId, setFlashNodeId] = useState('')
  const focusDoneRef = useRef('')
  const flashTimerRef = useRef(0)
  const [servers, setServers] = useState(() => asArray(peekList('servers')))
  const [list, setList] = useState(() => asArray(peekList('inbounds')))
  const [certs, setCerts] = useState(() => asArray(peekList('certs')))
  const [profiles, setProfiles] = useState(() => asArray(peekList('profiles')))
  const [ready, setReady] = useState(() => peekList('servers') !== undefined && peekList('inbounds') !== undefined)
  const [f, setF] = useState(emptyLine)
  const [editId, setEditId] = useState(0)
  const [lineOpen, setLineOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [paramInb, setParamInb] = useState(null)
  const [shareText, setShareText] = useState('')
  const [showAdv, setShowAdv] = useState(false)
  const [q, setQ] = useState(() => params.get('q') || '')
  const [statusFilter, setStatusFilter] = useState('')
  const [pollErr, setPollErr] = useState('')
  const [latency, setLatency] = useState({})
  // 自动探测最新样本（GET /api/node-status）：入站 id → {ok, latency_ms, ts}。
  // 只有被自动测过的节点才有条目（WG / 纯 UDP / 停用节点不会出现）；失败时静默保留上次数据。
  const [autoLat, setAutoLat] = useState({})
  // v0.13.0 灰度开关：wg_direct_enabled 关时新建 WireGuard 节点被拦（后端同样拦），编辑不受影响。
  // v0.15.0 同理：tailscale_enabled 关时新建 Tailscale 节点被拦。
  const [wgDirect, setWgDirect] = useState(false)
  const [tsEnabled, setTsEnabled] = useState(false)
  useEffect(() => {
    api.get('/settings').then(d => { setWgDirect(!!d.wg_direct_enabled); setTsEnabled(!!d.tailscale_enabled) }).catch(() => {})
  }, [])
  const [closedGroups, setClosedGroups] = useState({})
  const ops = useRef(createOpLock())
  const listSeq = useRef(0)
  const loadRef = useRef(() => {})
  const order = useCardOrder('inbounds', () => loadRef.current())

  const loadNodeStatus = async (signal) => {
    try {
      const d = await api.get('/node-status', signal)
      const m = {}
      for (const it of asArray(d?.items)) {
        if (!it || it.target_id == null) continue
        const ms = Number(it.latency_ms)
        m[Number(it.target_id)] = { ok: !!it.ok, latency_ms: Number.isFinite(ms) ? ms : 0, ts: Number(it.ts) || 0 }
      }
      setAutoLat(m)
    } catch (e) {
      // 自动样本是附加信息：接口失败时静默，保留上次数据，卡片维持「未测」，不弹窗
      if (isAbort(e)) return
    }
  }

  // FE-01：load/轮询带 listSeq 序号守卫（同 Users/Servers），旧响应不得覆盖新数据。
  const load = async () => {
    loadNodeStatus()
    const seq = ++listSeq.current
    const started = order.generation()
    try {
      const g = cacheGen()
      const [a, b, c, d] = await Promise.all([
        api.get('/servers'), api.get('/inbounds'), api.get('/certs'), api.get('/profiles'),
      ])
      if (seq !== listSeq.current) return
      setServers(putList('servers', asArray(a.servers), g))
      setList(prev => putList('inbounds', order.applyIncoming(prev, asArray(b.inbounds), started), g))
      setCerts(putList('certs', asArray(c.certs), g))
      setProfiles(putList('profiles', asArray(d.profiles), g))
    } catch (e) {
      if (seq !== listSeq.current) return
      toast(e.message, 'error')
    } finally { if (seq === listSeq.current) setReady(true) }
  }
  loadRef.current = load
  useEffect(() => {
    load()
    return startPoll(async (signal) => {
      const seq = ++listSeq.current
      const started = order.generation()
      const g = cacheGen()
      try {
        const [a, b] = await Promise.all([
          api.get('/servers', signal),
          api.get('/inbounds', signal),
        ])
        if (seq !== listSeq.current) return
        setServers(putList('servers', asArray(a.servers), g))
        setList(prev => putList('inbounds', order.applyIncoming(prev, asArray(b.inbounds), started), g))
        await loadNodeStatus(signal)
        setPollErr('')
      } catch (e) {
        if (isAbort(e)) return
        if (seq !== listSeq.current) return
        setPollErr('实时刷新失败，显示的是上次成功数据')
        throw e
      }
    }, 15000, { immediate: false })
  }, [])

  const meta = profiles.find(p => p.id === f.profile)
  const selectedServer = servers.find(s => Number(s.id) === Number(f.server_id))
  const missingCore = selectedServer && meta && !serverHasCore(selectedServer, meta.core)
  const protoList = profiles.length ? profiles : [{ id: f.profile, title: f.profile, desc: '' }]
  const destHostName = String(f.dest || '').split(':')[0].trim().toLowerCase()
  const sniNames = String(f.sni || '').split(',').map(s => s.trim().toLowerCase()).filter(Boolean)
  const sniDiffers = isReality(f.profile) && sniNames.length > 0 && destHostName && !sniNames.includes(destHostName)
  const destIsSelf = isReality(f.profile) && destHostName && [selectedServer?.public_host, selectedServer?.connect_ip]
    .filter(Boolean)
    .some(h => String(h).split(':')[0].trim().toLowerCase() === destHostName)
  const waitOnline = selectedServer && !selectedServer.online

  const openCreateLine = (serverId) => {
    const sid = Number(serverId) || Number(serverQ) || (servers.length === 1 ? servers[0].id : 0)
    setEditId(0)
    setShowAdv(false)
    setF({ ...emptyLine, server_id: sid })
    setLineOpen(true)
  }

  // FE-03：已停留在本页时再跳 ?q= 链接要同步搜索词（参数缺席时不覆盖手动输入）；
  // focus-node 在每次新导航（location.key 变化）时重置已定位标记，使同 id 直达可再次定位。
  const location = useLocation()
  const qParamSeen = useRef(params.get('q'))
  useEffect(() => {
    const qv = params.get('q')
    if (qv !== qParamSeen.current) {
      qParamSeen.current = qv
      if (qv != null) setQ(qv)
    }
  }, [params])
  // degraded 参数变化（新一次值班台跳转）时重置提示条的关闭/只看状态。
  const degradedParamSeen = useRef(degradedParam)
  useEffect(() => {
    if (degradedParamSeen.current !== degradedParam) {
      degradedParamSeen.current = degradedParam
      setDegradedDismissed(false)
      setDegradedOnly(false)
    }
  }, [degradedParam])
  const showDegradedBanner = degradedIds.size > 0 && !degradedDismissed
  const focusKeySeen = useRef(location.key)
  useEffect(() => {
    if (focusKeySeen.current !== location.key) {
      focusKeySeen.current = location.key
      if (focusNodeId) focusDoneRef.current = ''
    }
  }, [location.key, focusNodeId])

  // ⌘K 焦点定位：?focus-node=<id>，先展开所在分组，再滚动到卡片并临时高亮
  useEffect(() => {
    if (!focusNodeId || !ready) return
    if (focusDoneRef.current === String(focusNodeId)) return
    const target = list.find(x => Number(x.id) === Number(focusNodeId))
    if (!target) return
    if (closedGroups[target.server_id]) {
      setClosedGroups(m => ({ ...m, [target.server_id]: false }))
      return
    }
    const el = document.getElementById(`node-card-${focusNodeId}`)
    if (!el) return
    focusDoneRef.current = String(focusNodeId)
    setFlashNodeId(String(focusNodeId))
    requestAnimationFrame(() => el.scrollIntoView({ block: 'center', behavior: 'smooth' }))
    if (flashTimerRef.current) clearTimeout(flashTimerRef.current)
    flashTimerRef.current = setTimeout(() => setFlashNodeId(''), 2400)
  }, [focusNodeId, ready, list, closedGroups, location.key])

  useEffect(() => () => { if (flashTimerRef.current) clearTimeout(flashTimerRef.current) }, [])

  // v0.11.0 #9: list rows no longer carry settings; edit / params /
  // copy fetch the full inbound on demand.
  const fetchDetail = async (inb) => {
    try {
      const d = await api.get(`/inbounds/${inb.id}`)
      return d.inbound || inb
    } catch {
      return inb
    }
  }

  const startEdit = async (inb) => {
    const full = await fetchDetail(inb)
    setEditId(full.id)
    setF(formFromInbound(full))
    setShowAdv(hasAdvanced(inboundSettings(full)))
    setLineOpen(true)
  }

  const openParams = async (inb) => {
    setParamInb(await fetchDetail(inb))
  }

  const closeLine = () => {
    setLineOpen(false)
    setEditId(0)
    setShowAdv(false)
    setF(emptyLine)
  }

  const bodyFromForm = () => {
    const settings = { ...(f.settings || {}) }
    const profile = f.profile
    if (isReality(profile)) {
      settings.dest = f.dest
      const names = csv(f.sni)
      if (names.length) settings.server_names = names
      else delete settings.server_names
      settings.fingerprint = f.fingerprint || DEFAULT_FINGERPRINT
      const ids = csv(f.short_ids)
      if (ids.length) settings.short_ids = ids
      else delete settings.short_ids
      settings.xver = Number(f.xver) || 0
      if (String(f.spider_x || '').trim()) settings.spider_x = f.spider_x.trim()
      else delete settings.spider_x
      if (f.rotate_keys) {
        delete settings.private_key
        delete settings.public_key
      }
    }
    if (needsTLS(profile)) {
      if (String(f.sni || '').trim()) settings.sni = f.sni.trim()
      else delete settings.sni
      settings.fingerprint = f.fingerprint || DEFAULT_FINGERPRINT
      settings.min_version = f.min_version || '1.3'
      const alpn = csv(f.alpn)
      if (alpn.length) settings.alpn = alpn
      else delete settings.alpn
      settings.reject_unknown_sni = f.reject_unknown_sni !== false
    }
    if (profile === 'vless-xhttp-tls' || profile === 'vless-reality-xhttp') {
      if (String(f.path || '').trim()) settings.path = f.path.trim()
      else delete settings.path
      settings.mode = f.mode || 'auto'
      if (String(f.host || '').trim()) settings.host = f.host.trim()
      else delete settings.host
    }
    if (profile === 'hysteria2') {
      if (String(f.sni || '').trim()) settings.sni = f.sni.trim()
      else delete settings.sni
      settings.obfs = f.obfs !== false
      if (String(f.masquerade || '').trim()) settings.masquerade = f.masquerade.trim()
      else delete settings.masquerade
      const up = Number(f.up_mbps) || 0
      const down = Number(f.down_mbps) || 0
      if (up > 0) settings.up_mbps = up
      else delete settings.up_mbps
      if (down > 0) settings.down_mbps = down
      else delete settings.down_mbps
      delete settings.fingerprint
      delete settings.min_version
      delete settings.alpn
      delete settings.reject_unknown_sni
    }
    if (profile === 'ss2022') settings.method = f.method
    if (profile === 'mieru') settings.transport = f.transport
    if (profile === 'tailscale') {
      const hn = String(f.ts_hostname || '').trim().toLowerCase()
      if (hn) settings.hostname = hn
      else delete settings.hostname
      // Control-side identity is written by the sync loop, never by
      // the form: keep whatever is already stored.
    }
    if (profile === 'wireguard') {
      const network = String(f.wg_network || '').trim()
      const address = String(f.wg_address || '').trim()
      if (network) settings.network = network
      if (address) settings.address = address
      // Single-machine only: drop any dual-machine keys a legacy row
      // still carries so a save leaves the single-machine shape.
      delete settings.exit_address
      delete settings.exit_server_id
      delete settings.exit_private_key
      delete settings.exit_public_key
    } else {
      delete settings.exit_server_id
    }
    const chain = f.line_kind === 'chain' || !!f.exit_uri
    const body = {
      server_id: Number(f.server_id),
      name: f.name,
      profile,
      port: Number(f.port) || 0,
      listen: f.listen || '0.0.0.0',
      line_kind: chain ? 'chain' : 'direct',
      enabled: f.enabled !== false,
      reject_cn: profile === 'wireguard' || profile === 'tailscale' ? false : !!f.reject_cn,
      settings,
    }
    if (chain) {
      body.exit_inbound_id = Number(f.exit_inbound_id) || 0
      body.exit_uri = f.exit_uri || ''
    }
    if (f.cert_id) body.cert_id = Number(f.cert_id)
    return body
  }

  const submitLine = async (e) => {
    e.preventDefault()
    if (!Number(f.server_id)) {
      toast('请选择实例', 'error')
      return
    }
    if (f.profile === 'hysteria2') {
      const up = Number(f.up_mbps) || 0
      const down = Number(f.down_mbps) || 0
      if ((up > 0) !== (down > 0)) {
        toast('Brutal 带宽需要上行和下行都填，或都留空', 'error')
        return
      }
    }
    const raw = String(f.port ?? '').trim()
    if (raw !== '') {
      const port = Number(raw)
      if (!Number.isInteger(port) || port < 1 || port > 65535) {
        toast(selectedServer ? `端口 1–65535，或不填则在 ${formatPortRange(selectedServer)} 随机` : '端口范围 1–65535，或不填则随机', 'error')
        return
      }
    } else if (editId) {
      toast('编辑时需要填写端口', 'error')
      return
    }
    const wasEdit = !!editId
    if (wasEdit) {
      const prev = list.find(x => Number(x.id) === Number(editId))
      if (prev && Number(f.port) !== Number(prev.port)) {
        if (!(await dialog.confirm({
          title: '修改端口',
          message: `端口将从 ${prev.port} 改为 ${f.port}，现有连接会断开。`,
          danger: true,
          okText: '改端口',
        }))) return
      }
    }
    setBusy(true)
    try {
      const d = wasEdit ? await api.put(`/inbounds/${editId}`, bodyFromForm()) : await api.post('/inbounds', bodyFromForm())
      noteApply(toast, d, wasEdit ? '已保存' : '已增加节点')
      closeLine()
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const delLine = async (id) => {
    const inb = list.find(x => Number(x.id) === Number(id))
    const chain = inb && (inb.line_kind === 'chain' || inb.exit_uri)
    if (!(await dialog.confirm({
      title: chain ? '删除入口' : '删除节点',
      message: chain ? '这条入口会从订阅里消失。落地节点还在。' : '订阅里对应的节点会立刻消失。',
      danger: true,
    }))) return
    await ops.current.run(`del-${id}`, async () => {
      try { await api.del(`/inbounds/${id}`); if (editId === id) closeLine(); await load() }
      catch (e) { toast(e.message, 'error') }
    })
  }

  const toggleRejectCN = async (inb) => {
    const next = !inb.reject_cn
    if (!(await dialog.confirm({
      title: next ? '拒绝中国 IP' : '允许中国 IP',
      message: next
        ? '大陆家里直连这个落地会失败。海外中转仍可打进来。面板中转会放行入口 IP。'
        : '将允许中国 IP 直连这个落地。',
      danger: next,
      okText: next ? '拒绝' : '允许',
    }))) return
    await ops.current.run(`cn-${inb.id}`, async () => {
      try {
        const d = await api.put(`/inbounds/${inb.id}`, {
          enabled: inb.enabled !== false, name: inb.name, port: inb.port, listen: inb.listen,
          line_kind: inb.line_kind, exit_inbound_id: inb.exit_inbound_id, exit_uri: inb.exit_uri || '', cert_id: inb.cert_id,
          reject_cn: next,
        })
        noteApply(toast, d, next ? '已拒绝中国 IP' : '已允许中国 IP')
        await load()
      } catch (e) { toast(e.message, 'error') }
    })
  }

  const toggle = async (inb) => {
    const next = !inb.enabled
    if (!next) {
      if (!(await dialog.confirm({
        title: '停用节点',
        message: `将停掉「${inb.name}」的入口端口，在线用户会立刻断开。`,
        danger: true,
        okText: '停用',
      }))) return
    }
    await ops.current.run(`tog-${inb.id}`, async () => {
      try {
        const d = await api.put(`/inbounds/${inb.id}`, {
          enabled: next, name: inb.name, port: inb.port, listen: inb.listen,
          line_kind: inb.line_kind, exit_inbound_id: inb.exit_inbound_id, exit_uri: inb.exit_uri || '', cert_id: inb.cert_id,
          reject_cn: !!inb.reject_cn,
        })
        noteApply(toast, d, '')
        await load()
      } catch (e) { toast(e.message, 'error') }
    })
  }

  const copyParams = async (inb) => {
    const full = await fetchDetail(inb)
    try {
      await copyText(inboundParamLines(full))
      toast('参数已复制')
    } catch {
      setParamInb(full)
      toast('浏览器不允许自动复制，请手动选中', 'error')
    }
  }

  const copyShare = async (inb) => {
    try {
      const d = await api.get(`/inbounds/${inb.id}/share`)
      if (inb.profile === 'wireguard' && d?.conf) {
        setShareText(d.conf)
        try { await copyText(d.conf); toast('已复制当前账号的 WireGuard 配置') }
        catch { toast('请从窗口里复制配置', 'error') }
        return
      }
      if (!d?.uri) {
        toast('这个节点还没有分享链接', 'error')
        return
      }
      try {
        await copyText(d.uri)
        toast('已复制当前账号的节点链接')
      } catch {
        setShareText(d.uri)
        toast('浏览器不允许自动复制，请手动选中链接', 'error')
      }
    } catch (e) {
      toast(e.message, 'error')
    }
  }

  const probeListen = async (inb) => {
    await ops.current.run(`listen-${inb.id}`, async () => {
      try {
        const d = await api.post(`/inbounds/${inb.id}/listen-probe`)
        setLatency(m => ({ ...m, [inb.id]: d.ok ? Number(d.latency_ms) : -1 }))
        if (d.ok) toast(`端口通，${d.latency_ms} ms`)
        else toast(d.error || '端口不通', 'error')
      } catch (e) { toast(e.message, 'error') }
    })
  }

  const byID = useMemo(() => new Map(list.map(x => [Number(x.id), x])), [list])
  const panel = useMemo(() => list.filter(isPanelNode), [list])
  const groups = useMemo(() => {
    const needle = q.trim().toLowerCase()
    const sid = Number(serverQ) || 0
    const out = []
    for (const s of servers) {
      if (sid && Number(s.id) !== sid) continue
      let nodes = panel.filter(x => Number(x.server_id) === Number(s.id))
      if (statusFilter === '故障') nodes = nodes.filter(x => { const st = nodeStatus(x, s, { byID }); return st === '故障' || st === '流量已满' })
      else if (statusFilter) nodes = nodes.filter(x => nodeStatus(x, s, { byID }) === statusFilter)
      if (degradedOnly && degradedIds.size) nodes = nodes.filter(x => degradedIds.has(Number(x.id)))
      if (needle) {
        nodes = nodes.filter(x => [x.name, x.profile, protoShort(x.profile), x.port, s.name, s.public_host]
          .some(v => String(v || '').toLowerCase().includes(needle)))
      }
      if (nodes.length === 0) continue
      out.push({ server: s, nodes })
    }
    return out
  }, [servers, panel, byID, q, statusFilter, serverQ, degradedOnly, degradedIds])

  const filteredServer = serverQ ? servers.find(s => String(s.id) === String(serverQ)) : null

  return (
    <div>
      <PageHead
        title="节点"
        desc="按实例分组，可拖拽排序。链式入口显示在入口那台实例下，端口中转在中转页。"
        actions={
          servers.length > 0 ? (
            <button type="button" className="btn-primary" onClick={() => openCreateLine()}>
              <Icon name="plus" size={15} /> 新增节点
            </button>
          ) : null
        }
      />
      {pollErr ? <div className="alert-row is-warn mb-4">{pollErr}</div> : null}
      {showDegradedBanner ? (
        <div className="alert-row is-warn mb-4" style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
          <span>值班台标记：{degradedIds.size} 个节点近 24h 延迟劣化</span>
          <button type="button" className="row-act" onClick={() => setDegradedOnly(v => !v)}>{degradedOnly ? '显示全部' : '只看这些'}</button>
          <button type="button" className="row-act" onClick={() => { setDegradedOnly(false); setDegradedDismissed(true) }}>关闭</button>
        </div>
      ) : null}
      {servers.length > 0 && (() => {
        const srvById = new Map(servers.map(x => [Number(x.id), x]))
        // v0.10.0 口径对齐实例页：离线只含真离线+故障，未安装、流量已满拆开单列；
        // 在线率分母剔除停用节点（停用不算离线，也不拉低在线率）。
        let online = 0, offline = 0, disabled = 0, full = 0, fresh = 0
        for (const x of panel) {
          const st = nodeStatus(x, srvById.get(Number(x.server_id)), { byID })
          if (st === '正常') online += 1
          else if (st === '停用') disabled += 1
          else if (st === '流量已满') full += 1
          else if (st === '未安装') fresh += 1
          else offline += 1
        }
        const rateDenom = panel.length - disabled
        const extra = [full ? `流量已满 ${full} 个` : '', fresh ? `未安装 ${fresh} 个` : ''].filter(Boolean).join('、')
        return (
          <div className="lk-stats">
            <StatCard label="节点总数" icon="nodes" iconTone="is-ink" value={panel.length} sub={`分布在 ${servers.length} 台实例上${disabled ? ` · 含停用 ${disabled} 个` : ''}`} />
            <StatCard label="在线" icon="chart" iconTone="is-ok" value={online} valueTone="is-ok" sub={`在线率 ${rateDenom ? Math.round(online * 100 / rateDenom) : 0}%（停用不计入）`} />
            <StatCard label="离线" icon="warning" iconTone="is-bad" value={offline} valueTone="is-bad" sub={offline ? `需跟进处理${extra ? ` · 另有${extra}` : ''}` : (extra ? `另有${extra}` : '全部在线')} />
          </div>
        )
      })()}

      {servers.length > 0 && (
        <div className="lk-toolbar flex flex-col sm:flex-row sm:items-center gap-3 mb-4">
          <SearchInput value={q} onChange={e => setQ(e.target.value)} placeholder="搜索节点 / 协议 / 端口" />
          <FilterTabs
            value={statusFilter}
            onChange={setStatusFilter}
            items={(() => {
              const cnt = (pred) => panel.filter(x => { const sv = servers.find(y => Number(y.id) === Number(x.server_id)); return sv && pred(nodeStatus(x, sv, { byID })) }).length
              return [['','全部',panel.length],['正常','正常',cnt(st=>st==='正常')],['停用','停用',cnt(st=>st==='停用')],['离线','离线',cnt(st=>st==='离线')],['故障','故障',cnt(st=>st==='故障'||st==='流量已满')],['流量已满','流量已满',cnt(st=>st==='流量已满')],['未安装','未安装',cnt(st=>st==='未安装')]]
            })()}
          />
          {filteredServer ? (
            <button type="button" className="row-act sm:ml-auto" onClick={() => setParams({})}>
              {filteredServer.name} · 全部实例
            </button>
          ) : (
            <div className="lk-tool-note text-[12px] text-ink-mut font-mono sm:ml-auto whitespace-nowrap">
              {panel.length} 个节点
            </div>
          )}
        </div>
      )}
      {!ready ? (
        <div className="card overflow-hidden"><SkeletonRows /></div>
      ) : servers.length === 0 ? (
        <div className="card overflow-hidden">
          <EmptyState title="还没有实例" hint="先添加一台实例并装上 Agent，再来挂节点。" action={
            <Link to="/servers" className="btn-primary">去添加实例</Link>
          } />
        </div>
      ) : serverQ && !filteredServer ? (
        <div className="card overflow-hidden">
          <EmptyState title="没有这台实例" hint="回到全部节点，或去实例页。" action={
            <button type="button" className="btn-ghost" onClick={() => setParams({})}>全部节点</button>
          } />
        </div>
      ) : groups.length === 0 ? (
        <div className="card overflow-hidden">
          <EmptyState
            title={statusFilter || q ? '没有匹配的节点' : '还没有节点'}
            hint={statusFilter || q ? '换个关键词或筛选。' : '建好节点后，这台实例会出现在这里。'}
            action={!statusFilter && !q ? (
              <button type="button" className="btn-primary" onClick={() => openCreateLine(filteredServer?.id)}>
                <Icon name="plus" size={15} /> 增加节点
              </button>
            ) : null}
          />
        </div>
      ) : (
        <div className="node-groups">
          {groups.map(({ server: s, nodes }) => {
            const userForwards = list.filter(x => Number(x.owner_user_id) && Number(x.server_id) === Number(s.id)).length
            const all = panel.filter(x => Number(x.server_id) === Number(s.id))
            const onCount = all.filter(x => nodeStatus(x, s, { byID }) === '正常').length
            // v0.10.0：分组在线率分母剔除停用节点，与页头在线率同口径。
            const rateDenom = all.filter(x => nodeStatus(x, s, { byID }) !== '停用').length
            const rate = rateDenom ? Math.round(onCount / rateDenom * 100) : 0
            const closed = !!closedGroups[s.id]
            return (
            <section key={s.id} id={`node-group-${s.id}`} className="node-group-card">
              <div className="node-group-head">
                {(() => { const rg = regionOf(s); return (
                  <Flag flat code={rg.code} source={rg.source} title={`${s.name} · 跟随实例地区（${rg.source === 'manual' ? '手动设置' : 'IP 自动识别'}）`} />
                ) })()}
                <span className="node-group-name truncate">{s.name}</span>
                {s.public_host ? <span className="node-pill is-gray">{s.public_host}</span> : null}
                <span className="node-pill is-gray">节点 {all.length}</span>
                <span className="lk-group-rate">
                  <Ring pct={rate} size={38} tone={rate >= 80 ? 'ok' : rate >= 50 ? 'warn' : 'bad'} />
                  <span className="lk-group-rate-lab">在线率 {rate}%</span>
                </span>
                {userForwards ? <span className="node-pill is-gray">用户中转 {userForwards}</span> : null}
                <button type="button" className="btn-ghost h-8" onClick={() => openCreateLine(s.id)}>
                  <Icon name="plus" size={14} /> 加节点
                </button>
                <button type="button" className="node-group-toggle" aria-label={closed ? '展开分组' : '收起分组'}
                  onClick={() => setClosedGroups(m => ({ ...m, [s.id]: !m[s.id] }))}>
                  <Icon name={closed ? 'chev-r' : 'chev-l'} size={16} className={closed ? '' : 'node-chev-down'} />
                </button>
              </div>
              {!closed && (
              <>
              <SortableGrid
                  items={nodes}
                  className="lk-grid lk-group-grid"
                  onPreview={(next) => {
                    order.hold()
                    setList(prev => putList('inbounds', spliceById(prev, next), cacheGen()))
                  }}
                  onCommit={(next) => order.commit(next)}
                  renderItem={(inb, drag) => {
                    const st = nodeStatus(inb, s, { byID })
                    const cs = nodeCardStatus(st)
                    const chain = inb.line_kind === 'chain' || !!inb.exit_uri
                    const used = (inb.used_up || 0) + (inb.used_down || 0)
                    const extras = []
                    if (inb.reject_cn) extras.push('拒绝中国 IP')
                    if (chain) extras.push(`转到 ${landingText(inb, byID)}`)
                    // 延迟优先级：本地手动 probeListen 结果 > 自动样本 > 未测。
                    // 自动样本 ok=false 等同手动 -1（超时）；无条目（WG/纯 UDP/停用/未测过）保持未测，不造兜底。
                    const manualLat = latency[inb.id]
                    const autoSample = autoLat[Number(inb.id)]
                    const autoLatVal = autoSample ? (autoSample.ok ? autoSample.latency_ms : -1) : undefined
                    const lat = manualLat !== undefined ? manualLat : autoLatVal
                    const latIsAuto = manualLat === undefined && autoLatVal !== undefined
                    const daily = daily7Of(inb)
                    const showRates = !!s.online && st !== '停用'
                    const up = splitBps(inb.net_up_bps)
                    const down = splitBps(inb.net_down_bps)
                    const latTone = lat == null || lat === undefined ? 'is-mut' : lat < 0 ? 'is-bad' : lat < 100 ? 'is-ok' : lat < 250 ? 'is-warn' : 'is-bad'
                    const latPos = lat == null || lat === undefined ? 3 : lat < 0 ? 97 : Math.max(3, Math.min(97, Math.round(lat / 300 * 100)))
                    const moreItems = [
                            { label: '编辑', onSelect: () => startEdit(inb) },
                            { label: '复制', onSelect: () => copyShare(inb) },
                            { label: '参数', onSelect: () => openParams(inb) },
                            { label: '探测端口', onSelect: () => probeListen(inb) },
                            { sep: true },
                            ...(inb.profile === 'wireguard' ? [] : [{ label: inb.reject_cn ? '允许中国 IP' : '拒绝中国 IP', onSelect: () => toggleRejectCN(inb) }]),
                            { label: inb.enabled ? '停用' : '启用', onSelect: () => toggle(inb) },
                            { sep: true },
                            { label: '删除', danger: true, onSelect: () => delLine(inb.id) },
                          ]
                    return (
                      <div key={inb.id} id={`node-card-${inb.id}`} className={`lk-ecard${st === '正常' ? '' : ' is-off'}${drag.dragging ? ' is-sorting' : ''}${String(inb.id) === flashNodeId ? ' lk-focus-flash' : ''}${degradedIds.has(Number(inb.id)) ? ' lk-focus-flash' : ''}`} {...drag.itemProps}>
                        <div className="lk-c-head">
                          <DragHandle drag={drag} />
                          <div style={{ minWidth: 0, flex: 1 }}>
                            <div className="lk-c-name" title={inb.name}>{inb.name}</div>
                            <div className="lk-c-sub" title={[`端口 ${inb.port}`, `全站 ${fmtBytes(used)}`, ...extras].join(' · ')}>
                              <span className="lk-sub-txt">端口 {inb.port} · 全站 {fmtBytes(used)}{extras.length ? ` · ${extras.join(' · ')}` : ''}</span>
                              <button type="button" className="lk-mini-copy" title="复制节点链接" aria-label="复制节点链接" onClick={() => copyShare(inb)}>
                                <Icon name="copy" size={11} />
                              </button>
                            </div>
                          </div>
                          <span className="lk-sp">
                            <span className={`proto-pill ${protoTone(inb.profile)}`}>{protoShort(inb.profile)}</span>
                            {chain ? <span className="lk-pill is-orange">中转</span> : null}
                          </span>
                        </div>
                        <div className="lk-c-body">
                          <div className="lk-c-row">
                            <span className={`lk-dot ${cs.dot}`} /><span className={`lk-status-word ${cs.word}`}>{cs.text}</span>
                            {st === '停用' ? <span className="lk-v is-mut" style={{ fontSize: 'var(--fs-label)' }}>手动停用，不计离线</span> : null}
                          </div>
                          <div className={`lk-mini-stats${st === '停用' ? ' is-light' : ''}`}>
                            <div className="lk-ms">
                              <div className="lk-ms-k">上行</div>
                              {showRates ? <div className="lk-ms-v">{up.num} <small>{up.unit}</small></div> : <div className="lk-ms-v is-mut">—</div>}
                              <span className="lk-db"><i className="is-up" style={{ width: `${showRates ? rateBarPct(inb.net_up_bps) : 0}%` }} /></span>
                            </div>
                            <div className="lk-ms">
                              <div className="lk-ms-k">下行</div>
                              {showRates ? <div className="lk-ms-v">{down.num} <small>{down.unit}</small></div> : <div className="lk-ms-v is-mut">—</div>}
                              <span className="lk-db"><i className="is-dn" style={{ width: `${showRates ? rateBarPct(inb.net_down_bps) : 0}%` }} /></span>
                            </div>
                            <div className="lk-ms">
                              <div className="lk-ms-k">{inb.profile === 'tailscale' ? '出口状态' : '延迟'}</div>
                              {inb.profile === 'tailscale' ? (
                                <>
                                  <div className={`lk-ms-v ${inb.ts?.online ? 'is-ok' : 'is-mut'}`}>{inb.ts?.online ? '在线' : inb.ts?.joined ? '已加入 · 离线' : '待加入'}</div>
                                  <div style={{ fontSize: 'var(--fs-micro)', color: 'var(--color-ink-mut)', marginTop: 4 }}>{inb.ts?.tailnet_ip || '状态同步，不测延迟'}{inb.ts && inb.ts.dns_intact === false ? ' · DNS 被改动' : ''}</div>
                                </>
                              ) : (
                                <>
                                  {lat === undefined ? <div className="lk-ms-v is-mut">未测</div>
                                    : lat < 0 ? <div className="lk-ms-v is-bad">超时</div>
                                    : <div className={`lk-ms-v ${latTone}`}>{lat} <small>ms</small></div>}
                                  <div className="lk-gauge"><b className={latTone} style={{ left: `${latPos}%` }} /></div>
                                  {latIsAuto ? <div style={{ fontSize: 'var(--fs-micro)', color: 'var(--color-ink-mut)', marginTop: 4 }}>{autoAgeText(autoSample.ts)}</div> : null}
                                </>
                              )}
                            </div>
                          </div>
                          {/* 今日行固定渲染：daily 为 null 表示没有逐日流量记录（字段缺失或近 7 日全为 0），
                              按记录口径显示 0 B + 灰柱占位，保证同组卡片等高、卡脚对齐，不编造数据。 */}
                          <div className="lk-today-row">
                            {daily ? (
                              <>
                                <SparkBars values={daily.values} small />
                                <span>今日 <b>{fmtBytes(daily.today)}</b></span>
                                {daily.trendPct != null ? (
                                  <span className={`lk-trend ${daily.trendPct >= 0 ? 'is-up' : 'is-dn'}`}>{daily.trendPct >= 0 ? '↑' : '↓'} {Math.abs(daily.trendPct)}%</span>
                                ) : null}
                              </>
                            ) : (
                              <>
                                <SparkBars values={[0, 0, 0, 0, 0, 0, 0]} small />
                                <span>今日 <b>0 B</b></span>
                                <span>近 7 日无流量记录</span>
                              </>
                            )}
                          </div>
                        </div>
                        <div className="lk-c-foot">
                          {lat === undefined && inb.enabled !== false ? (
                            <>
                              <button type="button" className="lk-foot-btn is-primary" onClick={() => probeListen(inb)}>
                                <Icon name="bolt" size={15} />测延迟
                              </button>
                              <span className="lk-foot-sep" />
                            </>
                          ) : null}
                          <button type="button" className={`lk-foot-btn${lat === undefined && inb.enabled !== false ? '' : ' is-primary'}`} onClick={() => copyShare(inb)}>
                            <Icon name="copy" size={15} />复制
                          </button>
                          <span className="lk-foot-sep" />
                          <button type="button" className="lk-foot-btn" onClick={() => startEdit(inb)}>
                            <Icon name="pencil" size={15} />编辑
                          </button>
                          <span className="lk-foot-sep" />
                          <MoreMenu label="更多" items={moreItems} />
                        </div>
                      </div>
                    )
                  }}
                />
              </>
              )}
            </section>
            )
          })}
        </div>
      )}

      <Modal open={lineOpen} title={editId ? '编辑节点' : '增加节点'} onClose={closeLine} size="xl" footer={
        <>
          <button type="button" className="btn-ghost" onClick={closeLine}>取消</button>
          <button type="submit" form="line-form" className="btn-primary" disabled={busy || destIsSelf}>{busy ? '保存中…' : (editId ? '保存' : '创建')}</button>
        </>
      }>
        <form id="line-form" onSubmit={submitLine} className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="实例" hint={waitOnline ? '实例离线，下发会等上线。' : ''}>
            <select
              className="input-field"
              value={f.server_id || ''}
              onChange={e => setF({ ...f, server_id: e.target.value })}
              required
              disabled={!!editId}
            >
              <option value="">选择实例</option>
              {servers.map(s => (
                <option key={s.id} value={s.id}>
                  {s.name}{s.online ? '' : ' · 离线'}{s.cores ? ` / ${s.cores}` : ''}
                </option>
              ))}
            </select>
          </Field>
          <div className="sm:col-span-2">
            <div className="text-[12px] font-medium text-ink-soft mb-1.5">协议</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              {protoList.map(p => {
                const on = f.profile === p.id
                const wgBlocked = p.id === 'wireguard' && !editId && !wgDirect
                const tsBlocked = p.id === 'tailscale' && !editId && !tsEnabled
                const blocked = wgBlocked || tsBlocked
                return (
                  <button
                    type="button"
                    key={p.id}
                    className={`node-pick ${on ? 'is-on' : ''}`}
                    disabled={!!editId || blocked}
                    aria-pressed={on}
                    onClick={() => setF(p.id === 'wireguard' && !editId ? { ...f, profile: p.id, ...nextWireGuardNet(list) } : p.id === 'tailscale' && !editId ? { ...f, profile: p.id, port: f.port === '' || f.port == null ? '41641' : f.port } : { ...f, profile: p.id })}
                  >
                    <span className="min-w-0 flex-1 text-left">
                      <span className="flex items-center gap-1.5 flex-wrap">
                        <span className="text-[13px] font-medium">{p.title}</span>
                        {p.id === 'vless-reality-vision' ? <Capsule tone="ok">推荐</Capsule> : null}
                        {p.need_tls ? <Capsule tone="muted">需证书</Capsule> : null}
                        {p.landing === false ? <Capsule tone="muted">仅入口</Capsule> : null}
                        {blocked ? <Capsule tone="muted">设置里开启后可新建</Capsule> : null}
                      </span>
                      {p.desc && on ? <span className="block text-[12px] text-ink-mut mt-0.5 leading-snug">{p.desc}</span> : null}
                    </span>
                  </button>
                )
              })}
            </div>
            <p className="text-[12px] text-ink-mut mt-1.5">选协议后只显示这一路需要的项。REALITY 不用证书；TLS 协议要先在设置里签发。</p>
          </div>
          <Field label="名称" hint="可留空，保存时按协议和端口生成">
            <input className="input-field" value={f.name} onChange={e => setF({ ...f, name: e.target.value })} placeholder="" autoFocus />
          </Field>
          <Field label="端口" hint={selectedServer ? usedPortsText(selectedServer, list, editId) : '不填则随机，避开已用端口'}>
            <input className="input-field" type="number" min="1" max="65535" value={f.port} onChange={e => setF({ ...f, port: e.target.value })} placeholder={selectedServer ? `随机 ${formatPortRange(selectedServer)}` : '随机'} />
          </Field>
          {f.profile !== 'wireguard' && f.profile !== 'tailscale' && (
          <label className="flex items-start gap-2 sm:col-span-2 text-[13px] text-ink-soft select-none">
            <input type="checkbox" className="mt-0.5" checked={!!f.reject_cn} onChange={e => setF({ ...f, reject_cn: e.target.checked })} />
            <span>
              <span className="font-medium text-ink">拒绝中国 IP</span>
              <span className="block text-[12px] text-ink-mut mt-0.5">大陆家里直连失败，海外中转仍可进。认 IP，不是账号。</span>
            </span>
          </label>
          )}
          {meta?.need_tls && (
            <Field label="TLS 证书" hint="在设置里签发或上传">
              <select className="input-field" value={f.cert_id} onChange={e => setF({ ...f, cert_id: e.target.value })}>
                <option value="">选择证书</option>
                {certs.map(c => <option key={c.id} value={c.id}>{c.name}{c.expires_at ? ` / ${fmtDateShort(c.expires_at)}` : ''}</option>)}
              </select>
            </Field>
          )}
          {isReality(f.profile) && (
            <div className="sm:col-span-2">
              <Field as="div" label="伪装目标 dest" hint="点开从这台实例测延迟，选数字最小的。也可自己填。SNI 默认用 dest 域名。不要填苹果的网站。监听端口尽量用 443。">
                <DestPicker
                  value={f.dest}
                  server={selectedServer}
                  onChange={dest => {
                    const prev = destHostName
                    const sni = String(f.sni || '').trim()
                    setF({ ...f, dest, sni: (!sni || sni === prev) ? '' : f.sni })
                  }}
                />
              </Field>
            </div>
          )}
          {(f.profile === 'vless-xhttp-tls' || f.profile === 'vless-reality-xhttp') && (
            <Field label="Path" hint="可留空自动生成。建议随机路径，不要用 /">
              <input className="input-field" value={f.path} onChange={e => setF({ ...f, path: e.target.value })} placeholder="/随机" />
            </Field>
          )}
          {f.profile === 'ss2022' && (
            <Field label="加密" hint="256 更稳妥。改方法或密钥长度不对时会换成新密钥，旧订阅失效。">
              <select className="input-field" value={f.method} onChange={e => setF({ ...f, method: e.target.value })}>
                <option value="2022-blake3-aes-256-gcm">2022-blake3-aes-256-gcm</option>
                <option value="2022-blake3-aes-128-gcm">2022-blake3-aes-128-gcm</option>
              </select>
            </Field>
          )}
          {f.profile === 'mieru' && (
            <Field label="传输" hint="BOTH 同时开 TCP 和 UDP。一台实例只能有一条 Mieru。">
              <select className="input-field" value={f.transport} onChange={e => setF({ ...f, transport: e.target.value })}>
                <option value="BOTH">BOTH（TCP + UDP）</option>
                <option value="TCP">仅 TCP</option>
                <option value="UDP">仅 UDP</option>
              </select>
            </Field>
          )}
          {f.profile === 'anytls' && (
            <div className="notice sm:col-span-2">AnyTLS 走 sing-box，需要证书。不能当链式落地。</div>
          )}
          {f.profile === 'vless-reality-xhttp' && (
            <div className="notice sm:col-span-2">不需要证书，可当链式落地。小火箭对 XHTTP 支持不完整，优先用 sing-box、v2rayN 或较新的 Clash Meta。</div>
          )}
          {f.profile === 'hysteria2' && (
            <div className="notice sm:col-span-2">监听 UDP，需要证书，不能当链式落地。混淆默认打开。带宽留空用 BBR；上行和下行都填才改用 Brutal，并且不会超过所填速率。防火墙要放行这个 UDP 端口。</div>
          )}
          {f.profile === 'mieru' && (
            <div className="notice sm:col-span-2">Mieru 只当入口，一台实例只能开一条。账号和出口是整机共用的，开第二条会让客户串到别的端口。链式转发时请把它放在入口机，落地用 VLESS / Trojan / SS2022 / SOCKS5 / XHTTP+REALITY。</div>
          )}
          {f.profile === 'socks5' && (
            <div className="notice sm:col-span-2">SOCKS5 走 sing-box，用户名密码认证，可 UDP。浏览器和 Clash 可直连，也可当链式落地。</div>
          )}
          {f.profile === 'wireguard' && (
            <>
              <Field label="隧道网段" hint="新建时自动用下一段，例如已有 10.7.0.0/24 时这里是 10.8.0.0/24。手改也可以。已经分出去的地址不会改。">
                <input className="input-field font-mono" value={f.wg_network} onChange={e => setF({ ...f, wg_network: e.target.value })} placeholder="10.7.0.0/24" />
              </Field>
              <Field label="本机地址" hint="这台实例在隧道里的地址，掩码要和网段一致，例如 10.7.0.1/24。">
                <input className="input-field font-mono" value={f.wg_address} onChange={e => setF({ ...f, wg_address: e.target.value })} placeholder="10.7.0.1/24" />
              </Field>
              <div className="notice sm:col-span-2">单机直出：节点建在哪台实例，用户就直连哪台，流量从这台机器直接出网，不需要第二台机器。每个用户一把独立密钥、一个独立隧道地址（从 .10 起分），停用即摘除。勾进套餐后，用户在订阅里拿到配置导入 WireGuard 客户端即可用。这台实例的 Agent 要升到这个版本。</div>
            </>
          )}
          {f.profile === 'tailscale' && (
            <>
              <Field label="出口主机名" hint="用户在 Tailscale App 的出口列表里看到的名字。留空按节点名生成；只能用小写字母、数字和连字符。">
                <input className="input-field font-mono" value={f.ts_hostname} onChange={e => setF({ ...f, ts_hostname: e.target.value })} placeholder="按节点名生成" />
              </Field>
              <div className="notice sm:col-span-2">这台实例将作为 Tailscale 出口：Agent 会装好 tailscaled 并登录面板的 Headscale 控制端，面板自动批准出口。端口是 tailscaled 的 UDP 直连口（默认 41641），防火墙要放行 UDP。一台实例只能建一个 Tailscale 节点，且不能和 Headscale 控制端同机。用户在门户的 Tailscale 卡片里注册设备连接，不进订阅。这台实例的 Agent 要升到这个版本。</div>
            </>
          )}
          {destIsSelf && (
            <div className="notice sm:col-span-2">dest 指向了这台机器自己，伪装会失效，也无法保存。请改成别的公开网站，不要用苹果的网站。</div>
          )}
          {sniDiffers && (
            <div className="notice sm:col-span-2">SNI 和伪装目标的域名不一样。对得上证书就可以用，对不上时客户端会连不上。</div>
          )}
          {f.profile !== 'wireguard' && f.profile !== 'tailscale' && (
          <div className="sm:col-span-2">
            <button type="button" className="row-act" onClick={() => setShowAdv(v => !v)} aria-expanded={showAdv}>
              {showAdv ? '收起高级选项' : '高级选项 / SNI / 指纹 / 密钥'}
            </button>
          </div>
          )}
          {showAdv && f.profile !== 'wireguard' && f.profile !== 'tailscale' && (
            <>
              <Field label="监听地址" hint="一般保持 0.0.0.0">
                <input className="input-field" value={f.listen} onChange={e => setF({ ...f, listen: e.target.value })} />
              </Field>
              {isReality(f.profile) && (
                <Field label="SNI / serverNames" hint="客户端校验用。留空则用 dest 的域名。可逗号分隔多个。">
                  <input className="input-field" value={f.sni} onChange={e => setF({ ...f, sni: e.target.value })} placeholder={destHostName || 'www.cloudflare.com'} />
                </Field>
              )}
              {needsTLS(f.profile) && (
                <Field label="SNI" hint="客户端校验的域名。留空则用实例公开地址。">
                  <input className="input-field" value={f.sni} onChange={e => setF({ ...f, sni: e.target.value })} placeholder={selectedServer?.public_host || ''} />
                </Field>
              )}
              {(isReality(f.profile) || needsTLS(f.profile)) && (
                <Field label="uTLS 指纹" hint="客户端伪装成这种浏览器的 TLS 握手。新建节点默认 safari。">
                  <select className="input-field" value={f.fingerprint} onChange={e => setF({ ...f, fingerprint: e.target.value })}>
                    {FINGERPRINTS.map(x => <option key={x} value={x}>{x}</option>)}
                  </select>
                </Field>
              )}
              {isReality(f.profile) && (
                <>
                  <Field label="shortId" hint="偶数位十六进制，最长 16 位。可逗号分隔多个。留空则自动生成。">
                    <input className="input-field font-mono" value={f.short_ids} onChange={e => setF({ ...f, short_ids: e.target.value })} placeholder="自动" />
                  </Field>
                  <Field label="xver" hint="PROXY protocol 版本。0 关闭，1 / 2 仅在 dest 支持时打开。">
                    <select className="input-field" value={f.xver} onChange={e => setF({ ...f, xver: Number(e.target.value) })}>
                      <option value={0}>0 关闭</option>
                      <option value={1}>1</option>
                      <option value={2}>2</option>
                    </select>
                  </Field>
                  <Field label="spiderX" hint="客户端爬虫路径，写入订阅。可留空。">
                    <input className="input-field font-mono" value={f.spider_x} onChange={e => setF({ ...f, spider_x: e.target.value })} placeholder="/" />
                  </Field>
                  {editId ? (
                    <div className="sm:col-span-2">
                      <button
                        type="button"
                        className={`row-act ${f.rotate_keys ? 'is-danger' : ''}`}
                        onClick={() => setF({ ...f, rotate_keys: !f.rotate_keys })}
                      >
                        {f.rotate_keys ? '将在保存时重新生成密钥（旧订阅会失效）' : '重新生成 REALITY 密钥'}
                      </button>
                    </div>
                  ) : (
                    <p className="text-[12px] text-ink-mut sm:col-span-2">公私钥在创建时自动生成，可在节点「参数」里查看公钥。</p>
                  )}
                </>
              )}
              {needsTLS(f.profile) && (
                <>
                  <Field label="最低 TLS" hint="1.3 更安全。只有老客户端连不上时才降到 1.2。">
                    <select className="input-field" value={f.min_version} onChange={e => setF({ ...f, min_version: e.target.value })}>
                      <option value="1.3">TLS 1.3</option>
                      <option value="1.2">TLS 1.2（兼容）</option>
                    </select>
                  </Field>
                  <Field label="ALPN" hint="逗号分隔。默认 h2,http/1.1。">
                    <input className="input-field font-mono" value={f.alpn} onChange={e => setF({ ...f, alpn: e.target.value })} />
                  </Field>
                  <label className="flex items-start gap-2 sm:col-span-2 text-[13px] text-ink-soft">
                    <input
                      type="checkbox"
                      className="mt-0.5"
                      checked={f.reject_unknown_sni !== false}
                      onChange={e => setF({ ...f, reject_unknown_sni: e.target.checked })}
                    />
                    <span>拒绝未知 SNI。客户端给的域名必须对得上证书，可挡住乱扫。</span>
                  </label>
                </>
              )}
              {(f.profile === 'vless-xhttp-tls' || f.profile === 'vless-reality-xhttp') && (
                <>
                  <Field label="XHTTP mode" hint="auto 即可。stream-up 适合大流量，老客户端可能不认。">
                    <select className="input-field" value={f.mode} onChange={e => setF({ ...f, mode: e.target.value })}>
                      <option value="auto">auto</option>
                      <option value="packet-up">packet-up</option>
                      <option value="stream-up">stream-up</option>
                      <option value="stream-one">stream-one</option>
                    </select>
                  </Field>
                  <Field label="Host" hint="可选。HTTP Host，一般留空。">
                    <input className="input-field" value={f.host} onChange={e => setF({ ...f, host: e.target.value })} />
                  </Field>
                </>
              )}
              {f.profile === 'hysteria2' && (
                <>
                  <Field label="SNI" hint="客户端校验的域名。留空则用实例公开地址。证书域名和地址不一致时要填。">
                    <input className="input-field" value={f.sni} onChange={e => setF({ ...f, sni: e.target.value })} placeholder={selectedServer?.public_host || ''} />
                  </Field>
                  <Field label="探测伪装" hint="浏览器打开这个端口时转到该网站。留空用 www.cloudflare.com。">
                    <input className="input-field" value={f.masquerade} onChange={e => setF({ ...f, masquerade: e.target.value })} placeholder="https://www.cloudflare.com" />
                  </Field>
                  <Field label="上行 Mbps" hint="和下一行一起填才启用 Brutal。留空用 BBR，不限这个数。">
                    <input className="input-field" type="number" min="0" max="10000" value={f.up_mbps} onChange={e => setF({ ...f, up_mbps: e.target.value })} placeholder="留空" />
                  </Field>
                  <Field label="下行 Mbps" hint="客户端下载方向。要和上行一起填。">
                    <input className="input-field" type="number" min="0" max="10000" value={f.down_mbps} onChange={e => setF({ ...f, down_mbps: e.target.value })} placeholder="留空" />
                  </Field>
                  <label className="flex items-start gap-2 sm:col-span-2 text-[13px] text-ink-soft">
                    <input type="checkbox" className="mt-0.5" checked={f.obfs !== false} onChange={e => setF({ ...f, obfs: e.target.checked })} />
                    <span>Salamander 混淆。关掉后 QUIC 特征更明显，旧订阅里的混淆密码也会失效。</span>
                  </label>
                </>
              )}
            </>
          )}
          {isReality(f.profile) && Number(f.port) !== 443 && (
            <div className="notice sm:col-span-2">REALITY 监听端口不是 443 时，探测更容易把服务器 IP 封掉。能用 443 就用 443。不要伪装成苹果的网站。</div>
          )}
          {Number(f.port) === 443 && f.profile === 'hysteria2' && (
            <div className="notice sm:col-span-2">Hysteria2 用的是 UDP 443，和 Nginx 的 TCP 443 不冲突。防火墙要放行 UDP。</div>
          )}
          {Number(f.port) === 443 && !isReality(f.profile) && f.profile !== 'wireguard' && f.profile !== 'hysteria2' && (
            <div className="notice sm:col-span-2">443 很容易被 Nginx / 其它面板占用。建议改成 8443 或其它空闲端口。</div>
          )}
          {missingCore && f.profile !== 'wireguard' && f.profile !== 'tailscale' && (
            <div className="notice sm:col-span-2">这台实例还没有 {meta.core}。创建后会自动从 GitHub 下载并拉起，第一次可能要等一会儿。实例需要能访问 GitHub。</div>
          )}
        </form>
      </Modal>

      <Modal open={!!paramInb} title={paramInb ? `${paramInb.name} 参数` : '参数'} onClose={() => setParamInb(null)} wide footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setParamInb(null)}>关闭</button>
          {paramInb && (
            <button type="button" className="btn-primary" onClick={() => copyParams(paramInb)}>
              <Icon name="copy" size={15} /> 复制全部
            </button>
          )}
        </>
      }>
        {paramInb && inboundParamRows(paramInb).map(([k, v]) => (
          <div key={k} className="param-row">
            <div className="kicker">{k}</div>
            <code className="text-[12px] break-all font-mono">{v}</code>
            <button type="button" className="btn-ghost h-8 px-2" onClick={async () => {
              try { await copyText(String(v)); toast(`已复制 ${k}`) }
              catch { toast('请手动选中复制', 'error') }
            }}><Icon name="copy" size={13} /></button>
          </div>
        ))}
        <p className="text-[12px] text-ink-mut mt-3">这些是服务端参数，不能直接导入客户端。点节点上的「复制」拿协议链接。</p>
      </Modal>

      <Modal open={!!shareText} title={String(shareText).includes('[Interface]') ? 'WireGuard 配置' : '节点链接'} onClose={() => setShareText('')} footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setShareText('')}>关闭</button>
          <button type="button" className="btn-primary" onClick={async () => {
            try { await copyText(shareText); toast(String(shareText).includes('[Interface]') ? '已复制 WireGuard 配置' : '已复制节点链接') }
            catch { toast('请手动选中复制', 'error') }
          }}>
            <Icon name="copy" size={15} /> 复制
          </button>
        </>
      }>
        <p className="text-[12px] text-ink-mut mb-2">{String(shareText).includes('[Interface]') ? '保存成 .conf 后用官方 WireGuard、OpenWrt 或客户端导入。Clash 和 sing-box 订阅里已经带上这一条。' : '粘贴到小火箭 / v2rayN / Nekobox 即可导入。'}</p>
        <code className={`block text-[12px] font-mono p-3 ${String(shareText).includes('[Interface]') ? 'whitespace-pre-wrap' : 'break-all'}`} style={{ background: 'var(--color-fill)' }}>{shareText}</code>
      </Modal>
    </div>
  )
}





