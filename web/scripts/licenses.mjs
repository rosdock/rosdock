// Licences of the npm packages (prompt 4.3, 5.12).
//
//   node scripts/licenses.mjs check       every package that can reach the bundle has a
//                                         licence compatible with MIT; tools are listed
//   node scripts/licenses.mjs copy DIR    copy the licence texts of those packages to DIR
//                                         (the image build puts them under
//                                         /usr/share/licenses/rosdock/web/)
//
// "Can reach the bundle" means: reachable from the dependencies in package.json, over
// dependencies, optional dependencies and peer dependencies that are not optional, resolved
// as Node does (node_modules of the package, then of each parent). That is more than the
// bundle holds (vue brings its compiler, vue-router its build plugin), never less. The same
// rule is in tools/thirdparty (THIRD_PARTY_LICENSES).
import { copyFileSync, existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))
const allowed = new Set(['MIT', 'BSD-2-Clause', 'BSD-3-Clause', 'Apache-2.0', 'ISC', '0BSD', 'Unlicense', 'MPL-2.0'])
// Fonts may also be under the SIL Open Font License, which covers only the font (prompt 4.3,
// architecture D-107); only the Fontsource packages hold fonts. The same rule is in tools/thirdparty.
const fontPackage = /^@fontsource(-variable)?\//
const fontLicence = 'OFL-1.1'
const lock = JSON.parse(readFileSync(join(root, 'package-lock.json'), 'utf8'))
const pkgs = lock.packages

// resolve finds the lockfile path of dependency name as seen from the package at path from.
function resolve(from, name) {
  for (let dir = from; ; ) {
    const p = (dir ? `${dir}/` : '') + `node_modules/${name}`
    if (pkgs[p]) {
      return p
    }
    if (!dir) {
      return undefined
    }
    const i = dir.lastIndexOf('/node_modules/')
    dir = i < 0 ? '' : dir.slice(0, i)
  }
}

const reach = new Map() // lockfile path -> reached only through optional dependencies
const queue = Object.keys(pkgs[''].dependencies ?? {}).map((name) => ({ from: '', name, optional: false }))
while (queue.length) {
  const { from, name, optional } = queue.shift()
  const path = resolve(from, name)
  if (!path) {
    if (!optional) {
      console.error(`licenses: ${name} (needed by ${from || 'package.json'}) is not in package-lock.json`)
      process.exit(1)
    }
    continue
  }
  if (reach.has(path) && (optional || !reach.get(path))) {
    continue
  }
  reach.set(path, optional)
  const p = pkgs[path]
  const meta = p.peerDependenciesMeta ?? {}
  for (const d of Object.keys(p.dependencies ?? {})) {
    queue.push({ from: path, name: d, optional })
  }
  for (const d of Object.keys(p.optionalDependencies ?? {})) {
    queue.push({ from: path, name: d, optional: true })
  }
  for (const d of Object.keys(p.peerDependencies ?? {})) {
    if (!meta[d]?.optional) {
      queue.push({ from: path, name: d, optional })
    }
  }
}

const shipped = []
const tools = []
for (const [path, p] of Object.entries(pkgs)) {
  if (path === '') {
    continue
  }
  const name = path.slice(path.lastIndexOf('node_modules/') + 'node_modules/'.length)
  const entry = { path, name, version: p.version, license: p.license ?? '', optional: reach.get(path) }
  ;(reach.has(path) ? shipped : tools).push(entry)
}

// ok accepts an SPDX expression of allowed licences: "A OR B" needs one, "A AND B" both.
function ok(expr) {
  const e = expr.replace(/[()]/g, ' ').trim()
  if (e.includes(' OR ')) {
    return e.split(' OR ').some((x) => ok(x))
  }
  return e.split(' AND ').every((x) => allowed.has(x.trim()))
}

function authorOf(dir) {
  const a = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8')).author
  return typeof a === 'string' ? a : (a?.name ?? '')
}

function mitText(p, author) {
  return `${p.name} ${p.version} declares the MIT licence in its package.json and ships no licence file.
This text is the standard MIT licence with the author named there.

MIT License

Copyright (c) ${author}

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`
}

const mode = process.argv[2]
if (mode === 'check') {
  const bad = shipped.filter((p) => !ok(p.license) && !(fontPackage.test(p.name) && p.license === fontLicence))
  for (const p of bad) {
    console.error(`licenses: ${p.name}@${p.version} has licence "${p.license}", which is not allowed (prompt 4.3)`)
  }
  const other = tools.filter((p) => !ok(p.license))
  if (other.length) {
    console.log(`licenses: build and test tools with other licences (not shipped): ${other.map((p) => `${p.name} (${p.license})`).join(', ')}`)
  }
  if (bad.length) {
    process.exit(1)
  }
  console.log(`licenses: ${shipped.length} shipped packages, all allowed`)
} else if (mode === 'copy' && process.argv[3]) {
  const out = process.argv[3]
  const licenceFile = /^(licen[cs]e|copying|notice)([.-].*)?$/i
  for (const p of shipped) {
    const dir = join(root, p.path)
    if (p.optional && !existsSync(dir)) {
      continue // an optional package for another platform: not installed here, not in the UI
    }
    const files = readdirSync(dir).filter((f) => licenceFile.test(f))
    const target = join(out, p.name)
    mkdirSync(target, { recursive: true })
    if (files.length === 0) {
      // Some packages declare MIT but ship no text. The MIT licence asks for the copyright
      // notice and the licence text; both come from package.json and the standard text.
      const author = authorOf(dir)
      if (p.license !== 'MIT' || !author) {
        console.error(`licenses: ${p.name}@${p.version} has no licence file`)
        process.exit(1)
      }
      writeFileSync(join(target, 'LICENSE'), mitText(p, author))
      continue
    }
    for (const f of files) {
      copyFileSync(join(dir, f), join(target, f))
    }
  }
  console.log(`licenses: texts of ${shipped.length} packages copied to ${out}`)
} else {
  console.error('usage: licenses.mjs check | copy DIR')
  process.exit(2)
}
