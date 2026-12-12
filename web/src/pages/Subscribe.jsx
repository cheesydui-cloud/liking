import { useEffect, useState } from 'react'
import { api } from '../lib/api'
import { useToast } from '../components/Layout'
import { Badge, PageHead } from '../components/ui'
import { catsForPreset as _cats, rulePresets } from '../components/SubRules'
import { testRule } from '../lib/ruleTest'
import { SubRuleCatalog } from '../components/SubRules'

export function SubscribeRulesPanel() {
  const toast = useToast()
  const [preset, setPreset] = useState('balanced')
  const [cats, setCats] = useState([])
  const [catalog, setCatalog] = useState([])
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState(null)
  const [testInput, setTestInput] = useState('')
  const [testResult, setTestResult] = useState(null)

  const load = () => api.get('/settings').then(d => {
    const p = d.sub_rule_preset || 'balanced'
    const list = Array.isArray(d.sub_rule_catalog) ? d.sub_rule_catalog : []
    setPreset(p)
    setCatalog(list)
    const initialCats = Array.isArray(d.sub_rule_categories) ? d.sub_rule_categories : _cats(p, list)
    setCats(initialCats)
    setSaved({ preset: p, cats: initialCats })
  }).catch(e => toast(e.message, 'error'))

  useEffect(() => { load() }, [])

  const pickPreset = (id) => {
    setPreset(id)
    if (id !== 'custom') setCats(_cats(id, catalog))
  }

  const toggle = (name) => {
    setPreset('custom')
    setCats(prev => prev.includes(name) ? prev.filter(x => x !== name) : [...prev, name])
  }

  const save = async (e) => {
    e.preventDefault()
    setBusy(true)
    try {
      await api.put('/settings', { sub_rule_preset: preset, sub_rule_categories: cats })
      toast('已保存')
      load()
    } catch (err) { toast(err.message, 'error') }
    finally { setBusy(false) }
  }

  const dirty = saved ? (preset !== saved.preset || JSON.stringify([...cats].sort()) !== JSON.stringify([...saved.cats].sort())) : false
  const modeDesc = {
    minimal: '只留最必要的规则，适合只想稳定上网的人。',
    balanced: '常用类别齐全，日常使用推荐这一档。',
    comprehensive: '类别最全，规则集更大，客户端首次更新更慢。',
    custom: '自己勾选类别，改动后自动切到这一档。',
  }
  const selectedCats = catalog.filter(c => cats.includes(c.name))
  return (
    <form onSubmit={save} className="space-y-4">
      <div className="card p-5 space-y-4">
        <div>
          <div className="text-[15px] font-medium">分流规则</div>
          <p className="text-[12.5px] text-ink-mut mt-1 leading-relaxed">
            默认写入所有用户的 Clash Meta 与 sing-box 订阅。用户页可单独改。节点仍由套餐决定，通用 URI 不受影响。规则集来自 MetaCubeX，客户端第一次更新会下载。
          </p>
        </div>
        <div className="mode-grid" role="radiogroup" aria-label="规则模式">
          {rulePresets.map(([id, label]) => {
            const n = id === 'custom' ? cats.length : _cats(id, catalog).length
            const on = preset === id
            return (
              <button key={id} type="button" role="radio" aria-checked={on} className={`mode-card${on ? ' is-on' : ''}`} onClick={() => pickPreset(id)}>
                {on ? <span className="mode-picked"><Badge tone="warn">已选择</Badge></span> : null}
                <div className="text-[15px] font-semibold">{label}</div>
                <div className="text-[12px] text-ink-mut mt-1">{n} 类规则</div>
                <p className="text-[13px] text-ink-soft mt-2 leading-relaxed">{modeDesc[id]}</p>
              </button>
            )
          })}
        </div>
        <div>
          <div className="kicker mb-2">规则选择</div>
          <SubRuleCatalog catalog={catalog} cats={cats} onToggle={toggle} />
          <p className="text-[12px] text-ink-mut mt-2">{cats.length} 类。广告拦截默认丢弃；私有网络和国内默认直连；其余走节点选择。</p>
        </div>
      </div>
      <div className="card p-5 space-y-3">
        <div className="text-[15px] font-medium">规则预览</div>
        {selectedCats.length === 0 ? (
          <div className="text-[13px] text-ink-mut">还没有选择任何类别，订阅只会带默认直连与代理规则。</div>
        ) : selectedCats.map((c, i) => (
          <div key={c.name} className="kv-row">
            <span className="kv-k tabular-nums">{i + 1}</span>
            <span className="kv-v">{c.label || c.name}</span>
            <Badge tone={/ad|广告|拦截/.test(`${c.name} ${c.label}`) ? 'danger' : 'ok'}>{/ad|广告|拦截/.test(`${c.name} ${c.label}`) ? '拦截' : '代理'}</Badge>
          </div>
        ))}
      </div>
      <div className="card p-5 space-y-3">
        <div className="text-[15px] font-medium">规则测试器</div>
        <p className="text-[12.5px] text-ink-mut leading-relaxed">输入域名或 IP 预估出口。规则集本体在客户端下载匹配，这里是按已选类别的预估，不是客户端实际命中结果。</p>
        <div className="flex flex-wrap gap-2">
          <input className="input-field" style={{ maxWidth: 360 }} placeholder="例如 www.youtube.com" value={testInput}
            onChange={e => setTestInput(e.target.value)}
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); setTestResult(testRule(testInput, catalog, cats)) } }}
            aria-label="测试域名或 IP" />
          <button type="button" className="btn-primary" onClick={() => setTestResult(testRule(testInput, catalog, cats))}>测试</button>
        </div>
        {testResult ? (
          <div className="text-[13px] flex items-center gap-2 flex-wrap">
            <span className="font-mono">{testResult.host}</span>
            <Badge tone={testResult.action === '拦截' ? 'danger' : testResult.action === '直连' ? 'muted' : 'ok'}>{testResult.action}</Badge>
            <span className="text-ink-mut">{testResult.reason}</span>
          </div>
        ) : null}
      </div>
      <div className="sticky-save">
        <span className="text-[13px] text-ink-mut flex-1">{dirty ? '有未保存的修改' : '已保存，无未保存修改'}</span>
        <button className="btn-primary" disabled={busy || !dirty}>{busy ? '保存中…' : '保存'}</button>
      </div>
    </form>
  )
}

export default function Subscribe() {
  return (
    <div>
      <PageHead title="分流规则" desc="配置流量分流策略，不同模式会生成不同的路由规则集合" />
      <SubscribeRulesPanel />
    </div>
  )
}
