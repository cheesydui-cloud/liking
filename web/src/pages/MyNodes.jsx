import { useEffect, useMemo, useState } from 'react'
import { useDialog, useToast } from '../components/Layout'
import { api } from '../lib/api'
import { copyText } from '../lib/copy'
import { cacheGen, peekList, putList } from '../lib/listCache'
import { startPoll } from '../lib/poll'
import { asArray, isAbort } from '../lib/safe'
import { NodeCard, periodBytes } from '../components/LineCard'
import {
  Empty, FilterTabs, Icon, Modal, PageHead, SearchInput, SkeletonRows,
} from '../components/ui'

function groupByServer(list) {
  const sorted = [...list].sort((a, b) => periodBytes(b) - periodBytes(a) || String(a.name || '').localeCompare(String(b.name || ''), 'zh'))
  const by = new Map()
  for (const n of sorted) {
    const sid = Number(n.server_id) || 0
    let g = by.get(sid)
    if (!g) {
      g = { id: sid, name: n.server_name || '未分组', online: !!n.server_online, nodes: [] }
      by.set(sid, g)
    }
    g.nodes.push(n)
  }
  return [...by.values()]
}

function hiddenSummary(hidden) {
  const n = { '停用': 0, '实例已满': 0, '缺核心': 0 }
  for (const h of asArray(hidden)) {
    if (n[h.reason] != null) n[h.reason] += 1
  }
  const parts = Object.entries(n).filter(([, c]) => c).map(([k, c]) => `${k} ${c}`)
  return parts.length ? parts.join(' / ') : asArray(hidden).map(h => h.reason).filter(Boolean).join(' / ')
}

