const FIXED_REASONS = [
  '已达流量上限，节点已停用',
  'Agent 太旧，请用安装命令重装',
  '下发失败',
  '流量已用尽',
  '已到期',
  '今天到期',
  '离线',
  '已过期',
  '即将到期',
]

const PATTERN_REASONS = [
  /^(.*) (流量已用 \d+%)$/,
  /^(.*) (磁盘剩余 \d+%)$/,
  /^(.*) (将于 \d+ 天后到期)$/,
  /^(.*) (Agent 可升级到 \S+)$/,
]

export function alertCardParts(item) {
  const text = String(item?.text || '').trim()
  const baseTo = item?.to || '/servers'
  const fault = item?.kind === 'danger'
  let scope = '实例'
  if (baseTo.startsWith('/users')) scope = '用户'
  else if (baseTo.startsWith('/settings')) scope = '证书'
  const split = splitAlert(text)
  if (split.more) scope = '更多'
  // 后端带了对象 id（ref）时把链接升级为卡片直达：用户页 ?focus=、实例页
  // ?focus-server=（与 ⌘K 同一套焦点定位）；没有 ref（老后端/证书/溢出汇总）
  // 就保持原来的列表页链接。
  const ref = Number(item?.ref) || 0
  let to = baseTo
  if (ref > 0 && !split.more) {
    if (baseTo === '/users') to = `/users?focus=${ref}`
    else if (baseTo === '/servers') to = `/servers?focus-server=${ref}`
  }
  return {
    scope,
    name: split.name || text,
    reason: split.reason,
    tone: fault ? '严重' : '注意',
    fault,
    to,
    ref,
    text,
  }
}

function splitAlert(text) {
  if (/^还有 \d+ 条报警$/.test(text)) {
    return { name: text, reason: '查看其余', more: true }
  }
  if (text.startsWith('证书 ')) {
    const body = text.slice(3).trim()
    const hit = takeReason(body, ['已过期', '即将到期'])
    if (hit) return { name: hit.name, reason: hit.reason }
  }
  const hit = takeReason(text, FIXED_REASONS)
  if (hit) return hit
  for (const re of PATTERN_REASONS) {
    const m = text.match(re)
    if (m && m[1]) return { name: m[1], reason: m[2] }
  }
  return { name: text, reason: '' }
}

function takeReason(text, reasons) {
  for (const reason of reasons) {
    const mark = ' ' + reason
    if (text.endsWith(mark) && text.length > mark.length) {
      return { name: text.slice(0, -mark.length), reason }
    }
  }
  return null
}
