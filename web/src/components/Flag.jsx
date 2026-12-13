// 国旗组件：本地内联 SVG 旗集（无外部图片请求）。
// props:
//   code   地区代码，如 'HK'；未知/为空时显示地球兜底。
//   source 'manual' | 'auto'（默认 auto）；manual 时显示「手动」小标。
//   flat   true 时只显示旗（分组头横排版），不带代码小字。
//   name   地区中文名（不传则按内置表查，查不到用代码本身）。
//   title  自定义悬停文案；默认「X · IP 自动识别 / 手动设置」。

export const REGIONS = [
  { code: 'HK', name: '中国香港' },
  { code: 'TW', name: '中国台湾' },
  { code: 'CN', name: '中国' },
  { code: 'JP', name: '日本' },
  { code: 'KR', name: '韩国' },
  { code: 'SG', name: '新加坡' },
  { code: 'US', name: '美国' },
  { code: 'GB', name: '英国' },
  { code: 'DE', name: '德国' },
  { code: 'FR', name: '法国' },
  { code: 'NL', name: '荷兰' },
  { code: 'CA', name: '加拿大' },
  { code: 'AU', name: '澳大利亚' },
  { code: 'IN', name: '印度' },
  { code: 'RU', name: '俄罗斯' },
  { code: 'BR', name: '巴西' },
]

export function regionName(code) {
  const c = String(code || '').toUpperCase()
  const hit = REGIONS.find(r => r.code === c)
  return hit ? hit.name : c
}

// 实例的生效地区：手动优先。返回 { code, source }，无任何地区时 code 为 ''。
export function regionOf(s) {
  if (!s) return { code: '', source: 'auto' }
  const manual = String(s.region_manual || '').trim().toUpperCase()
  if (manual) return { code: manual, source: 'manual' }
  const eff = String(s.region_effective || '').trim().toUpperCase()
  if (eff) return { code: eff, source: 'auto' }
  const auto = String(s.region_auto || '').trim().toUpperCase()
  return { code: auto, source: 'auto' }
}

