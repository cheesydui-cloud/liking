import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  CHUNK_RELOAD_KEY,
  CHUNK_RELOAD_WINDOW_MS,
  claimChunkReload,
  isChunkLoadError,
} from './chunkReload.js'

function fakeStorage(initial = {}) {
  const map = new Map(Object.entries(initial))
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, String(v)),
    map,
  }
}

test('recognizes browser chunk-load failure messages', () => {
  assert.equal(
    isChunkLoadError(
      new Error(
        'Failed to fetch dynamically imported module: https://x/assets/Nodes-a.js',
      ),
    ),
    true,
  )
  assert.equal(
    isChunkLoadError(new TypeError('Failed to fetch dynamically imported module')),
    true,
  )
  // Safari wording.
  assert.equal(isChunkLoadError(new Error('Importing a module script failed.')), true)
  // Firefox wording.
  assert.equal(
    isChunkLoadError(new Error('error loading dynamically imported module')),
    true,
  )
  const named = new Error('Loading chunk 5 failed')
  named.name = 'ChunkLoadError'
  assert.equal(isChunkLoadError(named), true)
})

test('does not misclassify ordinary errors', () => {
  assert.equal(isChunkLoadError(new Error('网络错误')), false)
  assert.equal(isChunkLoadError(new Error('Cannot read properties of undefined')), false)
  assert.equal(isChunkLoadError(null), false)
  assert.equal(isChunkLoadError(undefined), false)
})

test('first claim is allowed and recorded', () => {
  const s = fakeStorage()
  assert.equal(claimChunkReload(s, 1_000_000), true)
  assert.equal(s.map.get(CHUNK_RELOAD_KEY), '1000000')
})

test('second claim inside the window is refused (no reload loop)', () => {
  const s = fakeStorage()
  const t0 = 1_000_000
  assert.equal(claimChunkReload(s, t0), true)
  assert.equal(claimChunkReload(s, t0 + CHUNK_RELOAD_WINDOW_MS - 1), false)
})

test('claim is allowed again after the window (a later upgrade self-heals too)', () => {
  const s = fakeStorage()
  const t0 = 1_000_000
  assert.equal(claimChunkReload(s, t0), true)
  assert.equal(claimChunkReload(s, t0 + CHUNK_RELOAD_WINDOW_MS), true)
})

test('broken storage still allows the one reload', () => {
  const s = {
    getItem() {
      throw new Error('denied')
    },
    setItem() {
      throw new Error('denied')
    },
  }
  assert.equal(claimChunkReload(s, 1_700_000_000_000), true)
})
