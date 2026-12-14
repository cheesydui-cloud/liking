export const CORE_OPTIONS = [
  { id: 'xray', label: 'Xray' },
  { id: 'singbox', label: 'sing-box' },
  { id: 'mita', label: 'Mita' },
]

export function parseCores(s) {
  return String(s || '')
    .split(',')
    .map(x => x.trim().toLowerCase().replace(/^sing-box$/, 'singbox'))
    .filter(Boolean)
}

export function coreLabel(id) {
  if (id === 'wireguard') return 'WireGuard'
  const x = CORE_OPTIONS.find(c => c.id === id)
  return x ? x.label : id
}

export function fmtResetDay(n) {
  const d = Number(n) || 0
  if (d < 1 || d > 31) return '未设置'
  return `每月 ${d} 日`
}

export function ymd(ts) {
  if (!ts) return ''
  const d = new Date(Number(ts) * 1000)
  if (Number.isNaN(d.getTime())) return ''
  return new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(d)
}

export function ymdToUnix(s) {
  if (!s) return 0
  const d = new Date(`${s}T23:59:59+08:00`)
  const n = d.getTime()
  return Number.isNaN(n) ? 0 : Math.floor(n / 1000)
}

export function fmtExpires(ts) {
  return ymd(ts) || '未设置'
}

export function isExpired(ts) {
  return !!(ts && Number(ts) * 1000 < Date.now())
}

// --- Certificate expiry: the single shared implementation (0-B). -------
// Dashboard and Settings used to carry their own copies; the Settings
// copy lacked the empty-list guard and rendered "剩余 Infinity 天" when
// every cert had no expires_at. All cert expiry math lives here now.

export function certDaysLeft(certs) {
  if (!certs || !certs.length) return null
  const exps = certs.map(c => Number(c.expires_at || c.not_after || 0)).filter(Boolean)
  if (!exps.length) return null
  return Math.floor((Math.min(...exps) * 1000 - Date.now()) / 86400000)
}

export function certExpiryTone(ts) {
  if (!ts) return 'muted'
  const left = Number(ts) * 1000 - Date.now()
  if (left < 0) return 'danger'
  if (left < 14 * 86400 * 1000) return 'danger'
  if (left < 30 * 86400 * 1000) return 'warn'
  return 'ok'
}

export function certExpiryText(ts) {
  if (!ts) return '暂无到期时间'
  const left = Number(ts) * 1000 - Date.now()
  if (left < 0) return '已过期'
  const days = Math.floor(left / 86400000)
  let ds = ''
  try { ds = new Date(Number(ts) * 1000).toLocaleDateString() } catch { ds = '' }
  return `${ds}（剩 ${days} 天）`
}
