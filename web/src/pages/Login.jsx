import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../lib/api'
import { useUser } from '../components/Layout'
import { FoxMark, Icon } from '../components/ui'

export default function Login() {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [totp, setTotp] = useState('')
  const [needTotp, setNeedTotp] = useState(false)
  const [show, setShow] = useState(false)
  const [remember, setRemember] = useState(() => {
    try { return localStorage.getItem('lk-remember') === '1' } catch { return false }
  })
  const [error, setError] = useState('')
  const [caps, setCaps] = useState(false)
  const [fails, setFails] = useState(0)
  const [showForgot, setShowForgot] = useState(false)
  const [loading, setLoading] = useState(false)
  const [panelName, setPanelName] = useState('liking')
  const [version, setVersion] = useState('')
  const navigate = useNavigate()
  const { user, applySession, refreshUser } = useUser()

  useEffect(() => {
    if (user) navigate(user.role === 'admin' ? '/' : '/my', { replace: true })
  }, [user, navigate])

  useEffect(() => {
    api.get('/branding').then(d => {
      if (d?.panel_name) {
        setPanelName(d.panel_name)
        document.title = d.panel_name === 'liking' ? '极狐漫客' : d.panel_name
      }
      if (d?.version) setVersion(d.version)
    }).catch(() => {})
  }, [])

  const submit = async (e) => {
    e.preventDefault()
    setError('')
    setLoading(true)
    try {
      const body = { username, password, remember }
      if (needTotp) body.totp = totp
      const data = await api.post('/login', body)
      try { localStorage.setItem('lk-remember', remember ? '1' : '0') } catch {}
      applySession(data)
      const fresh = await refreshUser()
      const role = fresh?.user?.role || data?.user?.role
      navigate(role === 'admin' ? '/' : '/my', { replace: true })
    } catch (err) {
      if (err.need_totp) {
        setNeedTotp(true)
        setError(err.message || '请填写两步验证码')
      } else {
        setFails(n => n + 1)
        setError(err.message || '登录失败')
      }
    } finally {
      setLoading(false)
    }
  }

  const brandName = panelName === 'liking' ? '极狐漫客' : panelName
  return (
    <div className="login-page">
      <aside className="login-brand" aria-hidden>
        <svg className="login-brand-net" viewBox="0 0 520 900" preserveAspectRatio="xMidYMax slice">
          <g stroke="rgba(255,255,255,.35)" strokeWidth="1">
            <path d="M-20 620 L90 540 L180 640 L300 560 L430 660 L540 580" fill="none" />
            <path d="M-20 760 L120 680 L240 780 L380 700 L540 800" fill="none" />
            <path d="M90 540 L120 680 M180 640 L240 780 M300 560 L380 700 M430 660 L380 700 M180 640 L120 680 M300 560 L240 780" fill="none" />
            <path d="M40 860 L200 800 L360 880 L540 820" fill="none" />
          </g>
          <g fill="rgba(255,255,255,.55)">
            <circle cx="90" cy="540" r="5" /><circle cx="180" cy="640" r="4" /><circle cx="300" cy="560" r="6" />
            <circle cx="430" cy="660" r="4" /><circle cx="120" cy="680" r="4" /><circle cx="240" cy="780" r="5" />
            <circle cx="380" cy="700" r="4" /><circle cx="200" cy="800" r="4" /><circle cx="360" cy="880" r="5" />
          </g>
        </svg>
        <div className="login-brand-inner">
          <FoxMark size={92} plain className="login-brand-fox" />
          <div className="login-brand-name">{brandName}</div>
          <div className="login-brand-sub">让节点管理更简单</div>
          <ul className="login-brand-feats">
            <li><span className="login-feat-check"><Icon name="check" size={15} /></span>实时流量监控</li>
            <li><span className="login-feat-check"><Icon name="check" size={15} /></span>多节点统一管理</li>
            <li><span className="login-feat-check"><Icon name="check" size={15} /></span>告警实时推送</li>
          </ul>
        </div>
      </aside>
      <main className="login-main">
        <div className="login-card-wrap">
          <div className="login-box">
            <div className="login-mobile-brand">
              <FoxMark size={40} />
              <span>{brandName}</span>
            </div>
            <h1 className="login-title">登录管理后台</h1>
            <p className="login-subtitle">欢迎回来，请使用管理员账号登录</p>
            {error && (
              <div role="alert" className="alert-row is-fault mb-4">{error}</div>
            )}
            <form onSubmit={submit} className="login-form">
              <label className="login-field">
                <Icon name="user" size={19} className="login-field-icon" />
                <input className="login-input" name="username" value={username} onChange={e => setUsername(e.target.value)} required autoFocus autoComplete="username" spellCheck={false} placeholder="用户名" aria-label="用户名" />
              </label>
              <label className="login-field">
                <Icon name="lock" size={19} className="login-field-icon" />
                <input className="login-input has-eye" name="password" type={show ? 'text' : 'password'} value={password}
                  onChange={e => setPassword(e.target.value)}
                  onKeyDown={e => setCaps(!!e.getModifierState?.('CapsLock'))}
                  onKeyUp={e => setCaps(!!e.getModifierState?.('CapsLock'))}
                  required autoComplete="current-password" placeholder="密码" aria-label="密码" />
                <button type="button" className="login-eye" onClick={() => setShow(v => !v)} aria-label={show ? '隐藏密码' : '显示密码'}>
                  <Icon name={show ? 'eye-off' : 'eye'} size={19} />
                </button>
              </label>
              {caps ? <div className="login-caps"><Icon name="warning" size={15} />大写锁定已开启</div> : null}
              {fails >= 2 ? <div className="login-fails">已连续失败 {fails} 次，请确认用户名与密码；继续失败可能被临时限制。</div> : null}
              {needTotp && (
                <label className="login-field">
                  <Icon name="shield" size={19} className="login-field-icon" />
                  <input className="login-input font-mono tracking-widest" name="one-time-code" value={totp} onChange={e => setTotp(e.target.value)} required autoFocus inputMode="numeric" autoComplete="one-time-code" spellCheck={false} placeholder="两步验证码" aria-label="两步验证码" />
                </label>
              )}
              <div className="login-row">
                <label className="login-remember">
                  <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)} />
                  记住我
                </label>
                <button type="button" className="login-forgot" onClick={() => setShowForgot(v => !v)}>忘记密码？</button>
              </div>
              {showForgot ? (
                <div className="notice text-[13px] leading-relaxed">
                  普通用户请联系管理员重置。管理员可在面板服务器上执行 <span className="font-mono">liking-upgrade reset-password</span> 重置管理员密码。
                </div>
              ) : null}
              <button className="login-submit" disabled={loading}>{loading ? '登录中…' : '登录'}</button>
            </form>
          </div>
          <div className="login-version">{version ? `v${version} · ` : ''}{brandName}</div>
        </div>
      </main>
    </div>
  )
}