export default function MyNodes() {
  const toast = useToast()
  const dialog = useDialog()
  const cached = peekList('me-nodes')
  const [payload, setPayload] = useState(() => cached ?? { nodes: [], hidden: [], starred: [] })
  const [ready, setReady] = useState(() => cached !== undefined)
  const [error, setError] = useState('')
  const [q, setQ] = useState('')
  const [kind, setKind] = useState('')
  const [openHidden, setOpenHidden] = useState(false)
  const [shareText, setShareText] = useState('')
  const [starBusy, setStarBusy] = useState(false)

  const [dialNode, setDialNode] = useState(null)
  const [dialValue, setDialValue] = useState('')
  const [dialBusy, setDialBusy] = useState(false)

  const load = async () => {
    try {
      const d = await api.get('/me/nodes')
      const g = cacheGen()
      const next = {
        nodes: asArray(d.nodes),
        hidden: asArray(d.hidden),
        starred: asArray(d.starred),
        announce: d.announce || '',
        package_name: d.package_name || '',
        package_guide: d.package_guide || '',
      }
      setPayload(putList('me-nodes', next, g))
      setError('')
    } catch (e) {
      if (isAbort(e)) return
      setError(e.message || '加载失败')
    }
    setReady(true)
  }
  useEffect(() => startPoll(async (signal) => {
    try {
      const d = await api.get('/me/nodes', signal)
      const g = cacheGen()
      const next = {
        nodes: asArray(d.nodes),
        hidden: asArray(d.hidden),
        starred: asArray(d.starred),
        announce: d.announce || '',
        package_name: d.package_name || '',
        package_guide: d.package_guide || '',
      }
      setPayload(putList('me-nodes', next, g))
      setError('')
    } catch (e) {
      if (isAbort(e)) return
      setError(e.message || '加载失败')
      setReady(true)
      throw e
    }
    setReady(true)
  }, 15000), [])

  const saveDial = async () => {
    if (!dialNode) return
    setDialBusy(true)
    try {
      await api.put(`/me/nodes/${dialNode.id}/dial-host`, { wg_dial_host: dialValue.trim() })
      toast(dialValue.trim() ? '前置地址已保存，订阅已用新地址' : '已清空，恢复默认地址')
      setDialNode(null)
      load()
    } catch (e) {
      toast(e.message, 'error')
    } finally {
      setDialBusy(false)
    }
  }

  const nodes = asArray(payload.nodes)
  const hidden = asArray(payload.hidden)
  const starred = asArray(payload.starred)

  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return nodes.filter(n => {
      const forwarded = n.line_kind === 'chain' || n.line_kind === 'traffic'
      if (kind === 'direct' && forwarded) return false
      if (kind === 'chain' && !forwarded) return false
      if (!needle) return true
      const hay = [n.name, n.host, n.port, n.profile, n.server_name]
      return hay.some(x => String(x || '').toLowerCase().includes(needle))
    })
  }, [nodes, q, kind])

  const starring = starred.length > 0
  const inSub = useMemo(
    () => filtered.filter(n => !starring || n.starred || starred.includes(Number(n.id))),
    [filtered, starring, starred],
  )
  const outSub = useMemo(
    () => (starring ? filtered.filter(n => !n.starred && !starred.includes(Number(n.id))) : []),
    [filtered, starring, starred],
  )
  const inGroups = useMemo(() => groupByServer(inSub), [inSub])
  const outGroups = useMemo(() => groupByServer(outSub), [outSub])

  const copyNode = async (n) => {
    if (n?.profile === 'wireguard' && n.conf) {
      setShareText(n.conf)
      try { await copyText(n.conf); toast('已复制 WireGuard 配置') }
      catch { toast('请从窗口里复制配置', 'error') }
      return
    }
    if (!n?.uri) {
      toast('这个节点还没有分享链接', 'error')
      return
    }
    try {
      await copyText(n.uri)
      toast('已复制节点链接')
    } catch {
      setShareText(n.uri)
      toast('浏览器不允许自动复制，请手动选中链接', 'error')
    }
  }

  const copyAll = async () => {
    const uris = inSub.map(n => n.uri).filter(Boolean)
    if (!uris.length) {
      toast('没有可复制的链接', 'error')
      return
    }
    const text = uris.join('\n')
    try {
      await copyText(text)
      toast(`已复制 ${uris.length} 条链接`)
    } catch {
      setShareText(text)
      toast('浏览器不允许自动复制，请手动选中链接', 'error')
    }
  }

  const toggleStar = async (n) => {
    const id = Number(n.id)
    const on = starred.includes(id)
    if (!on && starred.length === 0) {
      const ok = await dialog.confirm({
        title: '只让标星的进订阅',
        message: '之后只有标星的节点进 Clash 和订阅，其余会消失。一个都不标时，全部可用节点都会进。',
        okText: '标星',
      })
      if (!ok) return
    }
    const next = on ? starred.filter(x => Number(x) !== id) : [...starred, id]
    setPayload(prev => {
      const updated = {
        ...prev,
        starred: next,
        nodes: (prev.nodes || []).map(x => Number(x.id) === id ? { ...x, starred: !on } : x),
      }
      putList('me-nodes', updated, cacheGen())
      return updated
    })
    setStarBusy(true)
    try {
      await api.put('/me/starred', { inbound_ids: next })
    } catch (e) {
      toast(e.message, 'error')
      load()
    } finally {
      setStarBusy(false)
    }
  }

  const emptyHint = () => {
    if (q || kind) return '换个关键词或筛选。'
    if (hidden.length) return `有 ${hidden.length} 个节点未进订阅（${hiddenSummary(hidden)}）。`
    return '先到管理页加节点。标星后只把常用节点放进订阅；不标则全部进。'
  }

  return (
    <div>
      <PageHead
        title="节点"
        desc="这些是你套餐里能用的节点。复制的是你自己的链接；标星后只让标星的进订阅，一个都不标则全部进。"
        actions={inSub.some(n => n.uri) ? (
          <button type="button" className="mp-btn-pri" onClick={copyAll}>复制进订阅的链接</button>
        ) : null}
      />
      {error ? <div className="alert-row is-warn mb-4">{error}</div> : null}
      {payload.package_guide ? (
        <div className="mp-card p-5 mb-4">
          <div className="mp-chart-head">
            <span className="mp-chart-title">使用说明</span>
            <span className="mp-chart-sum">{payload.package_name || '当前套餐'}</span>
          </div>
          <p className="whitespace-pre-wrap text-[13px] leading-relaxed">{payload.package_guide}</p>
        </div>
      ) : null}
      {nodes.length > 0 || q || kind ? (
        <div className="mp-filterrow flex flex-col sm:flex-row gap-2 mb-3">
          <SearchInput value={q} onChange={e => setQ(e.target.value)} placeholder="搜索名称 / 实例 / 地址" />
          <FilterTabs
            value={kind}
            onChange={setKind}
            items={[['','全部'],['direct','直连'],['chain','中转']]}
          />
          <span className="mp-fnote max-sm:hidden">
            {starring ? `星标 ${starred.length} 个进订阅，其余不进` : '未标星，下面全部进订阅'}
          </span>
        </div>
      ) : null}

      {!ready ? (
        <div className="card overflow-hidden"><SkeletonRows /></div>
      ) : nodes.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="还没有可用节点" hint={emptyHint()} />
        </div>
      ) : filtered.length === 0 ? (
        <div className="card overflow-hidden">
          <Empty title="没有匹配的节点" hint="换个关键词或筛选。" />
        </div>
      ) : (
        <div>
          {inGroups.map(g => (
            <section key={`in-${g.id}`} className="node-cluster">
              <div className="mp-ghead">
                <span className={`mp-pill ${g.online ? 'is-ok' : 'is-off'}`}><i aria-hidden="true" />{g.online ? '在线' : '离线'}</span>
                <span className="mp-gname truncate">{g.name}</span>
                <span className="mp-count">{g.nodes.length} 个节点</span>
              </div>
              <div className="machine-grid">
                {g.nodes.map(n => (
                  <NodeCard key={n.id} n={n} starBusy={starBusy} onStar={toggleStar} onCopy={copyNode} extra={n.profile === 'wireguard' ? (
                    <button type="button" className="mp-copy" onClick={() => { setDialNode(n); setDialValue(n.wg_dial_host || '') }}>
                      {n.wg_dial_host ? '改前置' : '前置地址'}
                    </button>
                  ) : null} />
                ))}
              </div>
            </section>
          ))}
          {outGroups.length > 0 ? (
            <div className="mt-6">
              <div className="mp-sechead">
                <span className="mp-secname">未进订阅</span>
                <span className="mp-count">{outSub.length} 个</span>
                <span className="mp-note text-[12px] text-ink-mut">标星后才会进订阅，卡片弱化显示</span>
              </div>
              {outGroups.map(g => (
                <section key={`out-${g.id}`} className="node-cluster">
                  <div className="mp-ghead">
                    <span className={`mp-pill ${g.online ? 'is-ok' : 'is-off'}`}><i aria-hidden="true" />{g.online ? '在线' : '离线'}</span>
                    <span className="mp-gname truncate">{g.name}</span>
                    <span className="mp-count">{g.nodes.length} 个节点</span>
                  </div>
                  <div className="machine-grid">
                    {g.nodes.map(n => (
                      <NodeCard key={n.id} n={n} starBusy={starBusy} onStar={toggleStar} onCopy={copyNode} dim extra={n.profile === 'wireguard' ? (
                        <button type="button" className="mp-copy" onClick={() => { setDialNode(n); setDialValue(n.wg_dial_host || '') }}>
                          {n.wg_dial_host ? '改前置' : '前置地址'}
                        </button>
                      ) : null} />
                    ))}
                  </div>
                </section>
              ))}
            </div>
          ) : null}
        </div>
      )}

      {ready && hidden.length > 0 ? (
        <div className="mt-6">
          <button type="button" className="mp-sechead" onClick={() => setOpenHidden(v => !v)} aria-expanded={openHidden}>
            <span className="mp-secname">不可用</span>
            <span className="mp-count">{hidden.length} 个</span>
            <span className="text-[12px] text-ink-mut">{hiddenSummary(hidden)}，{openHidden ? '点开收起' : '点开看明细'}</span>
          </button>
          {openHidden ? (
            <div className="machine-grid">
              {hidden.map(h => (
                <div key={h.id} className="mp-card mp-ncard is-dim">
                  <div className="mp-ntop">
                    <div className="min-w-0 flex-1">
                      <div className="mp-nm truncate" title={h.name}>{h.name}</div>
                      <div className="mp-tags">
                        <span className="mp-pill is-off"><i aria-hidden="true" />{h.reason}</span>
                      </div>
                    </div>
                  </div>
                  <div className="mp-addr">{h.server_name || '未知实例'}</div>
                </div>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}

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
        <p className="text-[12px] text-ink-mut mb-2">{String(shareText).includes('[Interface]') ? '保存成 .conf 后用官方 WireGuard 或 OpenWrt 导入。Clash 和 sing-box 订阅里已经带上这一条。' : '粘贴到小火箭 / v2rayN / Nekobox 即可导入。'}</p>
        <code className={`block text-[12px] font-mono p-3 ${String(shareText).includes('[Interface]') ? 'whitespace-pre-wrap' : 'break-all'}`} style={{ background: 'var(--color-fill)' }}>{shareText}</code>
      </Modal>

      <Modal open={!!dialNode} title={dialNode ? `前置地址 · ${dialNode.name}` : '前置地址'} onClose={() => setDialNode(null)} footer={
        <>
          <button type="button" className="btn-ghost" onClick={() => setDialNode(null)}>取消</button>
          <button type="button" className="btn-primary" disabled={dialBusy} onClick={saveDial}>{dialBusy ? '保存中…' : '保存'}</button>
        </>
      }>
        <p className="text-[12px] text-ink-mut mb-2">
          有自己的中转服务器时填这里：填了之后，这个节点的订阅地址和配置文件会改成你填的地址，刷新订阅也不会被冲掉。
          只填主机名或 IP 也行（端口沿用节点端口），带端口写成 主机:端口。留空保存 = 恢复默认地址。
        </p>
        <input
          className="input-field font-mono"
          value={dialValue}
          onChange={e => setDialValue(e.target.value)}
          placeholder={dialNode ? `${dialNode.host || '默认地址'}${dialNode.port ? `:${dialNode.port}` : ''}` : ''}
          maxLength={270}
        />
        {dialNode?.wg_dial_host ? (
          <p className="text-[12px] text-ink-mut mt-2">当前已设置：<span className="font-mono">{dialNode.wg_dial_host}</span></p>
        ) : null}
      </Modal>
    </div>
  )
}
