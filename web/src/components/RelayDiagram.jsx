const TONES = {
  up: { word: '通' },
  down: { word: '断' },
  udp: { word: 'UDP' },
  skip: { word: '' },
}

function clip(s, n) {
  const r = [...String(s || '')]
  return r.length > n ? `${r.slice(0, n - 1).join('')}…` : r.join('')
}

// Labels are centered on each node, so a name wider than the gap overlaps the next one.
function labelChars(gap) {
  return Math.max(4, Math.min(8, Math.floor((gap - 16) / 12)))
}

function caption(seg) {
  if (seg.st === 'down') return seg.lat ? `断 · ${seg.lat}ms` : '断'
  if (seg.st === 'udp') return seg.lat ? `UDP · ${seg.lat}ms` : 'UDP'
  if (seg.st === 'skip') return '未测'
  return seg.lat ? `${seg.lat}ms` : TONES[seg.st].word
}

function toneOf(status) {
  return TONES[status] ? status : 'skip'
}

/**
 * 中转链路图：入口 → 跳点 → 落地。
 * parts 是节点名数组，marks[i] 描述第 i 段（parts[i] → parts[i+1]）的探测结果，
 * 沿用 Forwards.jsx 里 reach.hops 的形状：{ status: 'up'|'down'|'udp'|'skip', latency_ms }。
 */
export function RelayDiagram({ parts = [], marks = [], label = '' }) {
  const nodes = (parts || []).filter(Boolean).map(String)
  if (nodes.length < 2) return null

  const n = nodes.length
  const gap = n >= 5 ? 120 : n === 4 ? 136 : 150
  const pad = 40
  const width = pad * 2 + gap * (n - 1)
  const height = 78
  const y = 24

  const segs = []
  for (let i = 0; i < n - 1; i++) {
    const m = Array.isArray(marks) ? marks[i] : null
    const st = toneOf(m && m.status)
    const lat = m && (m.latency_ms ?? m.latencyMs)
    const x1 = pad + i * gap
    segs.push({ i, st, lat, x1, x2: x1 + gap })
  }

  return (
    <svg
      className="relay-diagram"
      viewBox={`0 0 ${width} ${height}`}
      style={{ maxWidth: `${width}px` }}
      role="img"
      aria-label={label || nodes.join(' 到 ')}
    >
      {segs.map(s => {
        const mid = (s.x1 + s.x2) / 2
        return (
          <g key={`s${s.i}`} data-tone={s.st}>
            <line
              className="rd-line"
              x1={s.x1 + 7}
              y1={y}
              x2={s.x2 - 7}
              y2={y}
              strokeDasharray={s.st === 'down' || s.st === 'skip' ? '3 4' : undefined}
            />
            {caption(s) ? (
              <text className="rd-mid" x={mid} y={y - 8} textAnchor="middle">{caption(s)}</text>
            ) : null}
          </g>
        )
      })}
      {nodes.map((name, i) => {
        const cx = pad + i * gap
        // 入口没有「到它的那一段」，借用第一段的颜色，让整条链看起来是连着的
        const st = i === 0 ? toneOf(segs[0] ? segs[0].st : 'skip') : toneOf(segs[i - 1] ? segs[i - 1].st : 'skip')
        return (
          <g key={`n${i}`} data-tone={st}>
            {i === 0 ? <text className="rd-tag" x={cx} y={10} textAnchor="middle">入口</text> : null}
            {i === n - 1 ? <text className="rd-tag" x={cx} y={10} textAnchor="middle">落地</text> : null}
            <circle className="rd-ring" cx={cx} cy={y} r="8" />
            <circle className="rd-dot" cx={cx} cy={y} r="4" />
            <text className="rd-label" x={cx} y={y + 25} textAnchor="middle">{clip(name, labelChars(gap))}</text>
          </g>
        )
      })}
    </svg>
  )
}
