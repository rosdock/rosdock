// SVG of the export (6.17, D-140): the graph of each host as on the screen, from the layout of
// graph.ts and the drawing rules of graphdraw.ts, one host below the other with its name above
// it. The SVG stands on its own: colours written out, the font of the UI embedded as data, no
// script, no link and nothing loaded from anywhere. Every text is escaped. Without
// interaction it draws what the page shows when nothing is chosen: no lines of crowded
// networks (lines_max_members), no labels of lines.
import { build, chipTop, CW, roundedPath, trunc, type Card, type Layout } from './graph'
import { boxStroke, cloudPath, hatch, nameChars, reachMark, stateText, tint } from './graphdraw'
import { stateTone } from './hosts'
import { paths, type IconName } from './icons'
import { graphPage, type ExportData, type ExportHost, type Picture } from './exporting'
import type { GraphContainer } from './view'

/** The colours of the drawing: the design tokens of tokens.css (D-106). */
export interface Colors {
  page: string
  surface: string
  sunken: string
  line: string
  lineControl: string
  text: string
  muted: string
  blue: string
  blueText: string
  blueTint: string
  red: string
  redText: string
  amber: string
  amberText: string
  amberTint: string
  greenText: string
  greenTint: string
  greyText: string
  greyTint: string
}

export const defaultColors: Colors = {
  page: '#eef1f5',
  surface: '#ffffff',
  sunken: '#f7f9fb',
  line: '#dde3ea',
  lineControl: '#7d8c99',
  text: '#15232e',
  muted: '#4c5f6e',
  blue: '#2e86ab',
  blueText: '#186f91',
  blueTint: '#e3f0f8',
  red: '#e4572e',
  redText: '#ba3607',
  amber: '#f2a541',
  amberText: '#9a5700',
  amberTint: '#fdf0d9',
  greenText: '#3a7548',
  greenTint: '#e6f4e9',
  greyText: '#5c6a74',
  greyTint: '#eef1f5',
}

const tokenNames: Record<keyof Colors, string> = {
  page: 'page', surface: 'surface', sunken: 'surface-sunken', line: 'line', lineControl: 'line-control', text: 'text',
  muted: 'text-muted', blue: 'blue', blueText: 'blue-text', blueTint: 'blue-tint', red: 'red', redText: 'red-text',
  amber: 'amber', amberText: 'amber-text', amberTint: 'amber-tint', greenText: 'green-text', greenTint: 'green-tint',
  greyText: 'grey-text', greyTint: 'grey-tint',
}

/** colorsOfPage reads the tokens of the page, so that a change of tokens.css reaches the export. */
export function colorsOfPage(): Colors {
  const out = { ...defaultColors }
  if (typeof document === 'undefined') {
    return out
  }
  const css = getComputedStyle(document.documentElement)
  for (const [k, name] of Object.entries(tokenNames) as [keyof Colors, string][]) {
    const v = css.getPropertyValue(`--color-${name}`).trim()
    if (/^#[0-9a-fA-F]{6}$/.test(v)) {
      out[k] = v
    }
  }
  return out
}

export interface SvgText {
  t: (key: string, params?: Record<string, unknown>) => string
  te: (key: string) => boolean
}

export interface SvgOptions {
  /** The font of the UI (Inter, WOFF2) as base64; without it the system font draws. */
  font?: string
  colors?: Colors
  /** Lines of the footer, already in the language of the user. */
  footer: string[]
  /** The title of the document. */
  title: string
}

const MARGIN = 40
const HEADING = 44 // the name of a host above its graph
const BETWEEN = 56 // between two hosts
const FOOT_LINE = 18
const LEGEND = 26

/** esc makes text safe inside an element or an attribute. */
export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c] ?? c)
}

/** n writes a coordinate short. */
const n = (v: number) => (Number.isInteger(v) ? String(v) : v.toFixed(2).replace(/\.?0+$/, ''))

function icon(name: IconName, x: number, y: number, color: string, size = 16): string {
  return `<svg x="${n(x)}" y="${n(y)}" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="${color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="${paths[name]}"/></svg>`
}

