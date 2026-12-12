// Checks the locale files (prompt 8): every message is valid ICU MessageFormat, parsed as
// src/i18n.ts does; every language has exactly the keys of English with the same arguments;
// plural forms are those of the language; every fixed key used in the source exists. Codes
// from the server (errors, audit events, notices) are checked by a Go test
// (web/locales_test.go), which knows them.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { TYPE } from '@formatjs/icu-messageformat-parser'
import IntlMessageFormat from 'intl-messageformat'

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

// args collects the arguments of a parsed message as "name:type", also inside plural and
// select branches, and checks the plural forms against the rules of the language.
function args(ast, lang, key, out = new Set()) {
  const categories = new Intl.PluralRules(lang).resolvedOptions().pluralCategories
  for (const el of ast) {
    switch (el.type) {
      case TYPE.argument:
        out.add(`${el.value}:text`)
        break
      case TYPE.number:
      case TYPE.date:
      case TYPE.time:
        out.add(`${el.value}:${TYPE[el.type]}`)
        break
      case TYPE.plural:
      case TYPE.select:
        out.add(`${el.value}:${el.type === TYPE.plural ? (el.pluralType === 'ordinal' ? 'selectordinal' : 'plural') : 'select'}`)
        for (const [form, opt] of Object.entries(el.options)) {
          if (el.type === TYPE.plural && !form.startsWith('=') && !categories.includes(form)) {
            fail(`${lang}: ${key}: the plural form "${form}" does not exist in ${lang} (${categories.join(', ')})`)
          }
          args(opt.value, lang, key, out)
        }
        break
    }
  }
  return out
}

function compile(lang, key, msg) {
  try {
    // Exactly as src/i18n.ts compiles it (an "other" form is required).
    const ast = new IntlMessageFormat(msg, lang, undefined, { ignoreTag: true }).getAst()
    return [...args(ast, lang, key)].sort().join(', ')
  } catch (e) {
    fail(`${lang}: ${key}: not valid ICU MessageFormat: ${e.message}`)
    return ''
  }
}

const locales = new Map()
for (const f of readdirSync(dir).filter((f) => f.endsWith('.json')).sort()) {
  locales.set(f.slice(0, -5), flatten(JSON.parse(readFileSync(join(dir, f), 'utf8'))))
}
const en = locales.get('en')
if (!en) {
  fail('en.json is missing')
  process.exit(1)
}

const compiled = new Map()
for (const [lang, msgs] of locales) {
  const c = new Map()
  for (const [key, msg] of msgs) {
    // In ICU an apostrophe quotes the next brace: "'{name}'" prints {name}. Texts use ’.
    if (msg.includes("'")) {
      fail(`${lang}: ${key}: contains ', which ICU reads as quoting; write ’`)
    }
    if (msg.trim() === '') {
      fail(`${lang}: ${key}: empty`)
    }
    c.set(key, compile(lang, key, msg))
  }
  compiled.set(lang, c)
}

// The server writes commit messages with simple placeholders only, no plural or select
// forms and no numbers or dates (internal/server/commitmsg, D-53).
for (const [lang, c] of compiled) {
  for (const [key, a] of c) {
    if (key.startsWith('commit.') && a !== '' && a.split(', ').some((x) => !x.endsWith(':text'))) {
      fail(`${lang}: ${key}: commit messages may use only simple placeholders such as {agent}`)
    }
  }
}

for (const [lang, msgs] of locales) {
  if (lang === 'en') {
    continue
  }
  for (const key of en.keys()) {
    const want = compiled.get('en').get(key)
    const have = compiled.get(lang).get(key)
    if (!msgs.has(key)) {
      fail(`${lang}: missing ${key}`)
    } else if (have !== want) {
      fail(`${lang}: ${key}: arguments {${have}} instead of {${want}}`)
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
