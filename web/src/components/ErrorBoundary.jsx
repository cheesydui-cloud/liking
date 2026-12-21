import { Component } from 'react'
import { isChunkLoadError, reloadOnceForChunkError } from '../lib/chunkReload'

export class ErrorBoundary extends Component {
  state = { err: null, healing: false }

  static getDerivedStateFromError(err) {
    return { err }
  }

  // Chunk-load failures (stale tab after an upgrade renamed the chunk)
  // heal with one full reload instead of the error bar; the bar only
  // shows when the one-shot reload budget is already spent.
  componentDidCatch(err) {
    if (isChunkLoadError(err) && reloadOnceForChunkError()) {
      this.setState({ healing: true })
    }
  }

  render() {
    if (this.state.healing) {
      return <div className="text-[12px] text-ink-mut p-4">正在刷新页面…</div>
    }
    if (!this.state.err) return this.props.children
    const msg = this.state.err.message || '未知错误'
    return (
      <div className="alert-row is-fault">
        页面出错：{msg}
        <button
          type="button"
          className="btn-ghost ml-2"
          onClick={() => window.location.reload()}
        >
          重试
        </button>
      </div>
    )
  }
}
