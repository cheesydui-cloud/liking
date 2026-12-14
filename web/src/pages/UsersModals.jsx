import { useEffect, useState } from 'react'
import { api } from '../lib/api'
import { useToast } from '../components/Layout'
import { Field, Modal, fmtDate } from '../components/ui'
import { SubRulePicker, catsForPreset, presetLabel, userRulePresets } from '../components/SubRules'

// v0.11.0 #20: the three user sub-form modals (分流规则 / 访问限制 /
// IP 白名单) split out of Users.jsx unchanged — pure file move.

export function UserRulesModal({ user, onClose, onSaved }) {
  const toast = useToast()
  const [preset, setPreset] = useState(user.sub_rule_preset || '')
  const [cats, setCats] = useState(Array.isArray(user.sub_rule_categories) ? user.sub_rule_categories : [])
  const [catalog, setCatalog] = useState([])
  const [globalPreset, setGlobalPreset] = useState('balanced')
  const [globalCats, setGlobalCats] = useState([])
  const [busy, setBusy] = useState(false)
  const [ready, setReady] = useState(false)

  useEffect(() => {
    api.get('/settings').then(d => {
      const gp = d.sub_rule_preset || 'balanced'
      const list = Array.isArray(d.sub_rule_catalog) ? d.sub_rule_catalog : []
      const gc = Array.isArray(d.sub_rule_categories) ? d.sub_rule_categories : catsForPreset(gp, list)
      setCatalog(list)
      setGlobalPreset(gp)
      setGlobalCats(gc)
      const p = user.sub_rule_preset || ''
      setPreset(p)
      if (!p) setCats(gc)
      else if (p === 'custom') setCats(Array.isArray(user.sub_rule_categories) ? user.sub_rule_categories : [])
      else setCats(catsForPreset(p, list))
      setReady(true)
    }).catch(e => toast(e.message, 'error'))
  }, [user])

  const pickPreset = (id) => {
    setPreset(id)
    if (!id) setCats(globalCats)
    else if (id !== 'custom') setCats(catsForPreset(id, catalog))
  }

  const toggle = (name) => {
    setPreset('custom')
    setCats(prev => prev.includes(name) ? prev.filter(x => x !== name) : [...prev, name])
  }

  const save = async () => {
    setBusy(true)
    try {
      await api.put(`/users/${user.id}`, {
        sub_rule_preset: preset,
        sub_rule_categories: preset ? cats : [],
      })
      toast('已保存')
      onSaved()
      onClose()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  return (
    <Modal open title={`${user.username} 的分流规则`} onClose={onClose} size="lg" footer={
      <>
        <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
        <button type="button" className="btn-primary" disabled={busy || !ready} onClick={save}>{busy ? '保存中…' : '保存'}</button>
      </>
    }>
      <div className="space-y-4">
        <p className="text-[12px] text-ink-mut leading-relaxed">
          只改这个用户的 Clash Meta 与 sing-box 订阅。跟随全局则用「分流」里的规则。节点仍由套餐决定，通用 URI 不受影响。
        </p>
        {!preset ? (
          <p className="text-[12px] text-ink-mut">当前全局：{presetLabel(globalPreset)}，{globalCats.length} 类。点规则会变成这个用户自己的自定义。</p>
        ) : null}
        <SubRulePicker
          preset={preset}
          cats={cats}
          catalog={catalog}
          onPreset={pickPreset}
          onToggle={toggle}
          items={userRulePresets}
        />
      </div>
    </Modal>
  )
}

export function UserDenyModal({ user, onClose, onSaved }) {
  const toast = useToast()
  const [catalog, setCatalog] = useState(siteDenyFallback)
  const [mode, setMode] = useState(() => siteFilterModeOf(user))
  const [cats, setCats] = useState(Array.isArray(user.site_deny_categories) ? user.site_deny_categories : [])
  const [custom, setCustom] = useState(Array.isArray(user.site_deny_domains) ? user.site_deny_domains.join('\n') : '')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    api.get('/settings').then(d => {
      const list = Array.isArray(d.site_deny_catalog) && d.site_deny_catalog.length ? d.site_deny_catalog : siteDenyFallback
      setCatalog(list)
    }).catch(() => setCatalog(siteDenyFallback))
  }, [user])

  const toggle = (name) => {
    setCats(prev => prev.includes(name) ? prev.filter(x => x !== name) : [...prev, name])
  }

  const save = async () => {
    const domains = mode ? parseDenyLines(custom) : []
    if (mode && domains.length > 50) {
      toast('自定义域名最多 50 个', 'error')
      return
    }
    if (mode === 'allow' && !cats.length && !domains.length) {
      toast('只允许至少选一个网站', 'error')
      return
    }
    setBusy(true)
    try {
      await api.put(`/users/${user.id}`, {
        site_filter_mode: mode,
        site_deny_categories: mode ? cats : [],
        site_deny_domains: mode ? domains : [],
      })
      toast('已保存，节点立刻生效')
      onSaved()
      onClose()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const hint = mode === 'allow'
    ? '只放行勾选的网站。走节点的流量立刻拦截。只允许时会关掉 Clash / sing-box 的国内直连，否则百度这些根本不到节点，需要重新拉取订阅。v2rayN 请关掉绕过大陆。局域网仍直连。测活和常用 DNS 自动放行。已建立的连接可能要重连。Mieru 无效。'
    : '在节点上拦截，Clash、v2rayN、URI 都生效，不用更新订阅。已建立的连接可能要重连。访问限制对 Mieru 无效。'

  return (
    <Modal open title={`${user.username} 的访问限制`} onClose={onClose} size="lg" footer={
      <>
        <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
        <button type="button" className="btn-primary" disabled={busy} onClick={save}>{busy ? '保存中…' : '保存'}</button>
      </>
    }>
      <div className="space-y-4">
        <p className="text-[12px] text-ink-mut leading-relaxed">{hint}</p>
        <FilterTabs value={mode} onChange={setMode} items={siteFilterTabs} />
        {mode ? (
          <>
            <div className="space-y-4">
              {catalogGroups(catalog).map(([g, items]) => (
                <div key={g}>
                  <div className="kicker mb-2">{g}</div>
                  <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
                    {items.map(c => {
                      const on = cats.includes(c.name)
                      return (
                        <button
                          key={c.name}
                          type="button"
                          className={`node-pick ${on ? 'is-on' : ''}`}
                          onClick={() => toggle(c.name)}
                        >
                          <span className={`node-check ${on ? 'is-on' : ''}`}>{on ? '✓' : ''}</span>
                          <span className="text-[13px] leading-snug">{c.label}</span>
                        </button>
                      )
                    })}
                  </div>
                </div>
              ))}
            </div>
            <Field label="自定义域名" hint="每行一个，域名或 IP。最多 50 个。">
              <textarea
                className="input-field"
                rows={5}
                placeholder={"instagram.com\n1.1.1.1"}
                value={custom}
                onChange={e => setCustom(e.target.value)}
              />
            </Field>
          </>
        ) : (
          <p className="text-[12px] text-ink-mut">这个用户走节点时不拦网站。</p>
        )}
      </div>
    </Modal>
  )
}

export function UserAllowIPModal({ user, onClose, onSaved }) {
  const toast = useToast()
  const [text, setText] = useState(Array.isArray(user.allow_ips) ? user.allow_ips.join('\n') : '')
  const [busy, setBusy] = useState(false)

  const save = async () => {
    const lines = parseDenyLines(text)
    if (lines.length > 32) {
      toast('IP 白名单最多 32 条', 'error')
      return
    }
    setBusy(true)
    try {
      await api.put(`/users/${user.id}`, { allow_ips: lines })
      toast('已保存，节点立刻生效')
      onSaved()
      onClose()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  return (
    <Modal open title={`${user.username} 的 IP 白名单`} onClose={onClose} footer={
      <>
        <button type="button" className="btn-ghost" onClick={onClose}>取消</button>
        <button type="button" className="btn-primary" disabled={busy} onClick={save}>{busy ? '保存中…' : '保存'}</button>
      </>
    }>
      <div className="space-y-4">
        <p className="text-[12px] text-ink-mut leading-relaxed">
          只限制这个用户从填写的 IP 连接节点。留空则这个用户不限制。同一端口上的其他用户照常连接。Mieru 和 WireGuard 不生效。已建立的连接可能要重连。
        </p>
        <Field label="来源 IP" hint="每行一个 IP 或网段，最多 32 条。">
          <textarea
            className="input-field"
            rows={6}
            placeholder={"1.2.3.4\n10.0.0.0/8"}
            value={text}
            onChange={e => setText(e.target.value)}
          />
        </Field>
      </div>
    </Modal>
  )
}
