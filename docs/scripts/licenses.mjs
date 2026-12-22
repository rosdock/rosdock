// Licences of the npm packages of the documentation website (architecture D-170, prompt 4.3).
//
//   node scripts/licenses.mjs
//
// The site is a build: no package goes into an image, and only parts of Starlight, Pagefind,
// Expressive Code and the fonts end up in dist/. Every package in package-lock.json must still have a
// licence compatible with MIT, as in the web UI (web/scripts/licenses.mjs), with these additions:
//   - fonts: SIL Open Font License 1.1, which covers only the font (D-107), for @fontsource packages
//   - BlueOak-1.0.0 (like MIT, its only condition is a notice) and CC0-1.0 (public domain)
//   - sharp's libvips (@img/sharp-*, LGPL-3.0-or-later): astro installs it as an optional dependency,
//     the site never calls it (image service passthrough, astro.config.mjs) and nothing of it reaches
//     dist/ (scripts/check-dist.mjs). The LGPL binds only who passes libvips on, which the site never
//     does. Allowed only for these packages and only while they stay optional.
import { readFileSync } from 'node:fs'

const allowed = new Set([
  'MIT',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'Apache-2.0',
  'ISC',
  '0BSD',
  'Unlicense',
  'MPL-2.0',
  'BlueOak-1.0.0',
  'CC0-1.0',
])
const fontPackage = /^@fontsource(-variable)?\//
const fontLicence = 'OFL-1.1'
const libvipsPackage = /^@img\/sharp-/
const libvipsLicence = 'LGPL-3.0-or-later'

const lock = JSON.parse(readFileSync(new URL('../package-lock.json', import.meta.url), 'utf8'))

// ok accepts an SPDX expression: "A OR B" needs one allowed licence, "A AND B" each, AND binds
// tighter than OR, and parentheses group ("(A OR B) AND C" needs C). "A WITH exception" counts as A.
// An expression it cannot read is not allowed.
function ok(expr, extra) {
  const tokens = expr.match(/\(|\)|[^\s()]+/g) ?? []
  let i = 0
  const id = (x) => allowed.has(x) || extra.has(x)
  function factor() {
    const t = tokens[i++]
    if (t === '(') {
      const v = or()
      if (tokens[i++] !== ')') {
        throw new Error('missing )')
      }
      return v
    }
    if (!t || t === ')' || t === 'AND' || t === 'OR' || t === 'WITH') {
      throw new Error(`unexpected ${t ?? 'end'}`)
    }
    if (tokens[i] === 'WITH') {
      i += 2
    }
    return id(t)
  }
  function and() {
    let v = factor()
    while (tokens[i] === 'AND') {
      i++
      v = factor() && v
    }
    return v
  }
  function or() {
    let v = and()
    while (tokens[i] === 'OR') {
      i++
      v = and() || v
    }
    return v
  }
  try {
    const v = or()
    return i === tokens.length && v
  } catch {
    return false
  }
}

const problems = []
let count = 0
for (const [path, p] of Object.entries(lock.packages)) {
  if (path === '') {
    continue
  }
  count++
  const name = path.slice(path.lastIndexOf('node_modules/') + 'node_modules/'.length)
  const licence = p.license ?? ''
  const extra = new Set()
  if (fontPackage.test(name)) {
    extra.add(fontLicence)
  }
  if (libvipsPackage.test(name)) {
    if (!p.optional) {
      problems.push(`${name} ${p.version}: libvips is allowed only as an optional dependency`)
      continue
    }
    extra.add(libvipsLicence)
  }
  if (!licence) {
    problems.push(`${name} ${p.version}: no licence in package-lock.json`)
  } else if (!ok(licence, extra)) {
    problems.push(`${name} ${p.version}: ${licence}`)
  }
}

if (problems.length) {
  console.error(`licenses: ${problems.length} package(s) with a licence that is not allowed:`)
  for (const x of problems) {
    console.error(`  ${x}`)
  }
  process.exit(1)
}
console.log(`licenses: ${count} packages, all allowed`)
