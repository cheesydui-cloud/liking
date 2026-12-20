import { useEffect, useRef, useState } from 'react'
import { Navigate, useSearchParams } from 'react-router-dom'
import { api } from '../lib/api'
import { copyText } from '../lib/copy'
import { certDaysLeft, certExpiryTone, certExpiryText } from '../lib/display'
import { useToast, useDialog, useUser } from '../components/Layout'
import { Badge, Empty, Field, Icon, Modal, MoreMenu, PageHead, SearchInput, fmtBytes, fmtDate, fmtDateShort } from '../components/ui'

const emptyIssue = { channel: 'acme-cf', name: '', domains: '', cert_pem: '', key_pem: '' }

const channels = [
  { id: 'acme-cf', title: 'Cloudflare', desc: 'Let\'s Encrypt，DNS 验证。域名不必指向本面板，支持 *.example.com。' },
  { id: 'selfsigned', title: '自签', desc: '面板立刻生成。客户端需跳过证书校验，适合测试。' },
  { id: 'upload', title: '上传', desc: '已有完整证书链和私钥 PEM。' },
]

function sourceLabel(src) {
  if (src === 'acme-cf') return 'Let\'s Encrypt'
  if (src === 'selfsigned') return '自签'
  return '上传'
}

function TotpBox() {
  const toast = useToast()
  const { user, refreshUser } = useUser()
  const [secret, setSecret] = useState('')
  const [uri, setUri] = useState('')
  const [qr, setQr] = useState('')
  const [qrFailed, setQrFailed] = useState(false)
  const [beginFailed, setBeginFailed] = useState(false)
  const [code, setCode] = useState('')
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const pwRef = useRef(null)
  const begunRef = useRef(false)
  const bound = !!user?.totp_enabled

  // 2026-12-20 改版：未绑定用户打开页面即取待确认密钥、直接显示二维码，
  // 不再先输密码点「开始绑定」；密码挪到确认绑定时与 6 位码一起验。
  const loadBegin = async () => {
    setBeginFailed(false)
    try {
      const d = await api.post('/totp/begin', {})
      setSecret(d.secret || '')
      setUri(d.uri || '')
    } catch (e) {
      setBeginFailed(true)
      toast(e.message, 'error')
    }
  }

  useEffect(() => {
    if (bound) { begunRef.current = false; return }
    if (!user || begunRef.current) return
    begunRef.current = true
    loadBegin()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bound, user?.id])

  useEffect(() => {
    if (!uri) { setQr(''); setQrFailed(false); return }
    // O-F2：qrcode 改动态 import，仅在生成 TOTP 二维码时按需加载。
    // 生成失败必须露出来（照 SubPanel QRBlock 先例），不能静默空白。
    let live = true
    setQrFailed(false)
    import('qrcode').then(m => (m.default || m).toDataURL(uri, { width: 200, margin: 1 }))
      .then(url => { if (live) setQr(url) })
      .catch(() => { if (live) { setQr(''); setQrFailed(true) } })
    return () => { live = false }
  }, [uri])

  const copySecret = async () => {
    try {
      await copyText(secret)
      toast('密钥已复制')
    } catch {
      toast('浏览器不允许自动复制，请手动选中密钥', 'error')
    }
  }

  const enable = async (e) => {
    e.preventDefault()
    // 密码管理器自动填充可能只写 DOM 不触发 onChange，状态为空时回读 DOM 兜底。
    const password = pw || (pwRef.current ? pwRef.current.value : '')
    if (!password) { toast('请填写当前密码', 'error'); return }
    setBusy(true)
    try {
      await api.post('/totp/enable', { password, code })
      toast('已开启两步验证')
      setSecret(''); setUri(''); setCode(''); setPw('')
      refreshUser()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const disable = async (e) => {
    e.preventDefault()
    setBusy(true)
    try {
      await api.post('/totp/disable', { password: pw, code })
      toast('已关闭两步验证')
      setPw(''); setCode('')
      refreshUser()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  if (user?.totp_enabled) {
    return (
      <form onSubmit={disable} className="card p-5 max-w-md space-y-4 mt-4">
        <div>
          <div className="text-[15px] font-medium">两步验证</div>
          <p className="text-[12px] text-ink-mut mt-1">已开启。关闭需要当前密码和验证器里的 6 位码。</p>
        </div>
        <Field label="当前密码">
          <input className="input-field" type="password" value={pw} onChange={e => setPw(e.target.value)} required autoComplete="current-password" />
        </Field>
        <Field label="验证码">
          <input className="input-field font-mono" value={code} onChange={e => setCode(e.target.value)} required inputMode="numeric" autoComplete="one-time-code" />
        </Field>
        <button className="btn-danger" disabled={busy}>{busy ? '关闭中…' : '关闭两步验证'}</button>
      </form>
    )
  }

  return (
    <div className="card p-5 max-w-md space-y-4 mt-4">
      <div>
        <div className="text-[15px] font-medium">两步验证</div>
        <p className="text-[12px] text-ink-mut mt-1">用验证器 App 扫下面的二维码，再填 6 位码和当前密码确认绑定。{user?.role === 'admin' ? '建议开启。' : ''}</p>
      </div>
      {!secret ? (
        beginFailed ? (
          <div className="space-y-3">
            <p className="text-[12px]" style={{ color: 'var(--color-danger)' }}>二维码加载失败，请重试。</p>
            <button type="button" className="btn-ghost" onClick={loadBegin}>重新加载</button>
          </div>
        ) : (
          <p className="text-[12px] text-ink-mut">二维码加载中…</p>
        )
      ) : (
        <form onSubmit={enable} className="space-y-3">
          {qr ? <img src={qr} alt="两步验证二维码" width={160} height={160} /> : qrFailed ? (
            <p className="text-[12px]" style={{ color: 'var(--color-danger)' }}>二维码生成失败，请用下方密钥手动添加。</p>
          ) : (
            <p className="text-[12px] text-ink-mut">二维码生成中…</p>
          )}
          <div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[12px] text-ink-mut">手动添加密钥（扫不了码时，在验证器里选「输入密钥」填这一串）</span>
              <button type="button" className="btn-ghost h-8 px-2 text-[12px] shrink-0" onClick={copySecret}>复制</button>
            </div>
            <code className="block text-[12px] font-mono break-all mt-1">{secret}</code>
          </div>
          <Field label="验证码">
            <input className="input-field font-mono" value={code} onChange={e => setCode(e.target.value)} required inputMode="numeric" autoComplete="one-time-code" />
          </Field>
          <Field label="当前密码">
            <input ref={pwRef} className="input-field" type="password" value={pw} onChange={e => setPw(e.target.value)} required autoComplete="current-password" />
          </Field>
          <button className="btn-primary" disabled={busy}>{busy ? '验证中…' : '确认绑定'}</button>
        </form>
      )}
    </div>
  )
}

function AccountForm() {
  const toast = useToast()
  const { user, applySession, refreshUser } = useUser()
  const isAdmin = user?.role === 'admin'
  const [username, setUsername] = useState(user?.username || '')
  const [oldP, setOld] = useState('')
  const [n, setN] = useState('')
  const [n2, setN2] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => { setUsername(user?.username || '') }, [user?.username])

  const submit = async (e) => {
    e.preventDefault()
    if (!oldP) { toast('请填写当前密码', 'error'); return }
    if (!isAdmin && !n) { toast('请填写新密码', 'error'); return }
    if (n && n.length < 6) { toast('新密码至少 6 位', 'error'); return }
    if (n && n !== n2) { toast('两次新密码不一致', 'error'); return }
    setBusy(true)
    try {
      const body = { old_password: oldP }
      if (isAdmin) body.username = username.trim()
      if (n) body.new_password = n
      const data = await api.put('/me', body)
      if (data) applySession(data)
      else await refreshUser()
      toast(n ? '已保存。订阅链接已更换。' : '已保存')
      setOld(''); setN(''); setN2('')
    } catch (err) { toast(err.message, 'error') }
    finally { setBusy(false) }
  }

  return (
    <div className="space-y-5">
      <form onSubmit={submit} className="card p-5 max-w-md space-y-4">
        {isAdmin ? (
          <Field label="用户名">
            <input className="input-field" value={username} onChange={e => setUsername(e.target.value)} required autoComplete="username" />
          </Field>
        ) : (
          <Field label="用户名">
            <div className="text-[14px] font-medium py-1">{user?.username}</div>
          </Field>
        )}
        <Field label="当前密码" hint={isAdmin ? '改用户名或密码都要填写。改完后当前会话仍然有效。' : '改密码需要填写当前密码。改完后当前会话仍然有效。'}>
          <input className="input-field" type="password" value={oldP} onChange={e => setOld(e.target.value)} required autoComplete="current-password" />
        </Field>
        <Field label="新密码" hint={isAdmin ? '留空表示不改密码。至少 6 位。填写新密码会更换订阅链接，已经导入的客户端要重新订阅。' : '至少 6 位。改密码会更换订阅链接，已经导入的客户端要重新订阅。'}>
          <input className="input-field" type="password" value={n} onChange={e => setN(e.target.value)} autoComplete="new-password" required={!isAdmin} />
        </Field>
        <Field label="确认新密码">
          <input className="input-field" type="password" value={n2} onChange={e => setN2(e.target.value)} autoComplete="new-password" disabled={!n} required={!isAdmin} />
        </Field>
        <button className="btn-primary" disabled={busy}>{busy ? '保存中…' : '保存'}</button>
      </form>
      <TotpBox />
      {!isAdmin ? <TelegramBindBox /> : null}
    </div>
  )
}

function TelegramBindBox() {
  const toast = useToast()
  const dialog = useDialog()
  const [bound, setBound] = useState(false)
  const [bot, setBot] = useState('')
  const [code, setCode] = useState('')
  const [exp, setExp] = useState(0)
  const [busy, setBusy] = useState(false)

  const load = async () => {
    const d = await api.get('/me/telegram')
    setBound(!!d.bound)
    setBot(d.bot_username || '')
    if (d.bound) setCode('')
  }

  useEffect(() => {
    load().catch(e => toast(e.message, 'error'))
  }, [])

  useEffect(() => {
    if (!code || bound) return undefined
    const t = setInterval(() => {
      load().catch(() => {})
    }, 3000)
    return () => clearInterval(t)
  }, [code, bound])

  useEffect(() => {
    if (!code || !exp || bound) return undefined
    const ms = exp * 1000 - Date.now()
    if (ms <= 0) {
      setCode('')
      return undefined
    }
    const t = setTimeout(() => setCode(''), ms)
    return () => clearTimeout(t)
  }, [code, exp, bound])

  const issue = async () => {
    const popup = window.open('about:blank', '_blank')
    setBusy(true)
    try {
      const d = await api.post('/me/telegram/bind', {})
      setCode(d.code || '')
      setExp(Number(d.expires_at) || 0)
      if (d.bot_username) setBot(d.bot_username)
      if (d.url && popup) {
        popup.opener = null
        popup.location = d.url
        toast('在 Telegram 里按开始')
      } else if (d.url) {
        window.location.href = d.url
      } else {
        if (popup) popup.close()
        toast(d.code ? '打不开链接，请把页面上的绑定码发给机器人' : '打开失败', 'error')
      }
    } catch (e) {
      if (popup) popup.close()
      toast(e.message, 'error')
    }
    finally { setBusy(false) }
  }

  const unbind = async () => {
    if (!(await dialog.confirm({ title: '解除 Telegram 绑定', message: '解除后 Telegram 里不能再查这个账号。' }))) return
    setBusy(true)
    try {
      await api.del('/me/telegram')
      setBound(false)
      setCode('')
      toast('已解除绑定')
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const who = bot ? `@${bot}` : 'Bot'
  return (
    <div className="card p-5 max-w-md space-y-3">
      <div>
        <div className="text-[15px] font-medium">Telegram</div>
        <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
          {bound
            ? '已绑定。私聊左下角菜单只有订阅链接、流量查询、解除绑定。没有底部按钮。不能改密码或重置订阅。'
            : `点「用 Telegram 打开」，在私聊 ${who} 里按开始就绑定好了。10 分钟内有效。如果说绑定码不对，不要再按开始，把下面的 6 位码按 /bind 加空格加码发过去。`}
        </p>
      </div>
      {code && !bound ? (
        <div>
          <div className="text-[12px] text-ink-mut">如果说绑定码不对，不要再按开始。私聊发送 /bind {code}</div>
          <div className="text-[12px] text-ink-mut mt-1">{exp ? `${fmtDate(exp)} 前有效` : '10 分钟内有效'}</div>
        </div>
      ) : null}
      {bound ? (
        <button type="button" className="btn-danger" disabled={busy} onClick={unbind}>{busy ? '解除中…' : '解除绑定'}</button>
      ) : (
        <button type="button" className="btn-primary" disabled={busy} onClick={issue}>{busy ? '打开中…' : '用 Telegram 打开'}</button>
      )}
    </div>
  )
}

function TelegramCard() {
  const toast = useToast()
  const [f, setF] = useState({
    tg_enabled: false,
    tg_admin_chat: '',
    tg_api_base: '',
    tg_bot_token: '',
    tg_alert_server: true,
    tg_alert_cert: true,
    tg_alert_backup: true,
    tg_alert_expire: true,
    tg_alert_traffic: true,
    tg_user_push_expire: true,
    tg_user_push_traffic: true,
  })
  const [templates, setTemplates] = useState([])
  const [tokenSet, setTokenSet] = useState(false)
  const [bot, setBot] = useState('')
  const [chatID, setChatID] = useState('')
  const [lastError, setLastError] = useState('')
  const [busy, setBusy] = useState(false)
  const [testing, setTesting] = useState(false)
  const [linking, setLinking] = useState(false)

  const load = () => api.get('/settings').then(d => {
    setF({
      tg_enabled: !!d.tg_enabled,
      tg_admin_chat: d.tg_admin_chat || '',
      tg_api_base: d.tg_api_base || '',
      tg_bot_token: '',
      tg_alert_server: d.tg_alert_server !== false,
      tg_alert_cert: d.tg_alert_cert !== false,
      tg_alert_backup: d.tg_alert_backup !== false,
      tg_alert_expire: d.tg_alert_expire !== false,
      tg_alert_traffic: d.tg_alert_traffic !== false,
      tg_user_push_expire: d.tg_user_push_expire !== false,
      tg_user_push_traffic: d.tg_user_push_traffic !== false,
    })
    setTemplates(Array.isArray(d.tg_templates) ? d.tg_templates : [])
    setTokenSet(!!d.tg_bot_token_set)
    setBot(d.tg_bot_username || '')
    setChatID(d.tg_admin_chat || '')
    setLastError(d.tg_last_error || '')
  }).catch(e => toast(e.message, 'error'))

  useEffect(() => { load() }, [])

  useEffect(() => {
    const t = setInterval(() => {
      api.get('/settings').then(d => {
        setChatID(d.tg_admin_chat || '')
        setLastError(d.tg_last_error || '')
        setBot(d.tg_bot_username || '')
        setTokenSet(!!d.tg_bot_token_set)
      }).catch(() => {})
    }, 15000)
    return () => clearInterval(t)
  }, [])

  const save = async (e) => {
    e.preventDefault()
    setBusy(true)
    try {
      const body = {
        tg_enabled: f.tg_enabled,
        tg_api_base: f.tg_api_base.trim(),
        tg_alert_server: f.tg_alert_server,
        tg_alert_cert: f.tg_alert_cert,
        tg_alert_backup: f.tg_alert_backup,
        tg_alert_expire: f.tg_alert_expire,
        tg_alert_traffic: f.tg_alert_traffic,
        tg_user_push_expire: f.tg_user_push_expire,
        tg_user_push_traffic: f.tg_user_push_traffic,
        tg_templates: Object.fromEntries((templates || []).map(t => [t.key, t.value || ''])),
      }
      if (f.tg_bot_token.trim()) body.tg_bot_token = f.tg_bot_token.trim()
      await api.put('/settings', body)
      toast('已保存')
      setF(x => ({ ...x, tg_bot_token: '' }))
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const testSend = async () => {
    setTesting(true)
    try {
      await api.post('/settings/telegram/test', {})
      toast('已发送测试消息')
      load()
    } catch (e) { toast(e.message, 'error') }
    finally { setTesting(false) }
  }

  const openTG = async () => {
    const popup = window.open('about:blank', '_blank')
    setLinking(true)
    try {
      const d = await api.post('/settings/telegram/link', {})
      if (d.url && popup) {
        popup.opener = null
        popup.location = d.url
        toast('在 Telegram 里按开始')
      } else if (d.url) {
        window.location.href = d.url
        toast('在 Telegram 里按开始')
      } else if (popup) {
        popup.close()
        toast('打开失败', 'error')
      }
    } catch (e) {
      if (popup) popup.close()
      toast(e.message, 'error')
    } finally { setLinking(false) }
  }

  const checks = [
    ['tg_alert_server', '机器离线或恢复'],
    ['tg_alert_cert', '证书即将到期'],
    ['tg_alert_backup', '备份失败'],
    ['tg_alert_expire', '用户 3 天内到期'],
    ['tg_alert_traffic', '流量到 80% 或用尽'],
  ]

  return (
    <form onSubmit={save} className="card p-5 settings-form space-y-4">
      <div>
        <div className="text-[15px] font-medium">Telegram</div>
        <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
          用户菜单只有 /sub 订阅链接、/traffic 流量查询、/unbind 解除绑定。没有底部按钮。机器和节点状态只推给管理员。不在群里说话，也不能在 Telegram 里改密码、重置订阅或删用户。保存 Token 后，点「用 Telegram 打开」，在私聊里按开始。
          {bot ? ` 当前 Bot：@${bot}。` : ''}
        </p>
      </div>
      <label className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
        <input type="checkbox" className="mt-1" checked={f.tg_enabled} onChange={e => setF({ ...f, tg_enabled: e.target.checked })} />
        <span>启用</span>
      </label>
      <div className="text-[13px] leading-relaxed">
        {chatID ? `已连接 ${chatID}` : '还没有连接。保存后点「用 Telegram 打开」，在 Telegram 里按开始。'}
      </div>
      {lastError ? <p className="text-[12px] leading-relaxed" style={{ color: 'var(--color-danger)' }}>{lastError}</p> : null}
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <Field label="Bot Token" hint={tokenSet ? '已填写。留空表示不改。前面多了 bot 会自动去掉。' : '向 @BotFather 复制 123456:ABC... 这一串。只写不回显。'}>
          <input className="input-field font-mono" type="password" autoComplete="new-password" value={f.tg_bot_token} onChange={e => setF({ ...f, tg_bot_token: e.target.value })} placeholder={tokenSet ? '••••••••' : ''} />
        </Field>
        <Field label="API 根地址" hint="留空使用 https://api.telegram.org。连不上时填自己的反代，不要带末尾斜杠。">
          <input className="input-field font-mono" value={f.tg_api_base} onChange={e => setF({ ...f, tg_api_base: e.target.value })} placeholder="https://api.telegram.org" />
        </Field>
      </div>
      <div className="space-y-2">
        <div className="text-[13px] font-medium">推送给管理员</div>
        {checks.map(([key, label]) => (
          <label key={key} className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
            <input type="checkbox" className="mt-1" checked={!!f[key]} onChange={e => setF({ ...f, [key]: e.target.checked })} />
            <span>{label}</span>
          </label>
        ))}
      </div>
      <div className="space-y-2">
        <div className="text-[13px] font-medium">用户机器人</div>
        <p className="text-[12px] text-ink-mut leading-relaxed">菜单只有订阅链接、流量查询、解除绑定。节点和机器状态不出现在菜单里，也不会推给用户。到期和流量提醒可以分别关掉。</p>
        {[
          ['tg_user_push_expire', '到期提醒推送给用户', '管理员那边仍由上面的「用户 3 天内到期」控制。'],
          ['tg_user_push_traffic', '流量提醒推送给用户', '管理员那边仍由上面的「流量到 80% 或用尽」控制。'],
        ].map(([key, label, hint]) => (
          <label key={key} className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
            <input type="checkbox" className="mt-1" checked={!!f[key]} onChange={e => setF({ ...f, [key]: e.target.checked })} />
            <span>
              {label}
              <span className="block text-[12px] text-ink-mut mt-0.5">{hint}</span>
            </span>
          </label>
        ))}
      </div>
      {templates.length ? (
        <div className="space-y-3">
          <div>
            <div className="text-[13px] font-medium">推送模板</div>
            <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">留空就用默认文案。用户收到的账号摘要不含节点。机器、证书和备份只发给管理员。</p>
          </div>
          {templates.map(t => (
            <Field key={t.key} label={`${t.audience === 'admin' ? '管理员 · ' : '用户 · '}${t.label}`} hint={t.hint}>
              <textarea
                className="input-field font-mono text-[12px] min-h-[72px]"
                value={t.value || ''}
                placeholder={t.fallback || ''}
                maxLength={400}
                onChange={e => setTemplates(list => list.map(x => x.key === t.key ? { ...x, value: e.target.value } : x))}
              />
            </Field>
          ))}
        </div>
      ) : null}
      <div className="flex items-center gap-2 flex-wrap">
        <button className="btn-primary" disabled={busy}>{busy ? '保存中…' : '保存'}</button>
        <button type="button" className="btn-ghost" disabled={linking || busy || testing || !tokenSet || !f.tg_enabled || !!f.tg_bot_token.trim()} onClick={openTG}>{linking ? '打开中…' : '用 Telegram 打开'}</button>
        <button type="button" className="btn-ghost" disabled={testing || busy} onClick={testSend}>{testing ? '发送中…' : '发送测试'}</button>
      </div>
    </form>
  )
}

function AuditPanel() {
  const toast = useToast()
  const [rows, setRows] = useState(null)
  const [sessions, setSessions] = useState([])
  const [auditQ, setAuditQ] = useState('')
  useEffect(() => {
    api.get('/audit').then(d => setRows(d.audit || [])).catch(e => toast(e.message, 'error'))
    api.get('/sessions').then(d => setSessions(d.sessions || [])).catch(() => {})
  }, [])
  return (
    <div className="settings-form space-y-5">
      <div className="card overflow-hidden">
        <div className="px-5 py-4">
          <div className="text-[15px] font-medium">操作记录</div>
          <p className="text-[12px] text-ink-mut mt-1">最近 200 条。只读，可按动作或详情搜索。</p>
          <div className="mt-3"><SearchInput value={auditQ} onChange={e => setAuditQ(e.target.value)} placeholder="搜索动作 / 详情" /></div>
        </div>
        {!rows ? (
          <div className="px-5 pb-5 text-[13px] text-ink-mut">加载中…</div>
        ) : rows.length === 0 ? (
          <Empty title="还没有记录" />
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead><tr><th>时间</th><th>动作</th><th>详情</th></tr></thead>
              <tbody>
                {rows.filter(a => !auditQ.trim() || `${a.action} ${a.detail}`.toLowerCase().includes(auditQ.trim().toLowerCase())).map(a => (
                  <tr key={a.id}>
                    <td className="text-[12px] whitespace-nowrap">{fmtDate(a.at)}</td>
                    <td className="font-mono text-[12px]">{a.action}</td>
                    <td className="text-[12px] text-ink-mut">{a.detail}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {sessions.length > 0 && (
        <div className="card overflow-hidden">
          <div className="px-5 py-4">
            <div className="text-[15px] font-medium">在线会话</div>
            <p className="text-[12px] text-ink-mut mt-1">只读。每个账号当前有效登录数。</p>
          </div>
          <div className="table-wrap">
            <table className="data">
              <thead><tr><th>用户</th><th>会话</th></tr></thead>
              <tbody>
                {sessions.map((s, i) => (
                  <tr key={i}>
                    <td>{s.username || s.user_id}</td>
                    <td className="tabular-nums">{s.count}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  )
}

function backupLine(s) {
  if (!s) return '正在统计…'
  return `${s.servers} 台实例 · ${s.inbounds} 个节点 · ${s.users} 个用户 · ${s.packages} 个套餐 · ${s.certs} 张证书`
}

function BackupStat({ n, label }) {
  return (
    <div className="px-3 py-2.5" style={{ background: 'var(--color-fill)', borderRadius: 2 }}>
      <div className="text-[16px] font-semibold tabular-nums leading-none">{n == null ? <span className="text-[13px] text-ink-mut">统计中…</span> : n}</div>
      <div className="text-[12px] text-ink-mut mt-1.5">{label}</div>
    </div>
  )
}

function BackupPanel() {
  const toast = useToast()
  const [live, setLive] = useState(null)
  const [busy, setBusy] = useState(false)
  const [file, setFile] = useState(null)
  const [preview, setPreview] = useState(null)
  const [previewErr, setPreviewErr] = useState('')
  const [reading, setReading] = useState(false)
  const [password, setPassword] = useState('')
  const [filePass, setFilePass] = useState('')
  const [encPass, setEncPass] = useState('')
  const [confirmPass, setConfirmPass] = useState('')
  const [ack, setAck] = useState(false)
  const [restoring, setRestoring] = useState(false)
  const [over, setOver] = useState(false)
  const [sched, setSched] = useState({ backup_hour: '3', backup_keep: 7, backup_password: '', backup_password_set: false })
  const [schedLogin, setSchedLogin] = useState('')
  const [schedBusy, setSchedBusy] = useState(false)

  const loadLive = () => api.get('/backup/summary').then(setLive).catch(e => toast(e.message, 'error'))
  const loadSched = () => api.get('/settings').then(d => setSched({
    backup_hour: d.backup_hour || '3',
    backup_keep: d.backup_keep || 7,
    backup_password: '',
    backup_password_set: !!d.backup_password_set,
  })).catch(() => {})
  useEffect(() => { loadLive(); loadSched() }, [])

  const download = async () => {
    const confirm = confirmPass.trim()
    if (!confirm) { toast('请填写当前密码', 'error'); return }
    setBusy(true)
    try {
      const pw = encPass.trim()
      await api.downloadPost('/backup', { password: confirm, encrypt_password: pw }, pw ? 'liking-backup.lkb1' : 'liking-backup.lkbak')
      toast('已开始下载')
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const saveSched = async (e) => {
    e.preventDefault()
    setSchedBusy(true)
    try {
      const body = { backup_hour: String(sched.backup_hour || '3'), backup_keep: Number(sched.backup_keep) || 7 }
      if (sched.backup_password !== '') {
        if (sched.backup_password.length < 8) {
          toast('备份密码至少 8 位', 'error')
          return
        }
        if (!schedLogin) {
          toast('修改备份密码需要当前登录密码', 'error')
          return
        }
        body.backup_password = sched.backup_password
        body.current_password = schedLogin
      }
      await api.put('/settings', body)
      toast('已保存定时备份')
      setSchedLogin('')
      setSched(x => ({ ...x, backup_password: '' }))
      loadSched()
    } catch (err) { toast(err.message, 'error') }
    finally { setSchedBusy(false) }
  }

  const previewFile = async (f, pass) => {
    const fd = new FormData()
    fd.append('file', f)
    if (pass) fd.append('file_password', pass)
    return api.postForm('/backup/preview', fd)
  }

  const pick = async (f) => {
    setOver(false)
    setFile(f || null)
    setPreview(null)
    setPreviewErr('')
    setAck(false)
    setPassword('')
    setFilePass('')
    if (!f) return
    setReading(true)
    try {
      setPreview(await previewFile(f, ''))
    } catch (e) {
      setPreviewErr(e.message)
    } finally {
      setReading(false)
    }
  }

  const retryPreview = async () => {
    if (!file) return
    setReading(true)
    setPreviewErr('')
    try {
      setPreview(await previewFile(file, filePass))
    } catch (e) {
      setPreviewErr(e.message)
    } finally {
      setReading(false)
    }
  }

  const restore = async () => {
    if (!file || !preview || !password || !ack) return
    setRestoring(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      fd.append('password', password)
      if (filePass) fd.append('file_password', filePass)
      await api.postForm('/backup/restore', fd)
      toast('已恢复，请用备份里的管理员账号重新登录')
      window.dispatchEvent(new CustomEvent('lk-unauthorized'))
    } catch (e) { toast(e.message, 'error') }
    finally { setRestoring(false) }
  }

  const steps = [
    { n: '1', t: '新机器安装', d: '装好面板，打开设置 → 备份' },
    { n: '2', t: '上传并恢复', d: '覆盖新机数据，会话会退出' },
    { n: '3', t: '核对面板 URL', d: '域名没变可跳过' },
    { n: '4', t: '重装 Agent', d: '令牌没变，用原来的安装命令' },
  ]

  return (
    <div className="settings-form space-y-5">
      <div className="card p-5 space-y-4">
        <div>
          <div className="text-[15px] font-medium">下载备份</div>
          <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
            整份快照：用户和密码哈希、套餐、节点、证书私钥、Cloudflare Token、面板设置和 Agent 令牌。只保存在你自己的电脑上，不要发到聊天软件。
          </p>
        </div>
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
          <BackupStat n={live?.servers} label="实例" />
          <BackupStat n={live?.inbounds} label="节点" />
          <BackupStat n={live?.users} label="用户" />
          <BackupStat n={live?.certs} label="证书" />
        </div>
        <Field label="当前密码" hint="下载备份需要确认身份">
          <input className="input-field max-w-md" type="password" autoComplete="current-password" value={confirmPass} onChange={e => setConfirmPass(e.target.value)} />
        </Field>
        <Field label="加密密码" hint="留空则用已保存的定时加密密码。两边都空时不能下载明文。">
          <input className="input-field max-w-md" type="password" autoComplete="new-password" value={encPass} onChange={e => setEncPass(e.target.value)} placeholder="留空用已保存的密码" />
        </Field>
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" className="btn-primary" disabled={busy} onClick={download}>
            <Icon name="download" size={15} /> {busy ? '正在打包…' : '下载加密备份'}
          </button>
          <span className="text-[12px] text-ink-mut">文件名 liking-backup-日期.lkb1</span>
        </div>
      </div>

      <form onSubmit={saveSched} className="card p-5 space-y-4">
        <div>
          <div className="text-[15px] font-medium">定时备份</div>
          <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
            按面板时区每天写一份到数据目录 backups/，只保留最近 N 份。填 off 关闭。升级面板前安装脚本也会另存一份。
          </p>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <Field label="小时" hint="0–23，或 off">
            <input className="input-field" value={sched.backup_hour} onChange={e => setSched({ ...sched, backup_hour: e.target.value })} placeholder="3" />
          </Field>
          <Field label="保留份数">
            <input className="input-field" type="number" min="1" max="30" value={sched.backup_keep} onChange={e => setSched({ ...sched, backup_keep: e.target.value })} />
          </Field>
          <Field label="定时加密密码" hint={sched.backup_password_set ? '已保存。留空不改。至少 8 位。没设密码则跳过定时备份。' : '至少 8 位。没设密码则跳过定时备份。'}>
            <input className="input-field" type="password" autoComplete="new-password" value={sched.backup_password} onChange={e => setSched({ ...sched, backup_password: e.target.value })} placeholder={sched.backup_password_set ? '••••••••' : ''} />
          </Field>
        </div>
        {sched.backup_password !== '' ? (
          <Field label="当前登录密码" hint="改备份密码需要再确认一次。">
            <input className="input-field max-w-md" type="password" autoComplete="current-password" value={schedLogin} onChange={e => setSchedLogin(e.target.value)} />
          </Field>
        ) : null}
        <button className="btn-primary" disabled={schedBusy}>{schedBusy ? '保存中…' : '保存'}</button>
      </form>

      <div className="card p-5 space-y-4">
        <div>
          <div className="text-[15px] font-medium">恢复 / 迁到新机器</div>
          <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
            只换数据，不换程序。会覆盖本机全部面板数据，且无法撤销。恢复后用备份里的管理员账号登录，新装时打印的密码作废。
          </p>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          {steps.map(s => (
            <div key={s.n} className="px-3 py-2.5 flex gap-2.5" style={{ background: 'var(--color-fill)', borderRadius: 2 }}>
              <div className="text-[12px] font-medium tabular-nums w-4 shrink-0 pt-px">{s.n}</div>
              <div>
                <div className="text-[13px] font-medium">{s.t}</div>
                <div className="text-[12px] text-ink-mut mt-0.5 leading-relaxed">{s.d}</div>
              </div>
            </div>
          ))}
        </div>

        <label
          className={`dropzone${over ? ' is-over' : ''}`}
          onDragOver={e => { e.preventDefault(); if (!over) setOver(true) }}
          onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget)) setOver(false) }}
          onDrop={e => {
            e.preventDefault()
            const f = e.dataTransfer.files && e.dataTransfer.files[0]
            if (f) pick(f)
            else setOver(false)
          }}
        >
          <input
            type="file"
            className="sr-only"
            accept=".lkbak,.lkb1,.gz,.json,application/gzip,application/json,application/octet-stream"
            onChange={e => pick(e.target.files && e.target.files[0])}
          />
          <Icon name="upload" size={18} className="mx-auto mb-2 text-ink-mut" />
          <div className="text-[13px] font-medium">{file ? file.name : '选择备份文件'}</div>
          <div className="text-[12px] text-ink-mut mt-1">
            {file ? fmtBytes(file.size) : '.lkbak / .lkb1，可点此或拖到此处'}
          </div>
        </label>
        {file && (
          <button type="button" className="btn-ghost" onClick={() => pick(null)}>换一个文件</button>
        )}

        {reading ? (
          <div className="text-[13px] text-ink-mut">正在读取备份…</div>
        ) : previewErr ? (
          <div className="space-y-3">
            <div className="notice" style={{ color: 'var(--color-danger)' }}>{previewErr}</div>
            <Field label="备份文件密码" hint="加密备份（.lkb1）需要填写。">
              <input className="input-field" type="password" autoComplete="off" value={filePass} onChange={e => setFilePass(e.target.value)} />
            </Field>
            <button type="button" className="btn-primary" disabled={!filePass} onClick={retryPreview}>用密码打开</button>
          </div>
        ) : preview ? (
          <div className="px-3 py-2.5 space-y-1.5" style={{ background: 'var(--color-fill)', borderRadius: 2 }}>
            <div className="text-[12px] text-ink-mut">当前　{backupLine(live)}</div>
            <div className="text-[13px] font-medium">备份　{backupLine(preview)}</div>
            <div className="text-[12px] text-ink-mut">
              {preview.created_at ? fmtDate(preview.created_at) : '时间未知'}
              {preview.app_version ? ` · 来自 ${preview.app_version}` : ''}
              {preview.has_cf_token ? ' · 含 Cloudflare Token' : ''}
            </div>
          </div>
        ) : null}

        {preview && (
          <div className="space-y-3">
            <Field label="当前管理员密码" hint="确认是你本人。恢复后要改用备份里的密码登录。">
              <input className="input-field" type="password" autoComplete="current-password" value={password} onChange={e => setPassword(e.target.value)} />
            </Field>
            <label className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
              <input type="checkbox" className="mt-1" checked={ack} onChange={e => setAck(e.target.checked)} />
              <span>覆盖本机现有用户、节点、证书和设置，且无法撤销。</span>
            </label>
            <button
              type="button"
              className="btn-danger"
              disabled={restoring || !password || !ack}
              onClick={restore}
            >
              {restoring ? '恢复中…' : '恢复备份'}
            </button>
          </div>
        )}
      </div>
    </div>
  )
}

function PanelUpgradeCard() {
  const toast = useToast()
  const { version: ctxVersion } = useUser() || {}
  const [info, setInfo] = useState(null)
  const [checkedAt, setCheckedAt] = useState(null)
  const [loadErr, setLoadErr] = useState('')
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const [waiting, setWaiting] = useState(false)
  const waitRef = useRef(0)

  useEffect(() => () => window.clearTimeout(waitRef.current), [])

  const load = () => {
    setLoadErr('')
    return api.get('/panel/upgrade').then(d => { setInfo(d); setCheckedAt(new Date()) })
      .catch(e => { setLoadErr(e.message || '检查失败'); toast(e.message, 'error', { onRetry: load }) })
  }

  useEffect(() => { load() }, [])

  const watchRestart = (beforeVer, beforeStarted, mode) => {
    setWaiting(true)
    const started = Date.now()
    const limit = mode === 'docker' ? 360000 : 180000
    const failHint = mode === 'docker'
      ? '还没看到面板回来。到宿主机看 /opt/liking-docker/upgrade.log'
      : '还没看到面板回来。到面板机看 liking-upgrade 的输出'
    const tick = async () => {
      if (Date.now() - started > limit) {
        setWaiting(false)
        toast(failHint, 'error')
        return
      }
      try {
        const res = await fetch('/healthz', { cache: 'no-store' })
        if (!res.ok) throw new Error('down')
        const d = await res.json()
        const verChanged = d.version && beforeVer && d.version !== beforeVer
        const bootChanged = d.started && beforeStarted && d.started !== beforeStarted
        if (verChanged || bootChanged) {
          toast(verChanged ? `已升到 ${d.version}` : '面板已重新启动')
          window.setTimeout(() => window.location.reload(), 600)
          return
        }
      } catch { /* 面板正在重启 */ }
      waitRef.current = window.setTimeout(tick, 2000)
    }
    waitRef.current = window.setTimeout(tick, 2000)
  }

  const run = async (e) => {
    e.preventDefault()
    if (!pw.trim()) { toast('请填写当前密码', 'error'); return }
    setBusy(true)
    const beforeVer = info?.version || ''
    const beforeStarted = info?.started || 0
    const mode = info?.mode || ''
    try {
      await api.post('/panel/upgrade', { password: pw })
      setPw('')
      toast(mode === 'docker' ? '已开始升级。构建镜像要几分钟，完成后自动刷新' : '已开始升级。面板会断开几十秒，完成后自动刷新')
      watchRestart(beforeVer, beforeStarted, mode)
    } catch (err) {
      const dropped = err.message === '网络错误' || err.status === 502 || err.status === 503 || err.status === 504
      if (dropped) {
        toast('连接中断，正在等面板回来')
        watchRestart(beforeVer, beforeStarted, mode)
      } else {
        toast(err.message, 'error')
      }
    } finally { setBusy(false) }
  }

  const latest = info?.latest
  const can = info?.script && !waiting
  let status = loadErr ? `检查失败：${loadErr}` : '正在检查最新版本…'
  if (info?.latest_error) status = `检查失败：${info.latest_error}`
  else if (latest && info?.update) status = `可升到 ${latest}`
  else if (latest) status = `已是最新 ${latest}`
  else if (info && !latest) status = '未取得最新版本信息，请重新检查'

  return (
    <form onSubmit={run} className="card p-5 max-w-3xl space-y-4 mb-5">
      <div>
        <div className="text-[15px] font-medium">升级面板</div>
        <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
          {info?.mode === 'docker'
            ? '下载 GitHub 上的发布版，重新构建镜像并替换这个容器。数据库留在宿主机目录。页面会断开几分钟。其它实例不会自动升，到实例页点「升级全部」。'
            : '下载 GitHub 上的发布版并重启本机面板。同机 Agent 会一起重启。其它实例不会自动升，到实例页点「升级全部」。页面会断开几十秒。'}
        </p>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <Field label="当前版本">
          <input className="input-field font-mono" value={info?.version || ctxVersion || '读取中…'} readOnly />
        </Field>
        <Field label="最新版本">
          <input className="input-field font-mono" value={status} readOnly />
        </Field>
      </div>
      {info && !info.script ? (
        <p className="text-[12px] text-[var(--color-danger)]">
          {info.mode === 'container'
            ? '容器还没挂载 /var/run/docker.sock 和 /opt/liking-docker，不能在页面里升级。在宿主机执行 install.sh docker 可以装好并挂上。'
            : '这台机器没有 liking-upgrade，不能在页面里升级。'}
        </p>
      ) : null}
      <Field label="当前登录密码">
        <input className="input-field" type="password" autoComplete="current-password" value={pw} onChange={e => setPw(e.target.value)} disabled={!can} />
      </Field>
      <div className="flex flex-wrap gap-2">
        <button className="btn-primary" disabled={busy || !can}>{busy || waiting ? '升级中…' : (info?.update ? `升级到 ${latest}` : (latest ? '重新安装当前版本' : '升级到最新'))}</button>
        <button type="button" className="btn-ghost" disabled={busy || waiting} onClick={load}>重新检查</button>
        {checkedAt ? <span className="text-[12px] text-ink-mut self-center">上次检查 {checkedAt.toLocaleTimeString()}</span> : null}
      </div>
    </form>
  )
}

const settingTabs = [
  { id: 'panel', label: '面板' },
  { id: 'upgrade', label: '升级' },
  { id: 'certs', label: '证书' },
  { id: 'backup', label: '备份' },
  { id: 'telegram', label: 'Telegram' },
  { id: 'security', label: '安全' },
  { id: 'account', label: '账号' },
  { id: 'audit', label: '审计' },
]

const TZ_OPTIONS = ['Asia/Shanghai', 'Asia/Hong_Kong', 'Asia/Tokyo', 'Asia/Singapore', 'UTC', 'Europe/London', 'America/New_York']

export default function Settings({ accountOnly = false }) {
  const toast = useToast()
  const dialog = useDialog()
  const { refreshUser, version } = useUser()
  const [statusInfo, setStatusInfo] = useState(null)
  const [panelSaved, setPanelSaved] = useState(null)
  const [searchParams, setSearchParams] = useSearchParams()
  const requested = searchParams.get('tab')
  const tab = accountOnly ? 'account' : (settingTabs.some(t => t.id === requested) ? requested : 'panel')
  const [f, setF] = useState({
    panel_name: '', panel_url: '', acme_email: '', cf_api_token: '',
    announce: '', admin_cidrs: '', timezone: 'Asia/Shanghai', panel_tls_cert_id: '',
    probe_auto_enabled: false, probe_interval_min: '5', kids_sub_url: '', wg_direct_enabled: false,
    tailscale_enabled: false, headscale_url: '', headscale_api_key: '', ts_device_limit: '3',
  })
  const [kidsInfo, setKidsInfo] = useState({ set: false, host: '', sync: null })
  const [kidsClear, setKidsClear] = useState(false)
  const [hsInfo, setHsInfo] = useState({ keySet: false, status: null })
  const [hsKeyClear, setHsKeyClear] = useState(false)
  const [hsCheck, setHsCheck] = useState(null)
  const [hsBusy, setHsBusy] = useState(false)
  const [tokenSet, setTokenSet] = useState(false)
  const [tlsActive, setTlsActive] = useState(false)
  const [busy, setBusy] = useState(false)
  const [certs, setCerts] = useState([])
  const [issue, setIssue] = useState(emptyIssue)
  const [formOpen, setFormOpen] = useState(false)
  const [issueBusy, setIssueBusy] = useState(false)
  const [renewing, setRenewing] = useState(0)

  const loadSettings = () => api.get('/settings').then(d => {
    setF({
      panel_name: d.panel_name || '',
      panel_url: d.panel_url || '',
      acme_email: d.acme_email || '',
      cf_api_token: '',
      announce: d.announce || '',
      admin_cidrs: d.admin_cidrs || '',
      timezone: d.timezone || 'Asia/Shanghai',
      panel_tls_cert_id: d.panel_tls_cert_id || '',
      probe_auto_enabled: !!d.probe_auto_enabled,
      probe_interval_min: String(Math.min(60, Math.max(1, Math.round(Number(d.probe_interval_min) || 5)))),
      wg_direct_enabled: !!d.wg_direct_enabled,
      kids_sub_url: '',
      tailscale_enabled: !!d.tailscale_enabled,
      headscale_url: d.headscale_url || '',
      headscale_api_key: '',
      ts_device_limit: String(Math.min(20, Math.max(1, Math.round(Number(d.ts_device_limit) || 3)))),
    })
    setHsInfo({ keySet: !!d.headscale_api_key_set, status: d.ts_status || null })
    setHsKeyClear(false)
    setHsCheck(null)
    setKidsInfo({ set: !!d.kids_sub_url_set, host: d.kids_sub_host || '', sync: d.kids_sync || null })
    setKidsClear(false)
    setTokenSet(!!d.cf_api_token_set)
    setTlsActive(!!d.tls_active)
    setStatusInfo(prev => ({ ...prev, telegram: !!d.tg_enabled, backupHour: d.backup_hour, backupKeep: d.backup_keep }))
    setPanelSaved({ panel_name: d.panel_name || '', panel_url: d.panel_url || '', announce: d.announce || '', timezone: d.timezone || 'Asia/Shanghai', panel_tls_cert_id: d.panel_tls_cert_id || '', probe_auto_enabled: !!d.probe_auto_enabled, probe_interval_min: String(Math.min(60, Math.max(1, Math.round(Number(d.probe_interval_min) || 5)))), wg_direct_enabled: !!d.wg_direct_enabled, tailscale_enabled: !!d.tailscale_enabled, headscale_url: d.headscale_url || '', ts_device_limit: String(Math.min(20, Math.max(1, Math.round(Number(d.ts_device_limit) || 3)))) })
  }).catch(e => toast(e.message, 'error'))

  const loadCerts = () => api.get('/certs').then(d => setCerts(d.certs || [])).catch(e => toast(e.message, 'error'))

  useEffect(() => {
    if (accountOnly) return
    loadSettings()
    loadCerts()
  }, [accountOnly])

  const panelDirty = (panelSaved ? ['panel_name','panel_url','announce','timezone','panel_tls_cert_id','probe_auto_enabled','probe_interval_min','wg_direct_enabled','tailscale_enabled','headscale_url','ts_device_limit'].some(k => String(f[k] ?? '') !== String(panelSaved[k] ?? '')) : false)
    || String(f.kids_sub_url || '').trim() !== '' || kidsClear
    || String(f.headscale_api_key || '').trim() !== '' || hsKeyClear
  const goTab = async (id) => {
    if (tab === 'panel' && panelDirty && id !== 'panel') {
      if (!(await dialog.confirm({ title: '未保存的修改', message: '面板设置有未保存的修改，离开将丢失。确定离开？', okText: '离开' }))) return
    }
    setSearchParams(id === 'panel' ? {} : { tab: id }, { replace: true })
  }
  useEffect(() => {
    if (accountOnly) return
    api.get('/backup/summary').then(d => setStatusInfo(prev => ({ ...prev, backup: d }))).catch(() => {})
  }, [accountOnly])
  const certDays = certDaysLeft(certs)

  const savePanel = async (e) => {
    e.preventDefault()
    setBusy(true)
    try {
      const payload = {
        panel_name: f.panel_name,
        panel_url: f.panel_url,
        announce: f.announce,
        timezone: f.timezone,
        panel_tls_cert_id: f.panel_tls_cert_id,
        probe_auto_enabled: !!f.probe_auto_enabled,
        probe_interval_min: Math.min(60, Math.max(1, Math.round(Number(f.probe_interval_min) || 5))),
        wg_direct_enabled: !!f.wg_direct_enabled,
        tailscale_enabled: !!f.tailscale_enabled,
        headscale_url: String(f.headscale_url || '').trim(),
        ts_device_limit: Math.min(20, Math.max(1, Math.round(Number(f.ts_device_limit) || 3))),
      }
      if (hsKeyClear) payload.headscale_api_key_clear = true
      else if (String(f.headscale_api_key || '').trim() !== '') payload.headscale_api_key = String(f.headscale_api_key).trim()
      if (kidsClear) payload.kids_sub_url_clear = true
      else if (String(f.kids_sub_url || '').trim() !== '') payload.kids_sub_url = String(f.kids_sub_url).trim()
      const data = await api.put('/settings', payload)
      const needTLS = !!f.panel_tls_cert_id && !data?.tls_active
      toast(needTLS ? '已保存。选择证书后请重启 liking-server 才会启用 HTTPS' : '已保存')
      refreshUser()
      loadSettings()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const saveSecurity = async (e) => {
    e.preventDefault()
    setBusy(true)
    try {
      await api.put('/settings', { admin_cidrs: f.admin_cidrs })
      toast('已保存')
      loadSettings()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const saveCF = async (e) => {
    e.preventDefault()
    setBusy(true)
    try {
      const body = { acme_email: f.acme_email }
      if (f.cf_api_token.trim()) body.cf_api_token = f.cf_api_token.trim()
      await api.put('/settings', body)
      toast('已保存')
      setF(x => ({ ...x, cf_api_token: '' }))
      loadSettings()
    } catch (e) { toast(e.message, 'error') }
    finally { setBusy(false) }
  }

  const openIssue = () => {
    setIssue(emptyIssue)
    setFormOpen(true)
  }

  const submitIssue = async (e) => {
    e.preventDefault()
    setIssueBusy(true)
    try {
      if (issue.channel === 'acme-cf') {
        await api.post('/certs/acme', { name: issue.name, domains: issue.domains })
        toast('已签发')
      } else if (issue.channel === 'selfsigned') {
        await api.post('/certs/selfsign', { name: issue.name, domains: issue.domains })
        toast('已生成')
      } else {
        await api.post('/certs', { name: issue.name, domains: issue.domains, cert_pem: issue.cert_pem, key_pem: issue.key_pem })
        toast('已保存')
      }
      setFormOpen(false)
      setIssue(emptyIssue)
      loadCerts()
    } catch (err) { toast(err.message, 'error') }
    finally { setIssueBusy(false) }
  }

  const del = async (id) => {
    if (!(await dialog.confirm({ title: '删除证书', message: '使用此证书的 TLS 入站将无法握手。', danger: true }))) return
    try { await api.del(`/certs/${id}`); loadCerts() }
    catch (e) { toast(e.message, 'error') }
  }

  const renew = async (id) => {
    setRenewing(id)
    try {
      await api.post(`/certs/${id}/renew`)
      toast('已续期')
      loadCerts()
    } catch (e) { toast(e.message, 'error') }
    finally { setRenewing(0) }
  }

  const issueHint = issue.channel === 'acme-cf'
    ? (issueBusy ? '正在向 Let\'s Encrypt 申请，大约 1–2 分钟…' : '申请')
    : (issueBusy ? '保存中…' : '保存')

  if (!accountOnly && (requested === 'rules' || requested === 'subscribe')) {
    return <Navigate to="/subscribe" replace />
  }

  return (
    <div>
      <PageHead title="设置" desc="管理面板的全局配置与安全设置" />
      {!accountOnly && (
        <div className="settings-status">
          <div className="card status-card"><div className="status-card-k">当前版本</div><div className="status-card-v font-mono">{version ? `v${version}` : '读取中…'}</div></div>
          <button type="button" className="card status-card text-left" onClick={() => goTab('certs')}><div className="status-card-k">证书到期</div><div className="status-card-v">{certs.length === 0 ? '暂无证书' : certDays == null ? '暂无到期时间' : <Badge tone={certDays <= 7 ? 'danger' : certDays <= 30 ? 'warn' : 'ok'} dot>剩余 {certDays} 天</Badge>}</div></button>
          <button type="button" className="card status-card text-left" onClick={() => goTab('backup')}><div className="status-card-k">定时备份</div><div className="status-card-v">{statusInfo == null ? '读取中…' : statusInfo.backupHour === 'off' ? '未开启' : `每天 ${statusInfo.backupHour || '3'} 点 · 保留 ${statusInfo.backupKeep || 7} 份`}</div></button>
          <button type="button" className="card status-card text-left" onClick={() => goTab('telegram')}><div className="status-card-k">Telegram 通知</div><div className="status-card-v"><span className={`health-dot ${statusInfo?.telegram ? 'is-ok' : 'is-mute'}`} />{statusInfo == null ? '读取中…' : statusInfo.telegram ? '已启用' : '未启用'}</div></button>
        </div>
      )}
      <div className={accountOnly ? '' : 'settings-layout'}>
      {!accountOnly && (
        <nav className="settings-nav" aria-label="设置分类">
          {settingTabs.map(t => (
            <button key={t.id} type="button" className={tab === t.id ? 'is-on' : ''} aria-current={tab === t.id ? 'page' : undefined} onClick={() => goTab(t.id)}>{t.label}</button>
          ))}
        </nav>
      )}
      <div className="min-w-0">

      {tab === 'upgrade' && <PanelUpgradeCard />}

      {tab === 'panel' && (
      <form onSubmit={savePanel} className="card p-5 settings-form space-y-4">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="面板名称">
            <input className="input-field" value={f.panel_name} onChange={e => setF({ ...f, panel_name: e.target.value })} />
          </Field>
          <Field label="面板 URL" hint="安装命令与订阅用。留空则按当前访问地址自动生成。">
            <input className="input-field" value={f.panel_url} onChange={e => setF({ ...f, panel_url: e.target.value })} placeholder="https://panel.example.com" />
          </Field>
          <Field label="时区" hint="流量按日、定时备份按此时区。默认 Asia/Shanghai。">
            <select className="input-field" value={TZ_OPTIONS.includes(f.timezone) ? f.timezone : f.timezone} onChange={e => setF({ ...f, timezone: e.target.value })}>
              {!TZ_OPTIONS.includes(f.timezone) && f.timezone ? <option value={f.timezone}>{f.timezone}</option> : null}
              {TZ_OPTIONS.map(z => <option key={z} value={z}>{z}</option>)}
            </select>
          </Field>
          <Field label="面板 HTTPS 证书" hint={tlsActive ? '当前已启用 HTTPS。改证书后需重启 liking-server。' : '选好后重启 liking-server 才会启用 HTTPS / WSS。'}>
            <select className="input-field" value={f.panel_tls_cert_id} onChange={e => setF({ ...f, panel_tls_cert_id: e.target.value })}>
              <option value="">不启用（明文 HTTP）</option>
              {certs.map(c => (
                <option key={c.id} value={String(c.id)}>{c.name} · {c.domains || '无域名'}</option>
              ))}
            </select>
          </Field>
        </div>
        <Field label="公告" hint="登录后所有账号可见。手机在内容区显示。留空则不显示。">
          <textarea className="input-field min-h-[88px]" value={f.announce} onChange={e => setF({ ...f, announce: e.target.value })} placeholder="维护通知、套餐说明…" />
        </Field>
        <div className="space-y-3">
          <label className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
            <input type="checkbox" className="mt-1" checked={!!f.probe_auto_enabled} onChange={e => setF({ ...f, probe_auto_enabled: e.target.checked })} />
            <span>
              自动探测
              <span className="block text-[12px] text-ink-mut mt-0.5">开启后每 {Math.min(60, Math.max(1, Math.round(Number(f.probe_interval_min) || 5)))} 分钟自动检测中转链与节点，状态自动更新。</span>
              <span className="block text-[12px] text-ink-mut mt-0.5">WireGuard 节点仍为手动检测，不在自动探测范围内；纯 UDP 节点（如 Hysteria2）无法用 TCP 测活，自动探测会跳过、不记失败。</span>
            </span>
          </label>
          {f.probe_auto_enabled ? (
            <Field label="探测间隔（分钟）" hint="1–60 分钟，保存后生效。">
              <input className="input-field" type="number" min={1} max={60} step={1} value={f.probe_interval_min}
                onChange={e => setF({ ...f, probe_interval_min: e.target.value })}
                onBlur={e => setF({ ...f, probe_interval_min: String(Math.min(60, Math.max(1, Math.round(Number(e.target.value) || 5)))) })} />
            </Field>
          ) : (
            <p className="text-[12px] text-ink-mut leading-relaxed">关闭后中转与节点状态只靠手动检测更新。</p>
          )}
          <label className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
            <input type="checkbox" className="mt-1" checked={!!f.wg_direct_enabled} onChange={e => setF({ ...f, wg_direct_enabled: e.target.checked })} />
            <span>
              WireGuard 单机直出
              <span className="block text-[12px] text-ink-mut mt-0.5">开启后才能新建 WireGuard 节点：节点建在哪台实例，用户就直连哪台，流量从这台机器直接出网。关闭只拦新建，不影响已有节点和订阅。</span>
            </span>
          </label>
          <label className="flex items-start gap-2.5 text-[13px] leading-relaxed cursor-pointer">
            <input type="checkbox" className="mt-1" checked={!!f.tailscale_enabled} onChange={e => setF({ ...f, tailscale_enabled: e.target.checked })} />
            <span>
              Tailscale 出口节点
              <span className="block text-[12px] text-ink-mut mt-0.5">开启后才能新建 Tailscale 节点（实例当出口，用户用官方 Tailscale App 连接）。关闭只拦新建，不影响已注册设备。需要先在下方配好 Headscale 控制端。</span>
            </span>
          </label>
        </div>
        <div className="border-t border-line pt-4 space-y-4">
          <div>
            <div className="text-[13px] font-semibold text-ink">Headscale 控制端</div>
            <p className="text-[12px] text-ink-mut mt-0.5 leading-relaxed">Tailscale 节点靠自建 Headscale 管理用户与设备。Headscale 与面板同机部署，用独立子域名 + HTTPS（不要走 Cloudflare 代理）；出口机不能和它同机。API Key 在 Headscale 上用 <span className="font-mono">headscale apikeys create</span> 生成，有效期 90 天，到期前换新。</p>
          </div>
          <Field label="Headscale 地址" hint="用户设备也要连这个地址，必须是公网可达的 HTTPS 地址，例如 https://hs.example.com。">
            <input className="input-field font-mono" type="text" autoComplete="off" value={f.headscale_url}
              onChange={e => setF({ ...f, headscale_url: e.target.value })} placeholder="https://hs.example.com" />
          </Field>
          <Field
            label="Headscale API Key"
            hint={hsKeyClear ? '保存后清除，Tailscale 同步随之停用。' : hsInfo.keySet ? '已配置。留空则不改；填新值保存后替换。' : '在 Headscale 机器上生成后填入，只存面板设置，页面不回显。'}
          >
            <div className="flex items-center gap-2">
              <input
                className="input-field font-mono"
                type="password"
                autoComplete="off"
                disabled={hsKeyClear}
                value={f.headscale_api_key}
                onChange={e => setF({ ...f, headscale_api_key: e.target.value })}
                placeholder={hsInfo.keySet ? '••••••••（已配置，填新值替换）' : 'hskey-api-…'}
              />
              {hsInfo.keySet ? (
                <button type="button" className="btn-ghost h-10 shrink-0" onClick={() => setHsKeyClear(v => !v)}>
                  {hsKeyClear ? '撤销清除' : '清除'}
                </button>
              ) : null}
            </div>
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="每用户设备上限" hint="1–20 台。超额的新设备会被断开，最早注册的优先保留。">
              <input className="input-field" type="number" min={1} max={20} step={1} value={f.ts_device_limit}
                onChange={e => setF({ ...f, ts_device_limit: e.target.value })}
                onBlur={e => setF({ ...f, ts_device_limit: String(Math.min(20, Math.max(1, Math.round(Number(e.target.value) || 3)))) })} />
            </Field>
            <Field label="同步状态" hint="面板每分钟与 Headscale 同步一次设备与出口状态。">
              <div className="flex items-center gap-2 h-10">
                <span className="text-[13px] text-ink-soft">
                  {hsInfo.status
                    ? hsInfo.status.ok
                      ? `正常 · ${hsInfo.status.nodes || 0} 台设备 / ${hsInfo.status.users || 0} 个用户${hsInfo.status.api_key_exp ? ` · Key 到期 ${new Date(hsInfo.status.api_key_exp * 1000).toLocaleDateString()}` : ''}`
                      : `异常：${hsInfo.status.error || '未知'}`
                    : '尚未同步'}
                </span>
                <button type="button" className="btn-ghost h-9 shrink-0" disabled={hsBusy || panelDirty} title={panelDirty ? '先保存再自检' : ''} onClick={async () => {
                  setHsBusy(true)
                  try {
                    const d = await api.post('/settings/headscale/check', {})
                    setHsCheck(d)
                    setHsInfo(prev => ({ ...prev, status: { ok: true, nodes: d.nodes, users: d.users, api_key_exp: d.api_key_exp || 0 } }))
                  } catch (e) { setHsCheck({ ok: false, error: e.message }) }
                  finally { setHsBusy(false) }
                }}>{hsBusy ? '自检中…' : '连通性自检'}</button>
              </div>
              {hsCheck ? <p className={`text-[12px] mt-1 ${hsCheck.ok ? 'text-emerald-600' : 'text-red-500'}`}>{hsCheck.ok ? `连通正常：${hsCheck.users} 个用户、${hsCheck.nodes} 台设备${hsCheck.api_key_exp ? `，当前 Key 到期 ${new Date(hsCheck.api_key_exp * 1000).toLocaleDateString()}` : ''}。` : `自检失败：${hsCheck.error || ''}`}</p> : null}
            </Field>
          </div>
        </div>
        <Field
          label="kids 订阅 URL（管理员自用）"
          hint={kidsClear
            ? '保存后清除，kids 外部节点池随之停用。'
            : kidsInfo.set
              ? `已配置（${kidsInfo.host}）。${kidsInfo.sync?.ok ? `上次同步成功，共 ${kidsInfo.sync.count || 0} 个节点。` : kidsInfo.sync?.error ? `同步异常：${kidsInfo.sync.error}` : ''}留空则不改；填新 URL 保存后立即同步一次。`
              : '填 kids 面板的订阅链接（通用 URI 格式），管理员自用页的节点池里就会多一个 kids 外部来源。kids 独立运行，这里只拉它的订阅。'}
        >
          <div className="flex items-center gap-2">
            <input
              className="input-field font-mono"
              type="text"
              autoComplete="off"
              disabled={kidsClear}
              value={f.kids_sub_url}
              onChange={e => setF({ ...f, kids_sub_url: e.target.value })}
              placeholder={kidsInfo.set ? '••••••••（已配置，填新值替换）' : 'https://kids.example.com/api/v1/sub/…'}
            />
            {kidsInfo.set ? (
              <button type="button" className="btn-ghost h-10 shrink-0" onClick={() => setKidsClear(v => !v)}>
                {kidsClear ? '撤销清除' : '清除'}
              </button>
            ) : null}
          </div>
        </Field>
        <div className="flex items-center gap-3">
          <button className="btn-primary" disabled={busy || !panelDirty}>{busy ? '保存中…' : '保存'}</button>
          {panelDirty ? <span className="text-[12px] text-ink-mut">有未保存的修改</span> : null}
        </div>
      </form>
      )}

      {tab === 'certs' && (
      <>
      <form onSubmit={saveCF} className="card p-5 settings-form space-y-4">
        <div className="text-[15px] font-medium">Cloudflare / Let&apos;s Encrypt</div>
        <p className="text-[12px] text-ink-mut leading-relaxed">
          Token 权限：Zone · Zone · Read，Zone · DNS · Edit。同一 Token 也用来在实例页拉取已托管域名。域名不必指向本面板，也不用开放 80 端口。
        </p>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="ACME 邮箱">
            <input className="input-field" type="email" autoComplete="off" value={f.acme_email} onChange={e => setF({ ...f, acme_email: e.target.value })} placeholder="you@example.com" />
          </Field>
          <Field label="Cloudflare API Token" hint={tokenSet ? '已保存。留空则不改。' : '在 Cloudflare 控制台创建自定义 Token。'}>
            <input className="input-field font-mono" type="password" autoComplete="new-password" value={f.cf_api_token} onChange={e => setF({ ...f, cf_api_token: e.target.value })} placeholder={tokenSet ? '••••••••' : ''} />
          </Field>
        </div>
        <button className="btn-primary" disabled={busy}>{busy ? '保存中…' : '保存'}</button>
      </form>

      <div className="card overflow-hidden settings-form mt-5">
        <div className="px-5 py-4 flex items-start justify-between gap-3">
          <div>
            <div className="text-[15px] font-medium">证书</div>
            <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">Let&apos;s Encrypt 到期前约 30 天自动续期。自签和上传的不会自动续。</p>
          </div>
          <button type="button" className="btn-primary shrink-0" onClick={openIssue}>
            <Icon name="plus" size={15} /> 签发证书
          </button>
        </div>
        {certs.length === 0 ? (
          <Empty title="暂无证书" hint="用 Cloudflare 申请、自签，或上传 PEM。" action={
            <button type="button" className="btn-primary" onClick={openIssue}><Icon name="plus" size={15} /> 签发证书</button>
          } />
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead><tr><th>名称</th><th>来源</th><th>域名</th><th>到期</th><th></th></tr></thead>
              <tbody>
                {certs.map(c => (
                  <tr key={c.id}>
                    <td className="font-medium">
                      <div>{c.name}</div>
                      {c.last_error ? <div className="text-[12px] text-[var(--color-danger)] mt-0.5 leading-snug">{c.last_error}</div> : null}
                    </td>
                    <td><Badge tone={c.source === 'acme-cf' ? 'ok' : 'muted'}>{sourceLabel(c.source)}</Badge></td>
                    <td className="copy-text max-w-[16rem]">{c.domains || '暂无域名'}</td>
                    <td><Badge tone={certExpiryTone(c.expires_at)}>{certExpiryText(c.expires_at)}</Badge></td>
                    <td className="whitespace-nowrap">
                      <div className="icon-row">
                        <MoreMenu iconOnly items={[
                          c.source === 'acme-cf' ? {
                            label: renewing === c.id ? '续期中…' : '续期',
                            disabled: renewing === c.id,
                            onSelect: () => renew(c.id),
                          } : null,
                          { label: '删除', danger: true, onSelect: () => del(c.id) },
                        ]} />
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="mt-5 text-[13px] text-ink-mut max-w-3xl leading-relaxed">
        第一次下发对应线路时，节点会自行从 GitHub 安装内核到 PATH：Xray（默认）、sing-box（AnyTLS，≥ 1.12）、mita（Mieru）。Agent 只在有对应入站时才拉起该内核。访问不了 GitHub 时可在节点设置环境变量 LIKING_GITHUB_PROXY。
      </div>
      </>
      )}

      {tab === 'backup' && <BackupPanel />}

      {tab === 'telegram' && <TelegramCard />}

      {tab === 'security' && (
      <form onSubmit={saveSecurity} className="card p-5 settings-form space-y-4">
        <div>
          <div className="text-[15px] font-medium">管理员 IP 白名单</div>
          <p className="text-[12px] text-ink-mut mt-1 leading-relaxed">
            逗号或换行分隔 CIDR / IP。留空不限制。写上之后，不在名单里的地址不能登录管理员，也不能调管理接口。先把自己的 IP 写进去。
          </p>
        </div>
        <Field label="CIDR">
          <textarea className="input-field font-mono text-[12px] min-h-[88px]" value={f.admin_cidrs} onChange={e => setF({ ...f, admin_cidrs: e.target.value })} placeholder="127.0.0.1&#10;10.0.0.0/8" />
        </Field>
        <button className="btn-primary" disabled={busy}>{busy ? '保存中…' : '保存'}</button>
      </form>
      )}

      {tab === 'account' && <AccountForm />}

      {tab === 'audit' && <AuditPanel />}
      </div>
      </div>

      <Modal open={formOpen} title="签发证书" onClose={() => !issueBusy && setFormOpen(false)} size="lg" footer={
        <>
          <button type="button" className="btn-ghost" disabled={issueBusy} onClick={() => setFormOpen(false)}>取消</button>
          <button type="submit" form="cert-issue-form" className="btn-primary" disabled={issueBusy}>{issueHint}</button>
        </>
      }>
        <form id="cert-issue-form" onSubmit={submitIssue} className="space-y-3">
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
            {channels.map(ch => (
              <button
                key={ch.id}
                type="button"
                onClick={() => setIssue({ ...issue, channel: ch.id })}
                className={`node-pick ${issue.channel === ch.id ? 'is-on' : ''}`}
              >
                <div className="text-[13px] font-medium">{ch.title}</div>
                <div className="text-[12px] text-ink-mut mt-1 leading-relaxed">{ch.desc}</div>
              </button>
            ))}
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Field label="名称" hint="可留空，默认用第一个域名">
              <input className="input-field" placeholder="example.com" value={issue.name} onChange={e => setIssue({ ...issue, name: e.target.value })} autoFocus />
            </Field>
            <Field label="域名" hint={issue.channel === 'acme-cf' ? '逗号分隔，可写 *.example.com' : '可选，逗号分隔'}>
              <input className="input-field" placeholder="example.com, *.example.com" value={issue.domains} onChange={e => setIssue({ ...issue, domains: e.target.value })} required={issue.channel !== 'upload'} />
            </Field>
          </div>
          {issue.channel === 'acme-cf' && (
            <p className="text-[12px] text-ink-mut leading-relaxed">使用上方已保存的 Token 和邮箱。申请期间会在 Cloudflare 写入 TXT 记录，完成后自动删掉。</p>
          )}
          {issue.channel === 'selfsigned' && (
            <p className="text-[12px] text-ink-mut leading-relaxed">系统不信任自签证书。客户端需要开启跳过证书校验，否则 TLS 握手会失败。</p>
          )}
          {issue.channel === 'upload' && (
            <>
              <Field label="证书 PEM"><textarea className="input-field font-mono text-[12px]" placeholder="-----BEGIN CERTIFICATE-----" value={issue.cert_pem} onChange={e => setIssue({ ...issue, cert_pem: e.target.value })} required /></Field>
              <Field label="私钥 PEM"><textarea className="input-field font-mono text-[12px]" placeholder="-----BEGIN PRIVATE KEY-----" value={issue.key_pem} onChange={e => setIssue({ ...issue, key_pem: e.target.value })} required /></Field>
            </>
          )}
        </form>
      </Modal>
    </div>
  )
}
