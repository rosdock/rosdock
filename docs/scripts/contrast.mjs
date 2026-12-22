// Contrast of the colours of the documentation website (architecture D-170, WCAG 1.4.3 and 1.4.11).
//
//   node scripts/contrast.mjs
//
// Reads the hex values of the custom properties in src/styles/theme.css and checks the pairs that
// Starlight draws on top of each other: text needs 4.5:1, large bold text and borders and focus rings 3:1. Fails with a list
// of the pairs below the limit, or when a colour is missing.
import { readFileSync } from 'node:fs'

const css = readFileSync(new URL('../src/styles/theme.css', import.meta.url), 'utf8')
const colours = new Map()
for (const m of css.matchAll(/--sl-color-([a-z0-9-]+):\s*(#[0-9a-f]{6})\s*;/gi)) {
  colours.set(m[1], m[2].toLowerCase())
}

// [foreground, background, minimum, where Starlight draws it]
const text = 4.5
const ui = 3
const large = 3
const pairs = [
  ['white', 'black', text, 'headings'],
  ['gray-2', 'black', text, 'body text'],
  ['gray-2', 'gray-6', text, 'sidebar and header'],
  ['white', 'gray-6', text, 'current heading in the sidebar'],
  ['gray-3', 'black', text, 'secondary text: table of contents, footer'],
  ['gray-3', 'gray-6', text, 'secondary text in the sidebar'],
  ['accent-high', 'black', text, 'links'],
  ['accent-high', 'gray-6', text, 'links in the sidebar'],
  ['black', 'accent-high', text, 'current page in the sidebar, primary button'],
  ['accent-low', 'accent-high', text, 'inverted text (badges)'],
  ['white', 'gray-5', text, 'inline code'],
  ['gray-2', 'gray-5', text, 'inline code in body text'],
  ['white', 'blue-low', text, 'note'],
  ['blue-high', 'blue-low', text, 'title of a note'],
  ['white', 'green-low', text, 'tip'],
  ['green-high', 'green-low', text, 'title of a tip'],
  ['white', 'orange-low', text, 'caution'],
  ['orange-high', 'orange-low', text, 'title of a caution'],
  ['white', 'red-low', text, 'danger'],
  ['red-high', 'red-low', text, 'title of a danger'],
  ['purple-high', 'purple-low', text, 'card and badge in slate blue'],
  ['red', 'gray-6', large, 'wordmark "dock" in the header (bold, 1.25rem)'],
  ['red', 'black', large, 'wordmark "dock" in the hero of the start page'],
  ['accent', 'black', ui, 'borders and focus in the accent colour'],
  ['gray-4', 'black', ui, 'border of the search field'],
  ['gray-4', 'gray-6', ui, 'border of the search button in the header'],
  ['blue', 'blue-low', ui, 'border of a note'],
  ['green', 'green-low', ui, 'border of a tip'],
  ['orange', 'orange-low', ui, 'border of a caution'],
  ['red', 'red-low', ui, 'border of a danger'],
]

function luminance(hex) {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
  const [r, g, b] = c.map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function ratio(a, b) {
  const [l1, l2] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (l1 + 0.05) / (l2 + 0.05)
}

let failed = 0
for (const [fg, bg, min, where] of pairs) {
  const a = colours.get(fg)
  const b = colours.get(bg)
  if (!a || !b) {
    console.error(`contrast: --sl-color-${a ? bg : fg} is missing in src/styles/theme.css`)
    failed++
    continue
  }
  const r = ratio(a, b)
  const ok = r >= min
  if (!ok) {
    failed++
  }
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${r.toFixed(2).padStart(5)}:1 (min ${min}) ${fg} on ${bg}: ${where}`)
}
if (failed) {
  console.error(`contrast: ${failed} pair(s) below the limit`)
  process.exit(1)
}
