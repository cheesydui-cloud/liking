import { useEffect } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Icon, PageHead } from '../components/ui'
import Servers from './Servers'
import Nodes from './Nodes'

// 「网络」页：实例 + 节点组合式合并，一页到底。
// Servers / Nodes 以 embedded 方式挂载（不渲染各自 PageHead，其余功能全保留），
// 顶部两个按钮通过 window 事件打开各自的新建弹窗；
// ?section=instances|nodes 挂载后滚动到对应区块；
// ?focus-server=<id> / ?focus-node=<id> 的焦点定位由 Servers / Nodes 各自读取处理。
export default function Network() {
  const [searchParams] = useSearchParams()
  const section = searchParams.get('section') || ''
  const focusServer = searchParams.get('focus-server') || ''
  const focusNode = searchParams.get('focus-node') || ''

  useEffect(() => {
    // 焦点定位优先：目标卡片自己会 scrollIntoView，这里不再抢滚动
    if (focusServer || focusNode) return
    if (section !== 'instances' && section !== 'nodes') return
    const id = section === 'instances' ? 'net-instances' : 'net-nodes'
    // 等子页首帧渲染完再滚，避免目标区块高度还没撑开
    const t = setTimeout(() => {
      document.getElementById(id)?.scrollIntoView({ block: 'start' })
    }, 60)
    return () => clearTimeout(t)
  }, [section, focusServer, focusNode])

  return (
    <div>
      {/* lk-focus-flash 在 index.css 中不存在，这里内联定义（令牌色，2.4s 后由子页移除 class） */}
      <style>{`.lk-focus-flash{outline:2px solid var(--color-accent);outline-offset:3px;box-shadow:0 0 0 5px var(--color-accent-soft),var(--lk-shadow-hover)}`}</style>
      <PageHead
        title="网络"
        desc="实例与节点都在这一页：先有实例并装上 Agent，再在实例下挂节点。"
        actions={
          <>
            <button
              type="button"
              className="btn-ghost"
              onClick={() => window.dispatchEvent(new Event('lk-sync-all-servers'))}
            >
              同步全部
            </button>
            <button
              type="button"
              className="btn-ghost"
              onClick={() => window.dispatchEvent(new Event('lk-upgrade-all-servers'))}
            >
              升级全部
            </button>
            <button
              type="button"
              className="btn-ghost"
              onClick={() => window.dispatchEvent(new Event('lk-add-node'))}
            >
              <Icon name="plus" size={15} /> 新增节点
            </button>
            <button
              type="button"
              className="btn-primary"
              onClick={() => window.dispatchEvent(new Event('lk-add-server'))}
            >
              <Icon name="plus" size={15} /> 添加实例
            </button>
          </>
        }
      />
      <section id="net-instances">
        <h2 className="card-title mb-4">实例</h2>
        <Servers embedded />
      </section>
      <section id="net-nodes" className="mt-10">
        <h2 className="card-title mb-4">节点</h2>
        <Nodes embedded />
      </section>
    </div>
  )
}
