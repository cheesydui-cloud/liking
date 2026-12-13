// v0.8.1: the sliced Noto Sans SC woff2 files are stored in the repo as
// base64 text (.woff2.b64) because the release pipeline syncs UTF-8 text
// only. Decode them back to binary before every vite build; idempotent.
import { readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const dir = join(dirname(fileURLToPath(import.meta.url)), '..', 'src', 'assets', 'fonts')
for (const name of readdirSync(dir)) {
  if (!name.endsWith('.woff2.b64')) continue
  const b64 = readFileSync(join(dir, name), 'utf8').replace(/\s+/g, '')
  writeFileSync(join(dir, name.slice(0, -4)), Buffer.from(b64, 'base64'))
}