/** globe draws the globe of GraphGlobe.vue at x, y. */
function globe(mode: 'direct' | 'proxy' | 'none', x: number, y: number, c: Colors): string {
  const tone = { direct: [c.greenText, c.greenTint], proxy: [c.amberText, c.amberTint], none: [c.greyText, c.greyTint] }[mode]
  const [line, face] = tone as [string, string]
  let s = `<g transform="translate(${n(x)} ${n(y)})"><circle cx="8" cy="8" r="6.4" fill="${face}" stroke="${line}" stroke-width="1.3"/>` +
    `<ellipse cx="8" cy="8" rx="2.7" ry="6.4" fill="none" stroke="${line}" stroke-width="1"/>` +
    `<path d="M1.8 8h12.4M2.9 4.8h10.2M2.9 11.2h10.2" fill="none" stroke="${line}" stroke-width="1"/>`
  if (mode === 'none') {
    s += `<path d="M2.6 13.4 13.4 2.6" stroke="${c.surface}" stroke-width="3.6" stroke-linecap="round"/>` +
      `<path d="M2.6 13.4 13.4 2.6" stroke="${c.redText}" stroke-width="1.8" stroke-linecap="round"/>`
  }
  if (mode === 'proxy') {
    s += `<circle cx="12.2" cy="12.2" r="3.9" fill="${line}" stroke="${c.surface}" stroke-width="1"/>` +
      `<path d="M12.2 14.3V10.3M10.6 11.8l1.6-1.6 1.6 1.6" fill="none" stroke="${c.surface}" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>`
  }
  return `${s}</g>`
}

const toneColor = (tone: string, c: Colors) =>
  ({ ok: c.greenText, warn: c.amberText, error: c.redText, quiet: c.greyText, info: c.greyText, muted: c.greyText })[tone] ?? c.greyText

function card(k: Card, txt: SvgText, c: Colors): string {
  const x = k.x
  const y = k.y
  const ct: GraphContainer = k.c
  let s = `<g><rect x="${n(x)}" y="${n(y)}" width="${CW}" height="${n(k.h)}" rx="8" fill="${c.surface}" stroke="${c.lineControl}" stroke-width="1.5"/>`
  const h = hatch(ct)
  if (h) {
    s += `<rect x="${n(x)}" y="${n(y)}" width="${CW}" height="${n(k.h)}" rx="8" fill="url(#hatch-${h})"/>`
  }
  s += `<text x="${n(x + 10)}" y="${n(y + 19)}" class="name">${esc(trunc(ct.name, nameChars(ct)))}</text>`
  const mark = reachMark(ct)
  if (mark) {
    s += icon(mark.icon, x + CW - 46, y + 6, toneColor(mark.tone, c))
  }
  s += globe(ct.outbound.mode, x + CW - 24, y + 6, c)
  s += `<circle cx="${n(x + 14)}" cy="${n(y + 33)}" r="4" fill="${toneColor(stateTone(ct.state, ct.health), c)}"/>`
  s += `<text x="${n(x + 24)}" y="${n(y + 37)}" class="meta">${esc(trunc(`${stateText(ct, txt.t, txt.te)} · ${ct.image}`, 36))}</text>`
  if (k.ports) {
    s += `<text x="${n(x + 10)}" y="${n(y + 56)}" class="meta">${esc(`⇄ ${trunc(k.ports, 34)}`)}</text>`
  }
  for (const chip of k.chips) {
    const cy = y + chipTop(k) + chip.line * 19
    s += `<rect x="${n(x + chip.x)}" y="${n(cy)}" width="${n(chip.w)}" height="16" rx="8" fill="${esc(chip.color)}"${chip.home ? ' fill-opacity="0.6"' : ''}/>` +
      `<text x="${n(x + chip.x + chip.w / 2)}" y="${n(cy + 12)}" text-anchor="middle" fill="${esc(chip.home ? '#1b1f27' : chip.text)}" class="chip">${esc(chip.label)}</text>`
  }
  return `${s}</g>`
}

