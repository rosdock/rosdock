// Checks the locale files (prompt 8): every language has exactly the keys of English with
// the same placeholders, every message compiles, and every fixed key used in the source
// exists. Codes from the server (errors, audit events, notices) are checked by a Go test
// (web/locales_test.go), which knows them.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { baseCompile } from '@intlify/message-compiler'

const root = fileURLToPath(new URL('..', import.meta.url))
const dir = join(root, 'src', 'locales')
let failed = false
const fail = (msg) => {
  console.error(`check-i18n: ${msg}`)
  failed = true
}

function flatten(obj, prefix = '', out = new Map()) {
  for (const [k, v] of Object.entries(obj)) {
    const key = prefix ? `${prefix}.${k}` : k
    if (typeof v === 'string') {
      out.set(key, v)
    } else if (v && typeof v === 'object' && !Array.isArray(v)) {
      flatten(v, key, out)
    } else {
      fail(`${key}: not a string or an object`)
    }
  }
  return out
}

const placeholders = (msg) => [...msg.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join(',')

const locales = new Map()
for (const f of readdirSync(dir).filter((f) => f.endsWith('.json')).sort()) {
  locales.set(f.slice(0, -5), flatten(JSON.parse(readFileSync(join(dir, f), 'utf8'))))
}
const en = locales.get('en')
if (!en) {
  fail('en.json is missing')
  process.exit(1)
}

for (const [lang, msgs] of locales) {
  for (const [key, msg] of msgs) {
    if (/[@|$]/.test(msg)) {
      fail(`${lang}: ${key}: contains @, | or $, which vue-i18n reads as syntax`)
    }
    baseCompile(msg, { onError: (e) => fail(`${lang}: ${key}: ${e.message}`) })
    if (msg.trim() === '') {
      fail(`${lang}: ${key}: empty`)
    }
  }
  if (lang === 'en') {
    continue
  }
  for (const [key, msg] of en) {
    if (!msgs.has(key)) {
      fail(`${lang}: missing ${key}`)
    } else if (placeholders(msgs.get(key)) !== placeholders(msg)) {
      fail(`${lang}: ${key}: placeholders {${placeholders(msgs.get(key))}} instead of {${placeholders(msg)}}`)
    }
  }
  for (const key of msgs.keys()) {
    if (!en.has(key)) {
      fail(`${lang}: ${key} is not in en.json`)
    }
  }
}

// Fixed keys in the source: t('a.b') and t("a.b").
function walk(d, out = []) {
  for (const e of readdirSync(d, { withFileTypes: true })) {
    const p = join(d, e.name)
    if (e.isDirectory()) {
      walk(p, out)
    } else if (/\.(vue|ts)$/.test(e.name) && !e.name.endsWith('.test.ts')) {
      out.push(p)
    }
  }
  return out
}
for (const file of walk(join(root, 'src'))) {
  const src = readFileSync(file, 'utf8')
  for (const m of src.matchAll(/\bte?\(\s*['"]([\w.]+)['"]/g)) {
    if (!en.has(m[1])) {
      fail(`${file.slice(root.length)}: key ${m[1]} is not in en.json`)
    }
  }
}

if (failed) {
  process.exit(1)
}
console.log(`check-i18n: ${[...locales.keys()].join(', ')}: ${en.size} keys each, all complete`)
