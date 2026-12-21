// 动态 chunk 加载失败的自愈：面板升级后 chunk 文件改名（哈希变化），
// 还开着的老标签页再导航时请求的还是旧 chunk 名，服务器上已经没有了，
// 浏览器报 "Failed to fetch dynamically imported module"。
// 第一次撞上时自动整页刷新一次——刷新会重新拉 index.html（no-cache）
// 和新入口 chunk，页面即恢复；短时间内已经刷过却还失败，说明不是
// 版本更替问题（例如服务器上文件真的缺失），交回错误边界显示重试条，
// 避免无限刷新循环。

export const CHUNK_RELOAD_KEY = 'liking:chunk-reload-at'
export const CHUNK_RELOAD_WINDOW_MS = 30_000

const CHUNK_ERROR_RE =
  /failed to fetch dynamically imported module|importing a module script failed|error loading dynamically imported module|unable to preload css/i

export function isChunkLoadError(err) {
  if (!err) return false
  if (err.name === 'ChunkLoadError') return true
  return CHUNK_ERROR_RE.test(String(err.message || err))
}

// claimChunkReload records a reload attempt and reports whether one is
// allowed now: true when the last attempt is older than the window (or
// never happened). Storage is injected for tests; pass sessionStorage.
export function claimChunkReload(storage, now = Date.now()) {
  let last = 0
  try {
    last = Number(storage.getItem(CHUNK_RELOAD_KEY) || 0)
  } catch {
    last = 0
  }
  if (now - last < CHUNK_RELOAD_WINDOW_MS) return false
  try {
    storage.setItem(CHUNK_RELOAD_KEY, String(now))
  } catch {
    // storage unavailable (privacy mode): still allow the one reload.
  }
  return true
}

// reloadOnceForChunkError reloads the page when the one-shot budget is
// available and returns true; returns false when a reload already
// happened inside the window (caller should surface the error instead).
export function reloadOnceForChunkError() {
  let storage = null
  try {
    storage = window.sessionStorage
  } catch {
    storage = null
  }
  if (storage && !claimChunkReload(storage)) return false
  window.location.reload()
  return true
}

// lazyPage wraps a dynamic import for React.lazy: a chunk-load failure
// triggers the one-time full reload and leaves the promise pending
// (Suspense keeps showing its fallback) so the error boundary never
// flashes before the reload lands. Non-chunk errors, and chunk errors
// after the budget is spent, propagate unchanged.
export function guardChunkImport(importFn) {
  return importFn().catch((err) => {
    if (isChunkLoadError(err) && reloadOnceForChunkError()) {
      return new Promise(() => {})
    }
    throw err
  })
}

// installPreloadErrorReload covers Vite's own preload helper failures
// (vite:preloadError), which surface outside React.lazy.
export function installPreloadErrorReload() {
  window.addEventListener('vite:preloadError', (event) => {
    if (reloadOnceForChunkError()) event.preventDefault()
  })
}
