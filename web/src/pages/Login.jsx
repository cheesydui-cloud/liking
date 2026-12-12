import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../lib/api'
import { useUser } from '../components/Layout'
import { BrandMark, Icon } from '../components/ui'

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
  const navigate = useNavigate()
  const { user, applySession, refreshUser } = useUser()

  useEffect(() => {
    if (user) navigate(user.role === 'admin' ? '/' : '/my', { replace: true })
  }, [user, navigate])

  useEffect(() => {
    api.get('/branding').then(d => {
      if (d?.panel_name) {
        setPanelName(d.panel_name)
        document.title = d.panel_name
      }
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

  return (
    <div className="login-page bg-app flex items-start sm:items-center justify-center">
      <div className="w-full max-w-[880px] grid md:grid-cols-2 gap-8 items-center">
        <div className="hidden md:block px-4">
          <BrandMark size={44} className="mb-4" />
          <div className="text-[28px] font-semibold leading-tight">{panelName}</div>
          <p className="text-[14px] text-ink-mut mt-2 leading-relaxed">简单、稳定的代理面板：主控 + 节点 Agent，一条线路一个入站一个出口。</p>
          <ul className="mt-6 space-y-2 text-[14px] text-ink-soft">
            <li className="flex items-center gap-2"><Icon name="check" size={15} />用户、套餐、节点一处管理</li>
            <li className="flex items-center gap-2"><Icon name="check" size={15} />流量与到期自动提醒</li>
            <li className="flex items-center gap-2"><Icon name="check" size={15} />订阅一键导入客户端</li>
          </ul>
        </div>
      <div className="login-box w-full max-w-[400px] mx-auto">
        <div className="flex items-center gap-3 mb-8 md:hidden">
          <BrandMark size={28} />
          <div className="text-[18px] font-semibold leading-none">{panelName}</div>
        </div>
        <h1 className="text-[20px] font-semibold mb-4 hidden md:block">登录</h1>
        {error && (
          <div role="alert" className="alert-row is-fault mb-4">{error}</div>
        )}
        <form onSubmit={submit} className="flex flex-col gap-3.5">
          <label className="block">
            <span className="block text-[12px] font-medium text-ink-soft mb-1.5">用户名</span>
            <input className="input-field h-10" name="username" value={username} onChange={e => setUsername(e.target.value)} required autoFocus autoComplete="username" spellCheck={false} />
          </label>
          <label className="block">
            <span className="block text-[12px] font-medium text-ink-soft mb-1.5">密码</span>
            <div className="relative">
              <input className="input-field h-10 pr-11" name="password" type={show ? 'text' : 'password'} value={password}
                onChange={e => setPassword(e.target.value)}
                onKeyDown={e => setCaps(!!e.getModifierState?.('CapsLock'))}
                onKeyUp={e => setCaps(!!e.getModifierState?.('CapsLock'))}
                required autoComplete="current-password" />
              <button type="button" className="absolute right-1.5 top-1/2 -translate-y-1/2 btn-ghost h-8 w-8 px-0" onClick={() => setShow(v => !v)} aria-label={show ? '隐藏密码' : '显示密码'}>
                <Icon name={show ? 'eye-off' : 'eye'} size={16} />
              </button>
            </div>
          </label>
          {caps ? <div className="text-[12px]" style={{ color: 'var(--color-warn)' }}>大写锁定已开启，请注意密码大小写。</div> : null}
          {fails >= 2 ? <div className="text-[12px] text-ink-mut">已连续失败 {fails} 次，请确认用户名与密码；继续失败可能被临时限制。</div> : null}
          {needTotp && (
            <label className="block">
              <span className="block text-[12px] font-medium text-ink-soft mb-1.5">两步验证码</span>
              <input className="input-field h-10 font-mono tracking-widest" name="one-time-code" value={totp} onChange={e => setTotp(e.target.value)} required autoFocus inputMode="numeric" autoComplete="one-time-code" spellCheck={false} placeholder="123456" />
            </label>
          )}
          <div className="flex items-center justify-between gap-4">
            <label className="flex items-center gap-2 text-[13px] text-ink select-none">
              <input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)} />
              记住我
            </label>
            <button type="button" className="linkish text-[13px]" onClick={() => setShowForgot(v => !v)}>忘记密码？</button>
          </div>
          {showForgot ? (
            <div className="notice text-[13px] leading-relaxed">
              普通用户请联系管理员重置。管理员可在面板服务器上执行 <span className="font-mono">liking-upgrade reset-password</span> 重置管理员密码。
            </div>
          ) : null}
          <button className="btn-primary w-full h-10" disabled={loading}>{loading ? '登录中…' : '登录'}</button>
        </form>
      </div>
      </div>
    </div>
  )
}
