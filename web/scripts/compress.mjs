// Writes .br and .gz copies of the text files in dist/ so the panel can send them
// compressed without spending CPU on every request. Uses only Node's built-in zlib.
import { brotliCompressSync, constants, gzipSync } from 'node:zlib'
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const root = new URL('../dist/', import.meta.url).pathname
const text = /\.(js|css|html|svg|json|txt|webmanifest|map)$/
let saved = 0

function walk(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) walk(p)
    else if (text.test(name)) compress(p)
  }
}

function compress(p) {
  const raw = readFileSync(p)
  if (raw.length < 1024) return
  const br = brotliCompressSync(raw, { params: { [constants.BROTLI_PARAM_QUALITY]: 11, [constants.BROTLI_PARAM_SIZE_HINT]: raw.length } })
  const gz = gzipSync(raw, { level: 9 })
  // Keep a copy only when it is meaningfully smaller.
  if (br.length < raw.length * 0.9) writeFileSync(p + '.br', br)
  if (gz.length < raw.length * 0.9) writeFileSync(p + '.gz', gz)
  saved += raw.length - Math.min(br.length, raw.length)
}

walk(root)
console.log(`compressed assets: ${(saved / 1024).toFixed(0)} KB saved with brotli`)
