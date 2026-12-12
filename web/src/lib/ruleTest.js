// 分流规则预估测试：规则集本体在客户端下载匹配，前端只能按已选类别
// 与域名关键词做预估，结论必须标注为预估，不能当作客户端实际命中结果。
const PRIVATE_RE = /^(localhost|.*\.local|127\.\d+\.\d+\.\d+|10\.\d+\.\d+\.\d+|192\.168\.\d+\.\d+|172\.(1[6-9]|2\d|3[01])\.\d+\.\d+)$/i

export function testRule(input, catalog, cats) {
  const host = String(input || '').trim().toLowerCase().replace(/^https?:\/\//, '').split('/')[0].split(':')[0]
  if (!host) return null
  if (PRIVATE_RE.test(host)) return { host, action: '直连', reason: '私有网络 / 本机地址默认直连', estimate: true }
  const selected = (catalog || []).filter(c => (cats || []).includes(c.name))
  const hit = selected.find(c => {
    const name = String(c.name || '').toLowerCase()
    const label = String(c.label || '').toLowerCase()
    return (name && host.includes(name)) || (label && host.includes(label))
  })
  if (hit) {
    const blocked = /ad|广告|拦截/.test(`${hit.name} ${hit.label}`)
    return { host, action: blocked ? '拦截' : '代理', reason: `命中已选类别「${hit.label || hit.name}」`, estimate: true }
  }
  if (host.endsWith('.cn') || host.endsWith('.com.cn')) {
    return { host, action: '直连', reason: '国内域名默认直连（预估）', estimate: true }
  }
  return { host, action: '代理', reason: '未命中已选类别，按默认走节点选择（预估）', estimate: true }
}
