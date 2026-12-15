import { lazy, Suspense } from 'react'
import { BrowserRouter, Routes, Route, Navigate, Outlet, useLocation } from 'react-router-dom'
import { UserProvider, useUser, Layout } from './components/Layout'
import { ErrorBoundary } from './components/ErrorBoundary'
// O-F2：路由级懒加载——页面全部改为 React.lazy 动态 import，首屏只下主 chunk，
// 各页 chunk 在导航时按需加载；加载兜底统一走下方 Loading（配合 ErrorBoundary 不白屏）。
const Login = lazy(() => import('./pages/Login'))
const Dashboard = lazy(() => import('./pages/Dashboard'))
const Servers = lazy(() => import('./pages/Servers'))
const Nodes = lazy(() => import('./pages/Nodes'))
const Users = lazy(() => import('./pages/Users'))
const Packages = lazy(() => import('./pages/Packages'))
const Forwards = lazy(() => import('./pages/Forwards'))
const Traffic = lazy(() => import('./pages/Traffic'))
const Settings = lazy(() => import('./pages/Settings'))
const Subscribe = lazy(() => import('./pages/Subscribe'))
const My = lazy(() => import('./pages/My'))
const MyNodes = lazy(() => import('./pages/MyNodes'))
const MyForwards = lazy(() => import('./pages/MyForwards'))
const Transit = lazy(() => import('./pages/Transit'))
import { BrandMark } from './components/ui'

function Loading() {
  return (
    <div className="min-h-dvh grid place-items-center">
      <div>
        <BrandMark size={36} className="mb-3" />
        <div className="text-[15px] font-semibold">liking</div>
        <div className="text-[12px] text-ink-mut mt-1">加载中…</div>
      </div>
    </div>
  )
}

function AuthLayout() {
  const { user } = useUser()
  const loc = useLocation()
  if (user === undefined) return <Loading />
  if (user === null) return <Navigate to="/login" replace />
  return (
    <Layout>
      <ErrorBoundary key={loc.pathname}>
        <Suspense fallback={<Loading />}>
          <Outlet />
        </Suspense>
      </ErrorBoundary>
    </Layout>
  )
}

function RequireAdmin() {
  const { user } = useUser()
  if (user?.role !== 'admin') return <Navigate to="/my" replace />
  return <Outlet />
}

// 旧「网络」合并页的兜底跳转：section=nodes 或带 focus-node → 节点页，
// 其余（section=instances / focus-server / 无参）→ 实例页，焦点参数原样带过去。
function NetworkRedirect() {
  const loc = useLocation()
  const params = new URLSearchParams(loc.search)
  const focusNode = params.get('focus-node')
  if (params.get('section') === 'nodes' || focusNode) {
    return <Navigate to={focusNode ? `/nodes?focus-node=${encodeURIComponent(focusNode)}` : '/nodes'} replace />
  }
  const focusServer = params.get('focus-server')
  return <Navigate to={focusServer ? `/servers?focus-server=${encodeURIComponent(focusServer)}` : '/servers'} replace />
}

function MySettings() {
  const { user } = useUser()
  if (user?.role === 'admin') return <Navigate to="/settings?tab=account" replace />
  return <Settings accountOnly />
}

function MyTransit() {
  const { user } = useUser()
  // v0.12.0: the admin's /my/forwards is his PERSONAL transit page
  // (Transit, owner-isolated self-built forwards). The customer-side
  // chain list (MyForwards) moved to /my/forwards/chains and stays in
  // the admin subscription context there.
  if (user?.role === 'admin') return <Transit />
  if (!user?.transit) return <Navigate to="/my" replace />
  return <Transit />
}

export default function App() {
  return (
    <BrowserRouter useTransitions={false}>
      <UserProvider>
        <Routes>
          <Route path="/login" element={<Suspense fallback={<Loading />}><Login /></Suspense>} />
          <Route element={<AuthLayout />}>
            <Route path="/my" element={<My />} />
            <Route path="/my/settings" element={<MySettings />} />
            <Route path="/my/password" element={<MySettings />} />
            <Route path="/my/forwards" element={<MyTransit />} />
            <Route element={<RequireAdmin />}>
              <Route path="/" element={<Dashboard />} />
              <Route path="/network" element={<NetworkRedirect />} />
              <Route path="/nodes" element={<Nodes />} />
              <Route path="/servers" element={<Servers />} />
              <Route path="/inbounds" element={<Navigate to="/nodes" replace />} />
              <Route path="/users" element={<Users />} />
              <Route path="/packages" element={<Packages />} />
              <Route path="/forwards" element={<Forwards />} />
              <Route path="/traffic" element={<Traffic />} />
              <Route path="/subscribe" element={<Subscribe />} />
              <Route path="/split" element={<Subscribe />} />
              <Route path="/certs" element={<Navigate to="/settings?tab=certs" replace />} />
              <Route path="/settings" element={<Settings />} />
              <Route path="/password" element={<Navigate to="/settings?tab=account" replace />} />
              <Route path="/my/nodes" element={<MyNodes />} />
              <Route path="/my/forwards/chains" element={<MyForwards />} />
            </Route>
          </Route>
          <Route path="*" element={
            <div className="min-h-dvh grid place-items-center">
              <div className="text-center">
                <div className="text-[12px] text-ink-mut">页面不存在</div>
                <div className="text-[28px] font-semibold mt-1">404</div>
                <a href="/" className="linkish mt-3 inline-block">返回</a>
              </div>
            </div>
          } />
        </Routes>
      </UserProvider>
    </BrowserRouter>
  )
}
