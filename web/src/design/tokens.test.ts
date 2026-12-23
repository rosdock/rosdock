import { describe, expect, it } from 'vitest'
import css from './tokens.css?raw'

// Contrast of the design system (D-106, D-109, WCAG 2.2 AA): text at least 4.5:1 on every
// background it stands on, borders of fields and the focus ring at least 3:1.

/** tokens reads the custom properties of the :root block outside any media query. */
function tokens(): Map<string, string> {
  const outside = css.replace(/\/\*[\s\S]*?\*\//g, '').replace(/@media[^{]*\{(?:[^{}]*\{[^}]*\})*[^{}]*\}/g, '')
  const block = /:root\s*\{([^}]*)\}/.exec(outside)?.[1] ?? ''
  const out = new Map<string, string>()
  for (const [, name = '', value = ''] of block.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    out.set(name, value.trim())
  }
  return out
}

const all = tokens()

function colour(name: string): string {
  let value = all.get(name)
  for (let i = 0; value?.startsWith('var(') && i < 5; i++) {
    value = all.get(value.slice(4, -1).trim())
  }
  if (!value || !/^#[0-9a-f]{6}$/i.test(value)) {
    throw new Error(`${name} is not a colour: ${value}`)
  }
  return value
}

function luminance(hex: string): number {
  const [r = 0, g = 0, b = 0] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrast(a: string, b: string): number {
  const la = luminance(a)
  const lb = luminance(b)
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05)
}

const backgrounds = ['--color-surface', '--color-page', '--color-surface-sunken']

const pairs: [string, string][] = [
  ...['--color-text', '--color-text-muted', '--color-navy', '--color-blue-text'].flatMap((t) =>
    [...backgrounds, '--color-navy-selected', '--color-navy-tint'].map((bg): [string, string] => [t, bg]),
  ),
  ...['blue', 'red', 'amber', 'green', 'grey'].flatMap((c): [string, string][] => [
    [`--color-${c}-text`, '--color-surface'],
    [`--color-${c}-text`, `--color-${c}-tint`],
  ]),
  ['--color-red-text', '--color-red-row'],
  ['--color-amber-text', '--color-amber-row'],
  ['--color-text', '--color-red-tint'],
  ['--color-text', '--color-amber-tint'],
  ['--color-text', '--color-blue-tint'],
  ['--color-text', '--color-green-tint'],
  ['--color-text-on-fill', '--color-navy'],
  ['--color-text-on-fill', '--color-red-text'],
  ['--color-navy-dark', '--color-amber'],
]

/** Each pair once: blue text on white comes from both groups above. */
const text = [...new Map(pairs.map((p) => [p.join(' '), p])).values()]

const lines: [string, string][] = [
  ...backgrounds.map((bg): [string, string] => ['--color-line-control', bg]),
  ...backgrounds.map((bg): [string, string] => ['--color-focus', bg]),
  // The lines of a chart are marks: 3:1 on the surface of the box they stand in (D-174).
  ...[1, 2, 3, 4].map((i): [string, string] => [`--chart-${i}`, '--color-surface']),
]

describe('design tokens', () => {
  it.each(text)('text %s on %s reaches 4.5:1', (fg, bg) => {
    expect(contrast(colour(fg), colour(bg))).toBeGreaterThanOrEqual(4.5)
  })

  it.each(lines)('line %s on %s reaches 3:1', (fg, bg) => {
    expect(contrast(colour(fg), colour(bg))).toBeGreaterThanOrEqual(3)
  })

  it('has the logo colours of D-106', () => {
    expect(colour('--color-navy')).toBe('#1b4f72')
    expect(colour('--color-blue')).toBe('#2e86ab')
    expect(colour('--color-red')).toBe('#e4572e')
    expect(colour('--color-amber')).toBe('#f2a541')
    expect(colour('--color-navy-dark')).toBe('#12344b')
  })

  it('gives touch devices 44 px controls', () => {
    expect(css).toMatch(/@media \(pointer: coarse\)\s*\{\s*:root\s*\{[^}]*--control-height:\s*2\.75rem/)
  })

  it('reads the values outside the media query', () => {
    expect(all.get('--control-height')).toBe('2rem')
  })
})
