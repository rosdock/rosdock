// Checks the built documentation website in dist/ (architecture D-170).
//
//   node scripts/check-dist.mjs        after npm run build
//
//   - llms.txt, llms-full.txt and llms-small.txt exist, and every link in llms.txt to this site leads
//     to a file in dist/ (llms.txt is the menu of the sets)
//   - every link and every src in the HTML pages that points into the site leads to a file in dist/,
//     relative ones resolved against the address of their page
//   - nothing of sharp or libvips is in dist/: the LGPL exception in scripts/licenses.mjs holds only
//     while the site never passes libvips on
// Links to other servers are not followed here; whether a page loads something from another server
// is checked by the workflow fremdquellen in the CI (D-112).
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { isAbsolute, join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const dist = fileURLToPath(new URL('../dist/', import.meta.url))
const config = readFileSync(new URL('../astro.config.mjs', import.meta.url), 'utf8')
const site = config.match(/const site = '([^']+)'/)?.[1]
// base without a trailing slash: '/docs' stays, '/' becomes '' (the site at the root).
const base = config.match(/const base = '([^']+)'/)?.[1]?.replace(/\/+$/, '')
if (!site || base === undefined || !existsSync(dist)) {
  console.error('check-dist: site and base in astro.config.mjs and a built dist/ are needed (npm run build)')
  process.exit(1)
}

const problems = []

function files(dir) {
  return readdirSync(dir).flatMap((n) => {
    const p = join(dir, n)
    return statSync(p).isDirectory() ? files(p) : [p]
  })
}

// target maps a path below base to the file in dist/ that serves it: null outside base, undefined
// for a path that is not valid percent-encoding.
function target(path) {
  let clean
  try {
    clean = decodeURIComponent(path.split(/[?#]/)[0])
  } catch {
    return undefined
  }
  if (base && clean !== base && !clean.startsWith(`${base}/`)) {
    return null
  }
  const rest = clean.slice(base.length).replace(/^\//, '')
  const p = join(dist, rest)
  // ".." must not lead out of dist/: such a link is outside the site.
  const back = relative(dist, p)
  if (back === '..' || back.startsWith(`..${sep}`) || isAbsolute(back)) {
    return null
  }
  if (rest === '' || rest.endsWith('/')) {
    return join(p, 'index.html')
  }
  return existsSync(p) && statSync(p).isDirectory() ? join(p, 'index.html') : p
}

for (const name of ['llms.txt', 'llms-full.txt', 'llms-small.txt']) {
  if (!existsSync(join(dist, name))) {
    problems.push(`${name} is missing`)
  }
}
if (existsSync(join(dist, 'llms.txt'))) {
  const menu = readFileSync(join(dist, 'llms.txt'), 'utf8')
  for (const m of menu.matchAll(/\]\(([^)]+)\)/g)) {
    if (!m[1].startsWith(site)) {
      continue
    }
    const t = target(new URL(m[1]).pathname)
    if (!t || !existsSync(t)) {
      problems.push(`llms.txt links to ${m[1]}, which is not in dist/`)
    }
  }
}

const all = files(dist)
for (const f of all) {
  const rel = relative(dist, f).replaceAll('\\', '/')
  // Anywhere in the path: a folder or file of sharp or libvips, or a native module (.node) at the end.
  if (/sharp|libvips/i.test(rel) || /\.node$/i.test(rel)) {
    problems.push(`${rel}: looks like a part of sharp or libvips`)
  }
  if (!/\.(html|js|css|txt|xml|svg)$/.test(f)) {
    continue
  }
  const text = readFileSync(f, 'utf8')
  if (/libvips/i.test(text)) {
    problems.push(`${rel}: mentions libvips`)
  }
  if (!f.endsWith('.html')) {
    continue
  }
  for (const tag of text.matchAll(/<[a-z]+\s[^>]*>/gi)) {
    // canonical and alternate name the address of the page itself; the 404 page names /404/, which a
    // static host serves from 404.html.
    if (/^<link\s/i.test(tag[0]) && /\srel="(canonical|alternate)"/i.test(tag[0])) {
      continue
    }
    const m = tag[0].match(/\s(?:href|src)="([^"]+)"/)
    if (!m) {
      continue
    }
    // Another server, a protocol such as mailto:, or an anchor on the same page: not a file here.
    if (/^[a-z][a-z0-9+.-]*:/i.test(m[1]) && !m[1].startsWith(site)) {
      continue
    }
    if (m[1].startsWith('//') || m[1].startsWith('#')) {
      continue
    }
    // The address of the page: dist/de/index.html is <base>/de/, dist/404.html is <base>/404.html.
    const page = `${base}/${rel.replace(/(^|\/)index\.html$/, '$1')}`
    let url
    try {
      url = new URL(m[1].startsWith(site) ? m[1].slice(site.length) : m[1], `http://site${page}`).pathname
    } catch {
      problems.push(`${rel}: ${m[1]} is not a valid address`)
      continue
    }
    const t = target(url)
    if (t === undefined) {
      problems.push(`${rel}: ${m[1]} is not valid percent-encoding`)
    } else if (!t) {
      problems.push(`${rel}: ${m[1]} lies outside ${base}`)
    } else if (!existsSync(t)) {
      problems.push(`${rel}: ${m[1]} is not in dist/`)
    }
  }
}

if (problems.length) {
  console.error(`check-dist: ${problems.length} problem(s):`)
  for (const p of [...new Set(problems)]) {
    console.error(`  ${p}`)
  }
  process.exit(1)
}
console.log(`check-dist: ${all.length} files, links and llms.txt fine`)
