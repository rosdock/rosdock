// Checks that every action of the UI runs in at least one end-to-end test (prompt 10): each
// button (UiButton, UiIconButton, RowActions or <button>) of a .vue file is named by the keys of its text, and some key of
// it must appear in a test of e2e/ (as in text(info, 'repo.fetch')). Those tests also check the
// HTML of every state they reach (e2e/html.ts), so an action no test runs is a state nobody
// checks. A button whose text comes from the component that uses it has no key here, and one
// that no test presses on purpose: both stand in e2e/action-exceptions.json with the reason (for
// the first, which test presses it). An entry there that the keys now match, or that names no
// button, also fails, so the list stays short.
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))
let failed = false
const fail = (msg) => {
  console.error(`check-actions: ${msg}`)
  failed = true
}

function files(dir, ext, out = []) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name)
    if (e.isDirectory()) {
      files(p, ext, out)
    } else if (e.name.endsWith(ext)) {
      out.push(p)
    }
  }
  return out
}

// The keys the tests use: every quoted string that looks like a key; a template string with
// ${…} stands for any part there (`export.formats.${format}`).
const used = []
const plain = [] // the keys the tests name in full
// part is what ${…} may become: in the keys of the tests any part, in a key of a button one
// level (`ui.range.presets.${p.key}` is not tested by ui.range.presets.x.title).
const pattern = (key, part = '[\\w.-]+') =>
  new RegExp(
    `^${key
      .split(/\$\{[^}]+\}/)
      .map((s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
      .join(part)}$`,
  )
for (const f of files(join(root, 'e2e'), '.ts')) {
  const src = readFileSync(f, 'utf8')
  for (const m of src.matchAll(/(['"`])([a-zA-Z][\w-]*(?:\.(?:[\w-]+|\$\{[^}]+\}))+)\1/g)) {
    used.push(pattern(m[2]))
    if (!m[2].includes('${')) {
      plain.push(m[2])
    }
  }
}
// A key of the UI made of parts (`ui.range.presets.${p.key}`) is tested when a test names one
// key it can become that is not the key of another button (`ui.range.presets.custom` is a
// button of its own). It needs a fixed start up to a dot: `${k}` alone would become any key.
const tested = (key, others) => {
  if (!key.includes('${')) {
    return used.some((re) => re.test(key))
  }
  if (!/^[a-zA-Z][\w-]*(?:\.[\w-]+)*\.$/.test(key.slice(0, key.indexOf('${')))) {
    return false
  }
  return plain.some((k) => !others.has(k) && pattern(key, '[\\w-]+').test(k))
}

// tagEnd returns the index of the > that ends the opening tag at i; a > inside quotes does not.
function tagEnd(template, i) {
  let quote = ''
  for (let j = i; j < template.length; j++) {
    const c = template[j]
    if (quote) {
      quote = c === quote ? '' : quote
    } else if (c === '"' || c === "'") {
      quote = c
    } else if (c === '>') {
      return j
    }
  }
  return template.length - 1
}

// elementAt returns the opening tag at i and the whole element: up to the closing tag unless
// it closes itself.
function elementAt(template, i, tag) {
  const j = tagEnd(template, i)
  const open = template.slice(i, j + 1)
  if (template[j - 1] === '/') {
    return { open, element: open }
  }
  const end = template.indexOf(`</${tag}>`, j)
  return { open, element: template.slice(i, end < 0 ? template.length : end) }
}

// The buttons of the UI with the keys of their text, attributes included (label, name,
// aria-label). UiButton and UiIconButton themselves and the pattern page of the design system do not count, nor a
// UiButton with "to": that is a link to a page, which the tests check where they open it.
const buttons = []
for (const f of files(join(root, 'src'), '.vue')) {
  const file = relative(root, f).replaceAll('\\', '/')
  if (['src/components/ui/UiButton.vue', 'src/components/ui/UiIconButton.vue'].includes(file) || file.startsWith('src/patterns')) {
    continue
  }
  const src = readFileSync(f, 'utf8')
  const start = src.indexOf('<template>')
  const template = src.slice(start, src.lastIndexOf('</template>'))
  for (const m of template.matchAll(/<(UiButton|UiIconButton|RowActions|button)\b/g)) {
    const { open, element } = elementAt(template, m.index, m[1])
    if (/\s:?to="/.test(open)) {
      continue
    }
    const keys = [...element.matchAll(/\bt\(\s*(?:'([^']+)'|`([^`]+)`)/g)].map((k) => k[1] ?? k[2])
    const line = src.slice(0, start + m.index).split('\n').length
    // Without a key of its own, a button is named by what it does; never by its line, which
    // moves with every change above it.
    const click = element.match(/@click="([^"]+)"/)?.[1]
    buttons.push({ file, line, keys, id: `${file}: ${keys.join(' / ') || (click ? `@click=${click}` : 'button')}` })
  }
}

const untested = JSON.parse(readFileSync(join(root, 'e2e', 'action-exceptions.json'), 'utf8'))
const known = new Set()
const fixed = new Set(buttons.flatMap((b) => b.keys.filter((k) => !k.includes('${'))))
for (const b of buttons) {
  known.add(b.id)
  const ok = b.keys.some((k) => tested(k, fixed))
  if (b.id in untested) {
    if (ok) {
      fail(`${b.id} is tested now; take it out of e2e/action-exceptions.json`)
    }
  } else if (!ok) {
    fail(`${b.file}:${b.line}: no end-to-end test presses "${b.keys.join(' / ') || 'this button'}" (prompt 10); test it, or add "${b.id}" with the reason to e2e/action-exceptions.json`)
  }
}
for (const [id, reason] of Object.entries(untested)) {
  if (!known.has(id)) {
    fail(`e2e/action-exceptions.json names "${id}", which is no button of the UI`)
  }
  // An exception is for one button: a second one of the same name would pass untested.
  const same = buttons.filter((b) => b.id === id)
  if (same.length > 1) {
    fail(`e2e/action-exceptions.json: "${id}" names ${same.length} buttons (lines ${same.map((b) => b.line).join(', ')}); give them different names`)
  }
  if (typeof reason !== 'string' || reason.trim().length < 10) {
    fail(`e2e/action-exceptions.json: "${id}" needs a reason`)
  }
}
if (failed) {
  process.exit(1)
}
console.log(`check-actions: ${buttons.length} buttons, each pressed by an end-to-end test or listed with a reason`)