/** graph draws one layout at its own coordinates. */
function graph(l: Layout, txt: SvgText, c: Colors): string {
  const out: string[] = []
  if (l.cloud) {
    const cl = l.cloud
    const dash = cl.forwarded ? ' stroke-dasharray="6 4"' : ''
    out.push(`<path d="${cloudPath(cl)}" fill="${c.blueTint}" stroke="${c.blue}" stroke-width="1.8"${dash}/>`)
    out.push(icon('globe', cl.x + cl.w / 2 - 38, cl.y + cl.h * 0.42, c.blueText))
    out.push(`<text x="${n(cl.x + cl.w / 2 + 8)}" y="${n(cl.y + cl.h * 0.42 + 12)}" text-anchor="middle" class="cloud">${esc(txt.t('graph.cloud.name'))}</text>`)
  }
  for (const cl of l.clusters.filter((x) => x.framed)) {
    out.push(`<rect x="${n(cl.x)}" y="${n(cl.y)}" width="${n(cl.w)}" height="${n(cl.h)}" rx="14" fill="${c.sunken}" stroke="${c.lineControl}" stroke-width="1.5"/>`)
    out.push(`<text x="${n(cl.x + 12)}" y="${n(cl.y + 20)}" class="frame">${esc(trunc(cl.project, 48))}</text>`)
  }
  for (const b of l.boxes) {
    if (b.kind === 'node') {
      out.push(`<rect x="${n(b.x)}" y="${n(b.y)}" width="${n(b.w)}" height="${n(b.h)}" rx="${n(b.h / 2)}" fill="${esc(b.net?.color ?? c.greyText)}"/>`)
      out.push(`<text x="${n(b.x + b.w / 2)}" y="${n(b.y + b.h / 2 + 4)}" text-anchor="middle" fill="${esc(b.net?.text_color ?? c.surface)}" class="box">${esc(trunc(b.title, 40))}</text>`)
      continue
    }
    const fill = b.kind === 'hub' || b.kind === 'sub' ? tint(b.net?.color ?? '#8a8f98') : b.kind === 'gate' ? c.blueTint : c.surface
    const dash = b.kind === 'gate' ? ' stroke-dasharray="2 4"' : b.kind === 'sub' ? ' stroke-dasharray="6 4"' : ''
    out.push(`<rect x="${n(b.x)}" y="${n(b.y)}" width="${n(b.w)}" height="${n(b.h)}" rx="10" fill="${esc(fill)}" stroke="${esc(boxStroke(b))}" stroke-width="1.5"${dash}/>`)
    if (b.title) {
      out.push(`<circle cx="${n(b.x + 16)}" cy="${n(b.y + 17)}" r="5" fill="${esc(b.net?.color ?? c.greyText)}"/>`)
      const title = trunc(b.kind === 'sub' ? `${b.title} · ${b.project}` : b.title, Math.max(12, Math.floor(b.w / 7.5)))
      out.push(`<text x="${n(b.x + 27)}" y="${n(b.y + 21)}" class="box">${esc(title)}</text>`)
    }
    if (b.net && b.net.subnets.length && b.kind !== 'gate') {
      out.push(`<text x="${n(b.x + 12)}" y="${n(b.y + b.h - 6)}" class="subnet">${esc(b.net.subnets.join(' · '))}</text>`)
    }
  }
  for (const r of l.borders) {
    out.push(`<rect x="${n(r.x)}" y="${n(r.y)}" width="${n(r.w)}" height="${n(r.h)}" rx="12" fill="none" stroke="${esc(r.net.color)}" stroke-width="2" stroke-dasharray="6 4"/>`)
    out.push(`<text x="${n(r.x + r.w / 2)}" y="${n(r.y + r.h + 11)}" text-anchor="middle" fill="${esc(r.net.color)}" class="box">${esc(trunc(r.net.name, 34))}</text>`)
  }
  for (const link of l.links) {
    if (link.heavy || link.pts.length < 2) {
      continue
    }
    const dash = { secondary: ' stroke-dasharray="7 4"', node: ' stroke-dasharray="2 3"', shares: ' stroke-dasharray="1 3" stroke-linecap="round"' }[link.kind as 'secondary' | 'node' | 'shares'] ?? ''
    out.push(`<path d="${roundedPath(link.pts)}" fill="none" stroke="${esc(link.net?.color ?? '#595e64')}" stroke-width="2"${dash}/>`)
  }
  for (const link of l.cloud?.links ?? []) {
    out.push(`<path d="${roundedPath(link.pts)}" fill="none" stroke="${c.blue}" stroke-width="2"${l.cloud?.forwarded ? ' stroke-dasharray="6 4"' : ''}/>`)
  }
  for (const k of l.cards) {
    out.push(card(k, txt, c))
  }
  return out.join('')
}

function fontFace(font?: string): string {
  if (!font) {
    return ''
  }
  return `@font-face{font-family:Inter;font-style:normal;font-weight:100 900;src:url(data:font/woff2;base64,${font}) format("woff2")}`
}