const FLAGS = {
  HK: (
    <>
      <rect width="30" height="21" fill="#DE2910" />
      <g fill="#fff">
        <ellipse cx="15" cy="6.6" rx="1.9" ry="3.5" />
        <ellipse cx="15" cy="6.6" rx="1.9" ry="3.5" transform="rotate(72 15 10.5)" />
        <ellipse cx="15" cy="6.6" rx="1.9" ry="3.5" transform="rotate(144 15 10.5)" />
        <ellipse cx="15" cy="6.6" rx="1.9" ry="3.5" transform="rotate(216 15 10.5)" />
        <ellipse cx="15" cy="6.6" rx="1.9" ry="3.5" transform="rotate(288 15 10.5)" />
        <circle cx="15" cy="10.5" r="1.15" fill="#DE2910" />
      </g>
    </>
  ),
  JP: (
    <>
      <rect width="30" height="21" fill="#fff" />
      <circle cx="15" cy="10.5" r="4.6" fill="#BC002D" />
    </>
  ),
  US: (
    <>
      <rect width="30" height="21" fill="#fff" />
      <g fill="#B22234">
        <rect y="0" width="30" height="3" /><rect y="6" width="30" height="3" />
        <rect y="12" width="30" height="3" /><rect y="18" width="30" height="3" />
      </g>
      <rect width="13.5" height="10.5" fill="#3C3B6E" />
      <g fill="#fff">
        <circle cx="3.4" cy="2.8" r="1.05" /><circle cx="6.8" cy="2.8" r="1.05" /><circle cx="10.2" cy="2.8" r="1.05" />
        <circle cx="3.4" cy="6" r="1.05" /><circle cx="6.8" cy="6" r="1.05" /><circle cx="10.2" cy="6" r="1.05" />
        <circle cx="3.4" cy="9" r="1.05" /><circle cx="6.8" cy="9" r="1.05" /><circle cx="10.2" cy="9" r="1.05" />
      </g>
    </>
  ),
  SG: (
    <>
      <rect width="30" height="21" fill="#fff" />
      <rect width="30" height="10.5" fill="#EF3340" />
      <circle cx="6.6" cy="5.2" r="3.1" fill="#fff" />
      <circle cx="7.8" cy="5.2" r="2.5" fill="#EF3340" />
      <g fill="#fff">
        <circle cx="11.6" cy="2.6" r=".85" /><circle cx="13.6" cy="4" r=".85" /><circle cx="13.6" cy="7" r=".85" />
        <circle cx="11.6" cy="8.4" r=".85" /><circle cx="10.4" cy="5.5" r=".85" />
      </g>
    </>
  ),
  KR: (
    <>
      <rect width="30" height="21" fill="#fff" />
      <path d="M10.2,10.5 a4.8,4.8 0 0 1 9.6,0 a2.4,2.4 0 0 1 -4.8,0 a2.4,2.4 0 0 0 -4.8,0 Z" fill="#CD2E3A" />
      <path d="M19.8,10.5 a4.8,4.8 0 0 1 -9.6,0 a2.4,2.4 0 0 1 4.8,0 a2.4,2.4 0 0 0 4.8,0 Z" fill="#0047A0" />
      <g fill="#111">
        <rect x="2.6" y="2.4" width="4.6" height="1.15" /><rect x="2.6" y="4.1" width="4.6" height="1.15" /><rect x="2.6" y="5.8" width="4.6" height="1.15" />
        <rect x="22.8" y="2.4" width="4.6" height="1.15" /><rect x="22.8" y="4.1" width="4.6" height="1.15" /><rect x="22.8" y="5.8" width="4.6" height="1.15" />
        <rect x="2.6" y="14.1" width="4.6" height="1.15" /><rect x="2.6" y="15.8" width="4.6" height="1.15" /><rect x="2.6" y="17.5" width="4.6" height="1.15" />
        <rect x="22.8" y="14.1" width="4.6" height="1.15" /><rect x="22.8" y="15.8" width="4.6" height="1.15" /><rect x="22.8" y="17.5" width="4.6" height="1.15" />
      </g>
    </>
  ),
  TW: (
    <>
      <rect width="30" height="21" fill="#FE0000" />
      <rect width="15" height="10.5" fill="#000095" />
      <g fill="#fff">
        <circle cx="7.5" cy="5.25" r="2.1" />
        <path d="M7.5 1.6 L8.1 3.4 L7.5 3.1 L6.9 3.4 Z M7.5 8.9 L8.1 7.1 L7.5 7.4 L6.9 7.1 Z M3.85 5.25 L5.65 5.85 L5.35 5.25 L5.65 4.65 Z M11.15 5.25 L9.35 5.85 L9.65 5.25 L9.35 4.65 Z M4.9 2.65 L6.35 4 L6.2 3.3 L5.5 3.15 Z M10.1 7.85 L8.65 6.5 L8.8 7.2 L9.5 7.35 Z M10.1 2.65 L8.65 4 L8.8 3.3 L9.5 3.15 Z M4.9 7.85 L6.35 6.5 L6.2 7.2 L5.5 7.35 Z" />
      </g>
    </>
  ),
  CN: (
    <>
      <rect width="30" height="21" fill="#DE2910" />
      <path d="M7,3.1 L7.85,5.55 L10.45,5.6 L8.4,7.2 L9.1,9.7 L7,8.25 L4.9,9.7 L5.6,7.2 L3.55,5.6 L6.15,5.55 Z" fill="#FFDE00" />
      <g fill="#FFDE00">
        <circle cx="12.6" cy="3.6" r=".95" /><circle cx="14" cy="5.8" r=".95" />
        <circle cx="14" cy="8.6" r=".95" /><circle cx="12.6" cy="11" r=".95" />
      </g>
    </>
  ),
  DE: (
    <>
      <rect width="30" height="7" fill="#151515" />
      <rect y="7" width="30" height="7" fill="#DD0000" />
      <rect y="14" width="30" height="7" fill="#FFCC00" />
    </>
  ),
  GB: (
    <>
      <rect width="30" height="21" fill="#012169" />
      <path d="M0,0 L30,21 M30,0 L0,21" stroke="#fff" strokeWidth="4" />
      <path d="M0,0 L30,21 M30,0 L0,21" stroke="#C8102E" strokeWidth="1.6" />
      <rect x="12" width="6" height="21" fill="#fff" />
      <rect y="7.5" width="30" height="6" fill="#fff" />
      <rect x="13.2" width="3.6" height="21" fill="#C8102E" />
      <rect y="8.7" width="30" height="3.6" fill="#C8102E" />
    </>
  ),
}

const GLOBE = (
  <>
    <rect width="30" height="21" fill="#E5EDFA" />
    <circle cx="15" cy="10.5" r="7" fill="none" stroke="#4A7FD4" strokeWidth="1.6" />
    <ellipse cx="15" cy="10.5" rx="3.2" ry="7" fill="none" stroke="#4A7FD4" strokeWidth="1.2" />
    <path d="M8 10.5 h14 M9.6 6.2 h10.8 M9.6 14.8 h10.8" stroke="#4A7FD4" strokeWidth="1.2" fill="none" />
  </>
)

export default function Flag({ code, source = 'auto', flat = false, name, title, className = '' }) {
  const c = String(code || '').trim().toUpperCase()
  const label = name || (c ? regionName(c) : '未知地区')
  const manual = source === 'manual'
  const tip = title || (c
    ? `${label} · ${manual ? '手动设置' : 'IP 自动识别'}`
    : '地区未知 · IP 自动识别')
  return (
    <span className={`lk-flag${flat ? ' is-flat' : ''} ${className}`} title={tip}>
      <svg viewBox="0 0 30 21" role="img" aria-label={`${label}国旗/区旗`}>
        {FLAGS[c] || GLOBE}
      </svg>
      {!flat && c ? <span className="lk-flag-code">{c}</span> : null}
      {!flat && manual ? <span className="lk-flag-manual">手动</span> : null}
    </span>
  )
}