/**
 * renderSVG draws the hosts of the data set into one picture, one below the other, each with
 * its name; the footer says where it comes from and, anonymised, that names and addresses are
 * replaced (6.17).
 */
export function renderSVG(data: ExportData, hosts: ExportHost[], txt: SvgText, opt: SvgOptions): Picture {
  const c = opt.colors ?? defaultColors
  const blocks: { h: ExportHost; l: Layout; y: number }[] = []
  let y = MARGIN
  let width = 480
  for (const h of hosts) {
    const l = build(graphPage(data, h))
    blocks.push({ h, l, y })
    width = Math.max(width, l.width + 2 * MARGIN)
    y += HEADING + (l.cards.length ? l.height : 30) + BETWEEN
  }
  y += -BETWEEN + MARGIN / 2
  const legendY = y
  y += LEGEND + 8
  const footY = y
  const height = footY + opt.footer.length * FOOT_LINE + MARGIN / 2

  const body: string[] = []
  for (const { h, l, y: top } of blocks) {
    const sub = h.site ? ` · ${h.site}` : ''
    body.push(`<text x="${MARGIN}" y="${top + 24}" class="host">${esc(h.name)}<tspan class="site">${esc(sub)}</tspan></text>`)
    if (!l.cards.length) {
      body.push(`<text x="${MARGIN}" y="${top + HEADING + 18}" class="meta">${esc(txt.t('graph.empty'))}</text>`)
      continue
    }
    body.push(`<g transform="translate(${MARGIN} ${top + HEADING})">${graph(l, txt, c)}</g>`)
  }
  // The legend of the globes and of the hatches, as on the page.
  let lx = MARGIN
  const legend: string[] = []
  const item = (mark: string, label: string) => {
    legend.push(mark, `<text x="${n(lx + 22)}" y="${n(legendY + 12)}" class="meta">${esc(label)}</text>`)
    lx += 22 + label.length * 6.2 + 18
  }
  for (const mode of ['direct', 'proxy', 'none'] as const) {
    const at = lx
    item(globe(mode, at, legendY, c), txt.t(`graph.legend.${mode}`))
  }
  const all = blocks.flatMap((b) => b.l.cards)
  for (const h of ['far', 'near'] as const) {
    if (all.some((k) => hatch(k.c) === h)) {
      const at = lx
      item(`<rect x="${n(at + 0.5)}" y="${n(legendY + 0.5)}" width="15" height="15" rx="3" fill="url(#hatch-${h})" stroke="${c.lineControl}"/>`,
        txt.t(h === 'far' ? 'graph.legend.openFar' : 'graph.legend.openNear'))
    }
  }
  const foot = opt.footer.map((line, i) => `<text x="${MARGIN}" y="${footY + 12 + i * FOOT_LINE}" class="${i === 0 ? 'foot strong' : 'foot'}">${esc(line)}</text>`)

  const style = `${fontFace(opt.font)}text{font-family:Inter,system-ui,-apple-system,"Segoe UI",Roboto,Arial,sans-serif;fill:${c.text}}` +
    `.host{font-size:20px;font-weight:700}.site{font-weight:400;fill:${c.muted}}.frame{font-size:13px;font-weight:700}` +
    `.box{font-size:12px;font-weight:600}.subnet{font-size:10px;fill:${c.muted}}.name{font-size:13px;font-weight:700}` +
    `.meta{font-size:11px;fill:${c.muted}}.chip{font-size:11px;font-weight:600}.cloud{font-size:14px;font-weight:700;fill:${c.blueText}}` +
    `.foot{font-size:12px;fill:${c.muted}}.strong{font-weight:700;fill:${c.text}}`
  const defs = `<pattern id="hatch-far" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="3" height="8" fill="${c.red}" fill-opacity="0.28"/></pattern>` +
    `<pattern id="hatch-near" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="2" height="8" fill="${c.amber}" fill-opacity="0.35"/></pattern>`
  const w = Math.ceil(width)
  const hgt = Math.ceil(height)
  const svg = `<?xml version="1.0" encoding="UTF-8"?>\n` +
    `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${hgt}" viewBox="0 0 ${w} ${hgt}" role="img">` +
    `<title>${esc(opt.title)}</title><style>${style}</style><defs>${defs}</defs>` +
    `<rect width="100%" height="100%" fill="${c.surface}"/>${body.join('')}${legend.join('')}${foot.join('')}</svg>\n`
  return { svg, width: w, height: hgt }
}
