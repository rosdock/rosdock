// Layout of the graph of one host (prompt 2.1, D-79, D-101): pure functions, drawn by
// HostGraph.vue. The server says purpose, hub and colour of each network; this module only
// places things.
//
// The model: every container has a home network, the box it stands in. Boxes of one Compose
// project form a stack, framed, with its hub boxes beside its main box. An empty hub network
// whose members (besides its hub and the entries) all belong to one stack is drawn as a tight
// border around those cards; otherwise hub networks are lines from the hub, and a hub network
// without a hub is a small node with lines to its members (D-67: no hub is guessed). Entries
// stand in a row at the top, stacks with a hub below them, the rest in rows below. Lines run
// at right angles: up into the channel above their row, in their purpose's lane to a free gap,
// through the gap to the channel above the target row, and down into the target. Where lines
// need more room than there is, channels and gaps grow; lines never cross other stacks.
import type { GraphContainer, GraphNetwork, GraphPage } from './view'

// Sizes in SVG units.
export const CW = 232 // card width
const GAP = 20 // between cards
const PAD = 16 // inside a box
const HEAD = 34 // head line of a box
const SUBLINE = 16 // subnet line at the bottom of a box
const FP = 12 // inside a stack frame
const FH = 30 // head line of a stack frame
const SIDE_GAP = 70 // between the boxes of a stack
const CL_GAP = 90 // between stacks
const TIGHT = 8 // border around cards
const CHIP_H = 19
const SEP = 6 // between parallel lines
const TRACK = 5 // between tracks of one lane
const LANE_GAP = 6 // between lanes in a channel
const CHAN_PAD = 16 // above and below the tracks of a channel
const CHAN_MIN = 44
const NODE_H = 30
const CLOUD_W = 180 // the internet cloud
const CLOUD_H = 56
const CLOUD_GAP = 48 // from the cloud down to the first row

export type BoxKind = 'stack' | 'system' | 'host' | 'hub' | 'sub' | 'gate' | 'none' | 'node'

export interface Chip {
  net: string
  label: string
  color: string
  text: string
  x: number
  line: number
  w: number
  home: boolean
  toggle?: 'more' | 'less'
}

export interface Card {
  type: 'card'
  c: GraphContainer
  box: Box
  x: number
  y: number
  h: number
  chips: Chip[]
  collapsible: boolean
  ports: string
  border: Border | null
}

export interface Box {
  type: 'box'
  key: string
  kind: BoxKind
  title: string
  net: GraphNetwork | null
  project: string
  members: Card[]
  borders: Border[]
  cols: number
  rows: number
  rowH: number
  x: number
  y: number
  w: number
  h: number
  row: number
  cluster: Cluster | null
}

/** A tight border: an empty hub network around the cards of one stack (D-79). */
export interface Border {
  type: 'border'
  net: GraphNetwork
  cards: Card[]
  host: Box
  x: number
  y: number
  w: number
  h: number
}

export interface Cluster {
  project: string
  framed: boolean
  main: Box
  side: Box[]
  x: number
  y: number
  w: number
  h: number
  row: number
  gapR: number
}

export type End = Card | Box | Border

export interface Link {
  id: number
  from: End
  to: End
  net: GraphNetwork | null // null: a shared network namespace (network_mode container:)
  kind: 'hub' | 'secondary' | 'shares' | 'node'
  lane: number
  /** Hidden until one of its ends is selected (graph.lines_max_members). */
  heavy: boolean
  pts: [number, number][]
  /** x of the way through the rows between source and target, if the line needs one. */
  via: number | null
  label: { x: number; y: number; anchor: 'start' | 'end' } | null
}

/**
 * The internet cloud above the graph (D-66, A4.3.1), with a line down to each container in the
 * top row that the internet reaches: the reverse proxies, which stand there as entries, and
 * published ports there. A container lower down that the internet reaches directly keeps only
 * the mark on its card; a line to it would cross the stacks above it.
 */
export interface Cloud {
  x: number
  y: number
  w: number
  h: number
  /** inbound forwarded: only what a router forwards comes in. */
  forwarded: boolean
  links: { to: Card; pts: [number, number][] }[]
  /** Containers the internet reaches that have no line. */
  others: number
}

export interface Row {
  clusters: Cluster[]
  top: number
  bottom: number
  h: number
}

export interface Layout {
  cards: Card[]
  boxes: Box[]
  borders: Border[]
  clusters: Cluster[]
  links: Link[]
  rows: Row[]
  width: number
  height: number
  lanes: number
  cloud: Cloud | null
  /** Lines not drawn: a host with more than MAX_LINKS lines gets none (the data come from
   *  Docker of the host, TB6: up to 10 000 containers in 64 networks each). */
  dropped: number
}

/** The most lines the graph routes; about half a second in a browser. */
export const MAX_LINKS = 4000

export interface Options {
  /** Containers whose chips are unfolded. */
  expanded?: ReadonlySet<string>
}

const isHub = (n: GraphNetwork | undefined) => !!n && n.purpose !== 'stack' && n.purpose !== 'host' && n.purpose !== 'system'
const isStackNet = (n: GraphNetwork | undefined) => !!n && (n.purpose === 'stack' || n.purpose === 'system')
const isEntry = (c: GraphContainer) => c.role === 'entry'
const byName = (a: { name: string }, b: { name: string }) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)
const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0)

/**
 * intoView is how far a span of the screen, at pos with size, has to move to lie within room,
 * pad from both ends: as little as it can, and to the start when it does not fit.
 */
export function intoView(pos: number, size: number, room: number, pad: number): number {
  if (size > room - 2 * pad || pos < pad) {
    return pad - pos
  }
  return Math.min(0, room - pad - (pos + size))
}

/** trunc shortens a label to n characters. */
export function trunc(s: string, n: number): string {
  return s.length > n ? `${s.slice(0, n - 1)}…` : s
}

/** chipWidth estimates the width of a chip at 11 px. */
const chipWidth = (label: string) => label.length * 6.1 + 12

/** portText lists the published ports of a container. */
export function portText(c: GraphContainer): string {
  const seen = new Set<string>()
  for (const p of c.ports) {
    if (p.host_port) {
      seen.add(`${p.host_port}→${p.port}${p.proto === 'tcp' ? '' : `/${p.proto}`}`)
    }
  }
  return [...seen].join(' ')
}

interface Ctx {
  nets: Map<string, GraphNetwork>
  members: Map<string, GraphContainer[]>
  /** inProject counts the members of a network per stack, keyed by inKey. */
  inProject: Map<string, number>
  purposeIndex: Map<string, number>
  lanes: number
}

function laneOf(ctx: Ctx, net: GraphNetwork | null): number {
  if (!net) {
    return ctx.lanes - 1
  }
  return ctx.purposeIndex.get(net.purpose) ?? ctx.lanes - 2
}

const inKey = (network: string, project: string) => `${network}\u0000${project}`

/** homeOf is the key of the box a container stands in. */
function homeOf(c: GraphContainer, ctx: Ctx): string {
  const nets = c.networks.map((e) => ctx.nets.get(e.network)).filter((n): n is GraphNetwork => !!n)
  const stack = nets.filter(isStackNet)
  const project = c.project ?? ''
  if (stack.length) {
    const own =
      stack.find((n) => n.project && n.project === project) ??
      stack.find((n) => project && n.name === project) ??
      stack.find((n) => project && n.name.startsWith(project))
    if (own) {
      return own.name
    }
    // Counted once per layout, not on every comparison (A4.2 review).
    const same = (n: GraphNetwork) => (project ? (ctx.inProject.get(inKey(n.name, project)) ?? 0) : 0)
    const size = (n: GraphNetwork) => (ctx.members.get(n.name) ?? []).length
    return [...stack].sort((a, b) => same(b) - same(a) || size(a) - size(b) || byName(a, b))[0]?.name ?? 'none'
  }
  if (nets.some((n) => n.purpose === 'host')) {
    return 'host'
  }
  if (c.role === 'hub') {
    return `hub:${c.name}`
  }
  const hubs = nets.filter(isHub).sort((a, b) => (ctx.purposeIndex.get(a.purpose) ?? 0) - (ctx.purposeIndex.get(b.purpose) ?? 0) || byName(a, b))
  if (hubs.length) {
    const own = hubs.find((n) => n.project && n.project === project)
    if (own) {
      return own.name
    }
    const first = hubs[0] as GraphNetwork
    // The hub network of another stack: a part box in the container's own stack.
    return first.project && project ? `${first.name}@${project}` : first.name
  }
  if (c.shares) {
    return `shares:${c.shares}`
  }
  return project ? `none:${project}` : 'none'
}

function layoutChips(card: Card, ctx: Ctx, collapseAt: number, open: boolean) {
  const c = card.c
  const home = card.box.net?.name
  const names = c.networks.map((e) => e.network).sort((a, b) => Number(b === home) - Number(a === home) || cmp(a, b))
  const items = names.map((n) => {
    const net = ctx.nets.get(n)
    return { net: n, label: trunc(n, 28), color: net?.color ?? '#595e64', text: net?.text_color ?? '#ffffff', home: n === home }
  })
  const collapsible = c.role === 'hub' || items.length > collapseAt
  const max = CW - 8
  const chips: Chip[] = []
  let x = 10
  let line = 0
  for (let i = 0; i < items.length; i++) {
    const it = items[i] as (typeof items)[number]
    const w = chipWidth(it.label)
    if (collapsible && !open) {
      const rest = items.length - i
      const tw = chipWidth(`+${rest}`)
      if (x + w + (i < items.length - 1 ? tw + 4 : 0) > max) {
        chips.push({ net: '', label: `+${rest}`, color: '#1b1f27', text: '#ffffff', x, line, w: tw, home: false, toggle: 'more' })
        break
      }
    } else if (x + w > max && x > 10) {
      line++
      x = 10
    }
    chips.push({ ...it, x, line, w })
    x += w + 4
  }
  if (collapsible && open) {
    const tw = chipWidth('−')
    if (x + tw > max) {
      line++
      x = 10
    }
    chips.push({ net: '', label: '−', color: '#1b1f27', text: '#ffffff', x, line, w: tw, home: false, toggle: 'less' })
  }
  card.chips = chips
  card.collapsible = collapsible
  card.ports = portText(c)
  card.h = 46 + (card.ports ? 18 : 0) + (chips.length ? (line + 1) * CHIP_H + 4 : 0)
}

/** chipTop is the y of the first line of chips in a card. */
export const chipTop = (card: Card) => 46 + (card.ports ? 18 : 0)

function newBox(key: string, kind: BoxKind, title: string, net: GraphNetwork | null, project: string): Box {
  return { type: 'box', key, kind, title, net, project, members: [], borders: [], cols: 1, rows: 1, rowH: 64, x: 0, y: 0, w: 0, h: 0, row: 0, cluster: null }
}

/** pushTo appends v to the list of k in m: in place, as lists may hold thousands of entries. */
function pushTo<K, V>(m: Map<K, V[]>, k: K, v: V) {
  const list = m.get(k)
  if (list) {
    list.push(v)
  } else {
    m.set(k, [v])
  }
}

/** build lays out the graph of a host. */
export function build(page: GraphPage, opts: Options = {}): Layout {
  const expanded = opts.expanded ?? new Set<string>()
  const purposeIndex = new Map(page.purposes.map((p, i) => [p.name, i]))
  const ctx: Ctx = {
    nets: new Map(page.networks.map((n) => [n.name, n])),
    members: new Map(),
    inProject: new Map(),
    purposeIndex,
    lanes: page.purposes.length + 2, // the purposes, then stack networks, then shared namespaces
  }
  for (const c of page.containers) {
    for (const e of c.networks) {
      pushTo(ctx.members, e.network, c)
      if (c.project) {
        const k = inKey(e.network, c.project)
        ctx.inProject.set(k, (ctx.inProject.get(k) ?? 0) + 1)
      }
    }
  }
  const containers = [...page.containers].sort(byName)
  const byContainer = new Map(containers.map((c) => [c.name, c]))

  // Homes, with shared namespaces following the container they share.
  const home = new Map(containers.map((c) => [c.name, homeOf(c, ctx)]))
  for (const [name, h] of home) {
    if (h.startsWith('shares:')) {
      const other = h.slice(7)
      const c = byContainer.get(name)
      const oh = home.get(other)
      home.set(name, oh && !oh.startsWith('shares:') ? oh : c?.project ? `none:${c.project}` : 'none')
    }
  }
  // Entries stand at the top, unless their home belongs to their own stack alone.
  const groups = new Map<string, GraphContainer[]>()
  for (const c of containers) {
    const h = home.get(c.name) as string
    pushTo(groups, h, c)
  }
  // Judged against the whole box, before any entry leaves it, so the order does not matter (A4.2 review).
  // The box belongs to one stack when all its containers have the same project; checked once
  // per box, not once per container (10 000 cards took 0.5 s for this alone).
  for (const [h, list] of [...groups]) {
    const all = [...list]
    const project = all[0]?.project
    const own = !!project && all.every((o) => o.project === project) && h !== 'none' && !h.startsWith('none:')
    for (const c of all) {
      if (isEntry(c) && !own) {
        list.splice(list.indexOf(c), 1)
        if (!list.length) {
          groups.delete(h)
        }
        pushTo(groups, 'gate', c)
      }
    }
  }

  const boxes: Box[] = []
  const boxByKey = new Map<string, Box>()
  const cards: Card[] = []
  const cardByName = new Map<string, Card>()
  for (const [key, list] of groups) {
    const netName = key.includes('@') ? key.split('@')[0] : key
    const net = ctx.nets.get(netName ?? '') ?? null
    const projects = new Set(list.map((c) => c.project ?? ''))
    const project = key.includes('@') ? key.split('@')[1] ?? '' : projects.size === 1 ? ([...projects][0] ?? '') : ''
    let kind: BoxKind = 'none'
    let title = net?.name ?? ''
    if (key === 'gate' || key.startsWith('hub:')) {
      kind = 'gate'
      title = ''
    } else if (key.includes('@')) {
      kind = 'sub'
    } else if (net) {
      kind = net.purpose === 'host' ? 'host' : net.purpose === 'system' ? 'system' : isHub(net) ? 'hub' : 'stack'
    } else {
      title = ''
    }
    const box = newBox(key, kind, title, net, project)
    boxes.push(box)
    boxByKey.set(key, box)
    for (const c of list) {
      const card: Card = { type: 'card', c, box, x: 0, y: 0, h: 64, chips: [], collapsible: false, ports: '', border: null }
      cards.push(card)
      cardByName.set(c.name, card)
      box.members.push(card)
    }
  }
  for (const card of cards) {
    layoutChips(card, ctx, page.settings.collapse_networks_at, expanded.has(card.c.name))
  }

  // Empty hub networks: a tight border, or a node when there is no hub and no single stack.
  const borders: Border[] = []
  const borderOf = new Map<string, Border>()
  const nodeOf = new Map<string, Box>()
  const cand: { net: GraphNetwork; rest: Card[] }[] = []
  for (const net of page.networks) {
    if (!isHub(net) || boxByKey.has(net.name)) {
      continue
    }
    const members = (ctx.members.get(net.name) ?? []).map((c) => cardByName.get(c.name)).filter((k): k is Card => !!k)
    if (members.length < 2) {
      continue
    }
    const rest = members.filter((k) => k.c.name !== net.hub && !isEntry(k.c))
    const projects = new Set(rest.map((k) => k.c.project ?? ''))
    const hosts = new Set(rest.map((k) => k.box))
    if (rest.length && projects.size === 1 && rest[0]?.c.project && hosts.size === 1) {
      cand.push({ net, rest })
    } else if (!net.hub || !cardByName.has(net.hub)) {
      const node = newBox(`node:${net.name}`, 'node', net.name, net, '')
      boxes.push(node)
      nodeOf.set(net.name, node)
    }
  }
  const claimed = new Set<Card>()
  cand.sort(
    (a, b) => b.rest.length - a.rest.length || (purposeIndex.get(a.net.purpose) ?? 0) - (purposeIndex.get(b.net.purpose) ?? 0) || byName(a.net, b.net),
  )
  for (const { net, rest } of cand) {
    if (rest.some((k) => claimed.has(k))) {
      // A card belongs to one border at most; the network stays a line.
      if (!net.hub || !cardByName.has(net.hub)) {
        const node = newBox(`node:${net.name}`, 'node', net.name, net, '')
        boxes.push(node)
        nodeOf.set(net.name, node)
      }
      continue
    }
    const host = (rest[0] as Card).box
    const b: Border = { type: 'border', net, cards: rest, host, x: 0, y: 0, w: 0, h: 0 }
    rest.forEach((k) => {
      claimed.add(k)
      k.border = b
    })
    host.borders.push(b)
    borders.push(b)
    borderOf.set(net.name, b)
  }

  // Links.
  const links: Link[] = []
  const heavyAt = page.settings.lines_max_members
  const add = (from: End, to: End, net: GraphNetwork | null, kind: Link['kind']) => {
    const size = net ? (ctx.members.get(net.name) ?? []).length : 0
    links.push({ id: links.length, from, to, net, kind, lane: laneOf(ctx, net), heavy: heavyAt > 0 && size > heavyAt, pts: [], via: null, label: null })
  }
  for (const net of page.networks) {
    if (!isHub(net)) {
      continue
    }
    const members = (ctx.members.get(net.name) ?? []).map((c) => cardByName.get(c.name)).filter((k): k is Card => !!k)
    if (members.length < 2) {
      continue
    }
    const box = boxByKey.get(net.name)
    const border = borderOf.get(net.name)
    const node = nodeOf.get(net.name)
    const hub = net.hub ? cardByName.get(net.hub) : undefined
    for (const k of members) {
      if (box) {
        if (k.box !== box) {
          add(k, box, net, 'hub')
        }
      } else if (border) {
        if (k.border !== border) {
          add(k, border, net, 'hub')
        }
      } else if (node) {
        add(k, node, net, 'node')
      } else if (hub && k !== hub) {
        add(hub, k, net, 'hub')
      }
    }
  }
  for (const k of cards) {
    for (const e of k.c.networks) {
      const net = ctx.nets.get(e.network)
      if (!net || !isStackNet(net) || net.name === k.box.key) {
        continue
      }
      const target = boxByKey.get(net.name)
      if (target && target !== k.box) {
        add(k, target, net, 'secondary')
      }
    }
  }
  for (const k of cards) {
    const other = k.c.shares ? cardByName.get(k.c.shares) : undefined
    if (other) {
      add(k, other, null, 'shares')
    }
  }

  // Stacks: a main box, beside it the hub boxes and the other boxes of the same project.
  const clusters: Cluster[] = []
  const byProject = new Map<string, Cluster>()
  const rank = (b: Box) => (b.kind === 'gate' ? 0 : b.kind === 'stack' || b.kind === 'system' ? 1 : b.kind === 'none' || b.kind === 'host' ? 2 : 3)
  const mains = boxes
    .filter((b) => b.kind !== 'hub' && b.kind !== 'sub' && b.kind !== 'node')
    .sort((a, b) => rank(a) - rank(b) || b.members.length - a.members.length || cmp(a.key, b.key))
  for (const b of mains) {
    const p = b.kind === 'gate' ? '' : b.project
    const cl = p ? byProject.get(p) : undefined
    if (cl) {
      cl.side.push(b)
      continue
    }
    const nc: Cluster = { project: p, framed: !!p, main: b, side: [], x: 0, y: 0, w: 0, h: 0, row: 0, gapR: 0 }
    clusters.push(nc)
    if (p) {
      byProject.set(p, nc)
    }
  }
  for (const b of boxes.filter((x) => x.kind === 'hub' || x.kind === 'sub').sort((a, b) => cmp(a.key, b.key))) {
    const projects = b.kind === 'sub' ? new Set([b.project]) : new Set(b.members.map((k) => k.c.project ?? '').filter(Boolean))
    const cl = clusters.find((c) => c.project && projects.has(c.project))
    if (cl) {
      cl.side.unshift(b)
    } else {
      const nc: Cluster = { project: b.project, framed: !!b.project, main: b, side: [], x: 0, y: 0, w: 0, h: 0, row: 0, gapR: 0 }
      clusters.push(nc)
      if (b.project) {
        byProject.set(b.project, nc)
      }
    }
  }
  for (const b of boxes.filter((x) => x.kind === 'node')) {
    clusters.push({ project: '', framed: false, main: b, side: [], x: 0, y: 0, w: 0, h: 0, row: 0, gapR: 0 })
  }
  for (const cl of clusters) {
    for (const b of [cl.main, ...cl.side]) {
      b.cluster = cl
    }
  }

  let dropped = 0
  if (links.length > MAX_LINKS) {
    dropped = links.length
    links.length = 0
  }
  const out: Layout = { cards, boxes, borders, clusters, links, rows: [], width: 0, height: 0, lanes: ctx.lanes, cloud: null, dropped }
  arrange(out, ctx)
  out.cloud = cloudOf(out, page)
  return out
}

/** shiftY moves everything down by dy, to make room above. */
function shiftY(lay: Layout, dy: number) {
  for (const k of lay.cards) {
    k.y += dy
  }
  for (const b of lay.boxes) {
    b.y += dy
  }
  for (const r of lay.borders) {
    r.y += dy
  }
  for (const cl of lay.clusters) {
    cl.y += dy
  }
  for (const r of lay.rows) {
    r.top += dy
    r.bottom += dy
  }
  for (const l of lay.links) {
    l.pts = l.pts.map(([x, y]) => [x, y + dy])
    if (l.label) {
      l.label.y += dy
    }
  }
  lay.height += dy
}

/** cloudOf places the internet cloud above the top row, when the server asks for it. */
function cloudOf(lay: Layout, page: GraphPage): Cloud | null {
  if (!page.internet?.cloud || lay.cards.length === 0) {
    return null
  }
  const reached = lay.cards.filter((k) => k.c.reach?.cloud)
  // Only cards in the top row of the top row's boxes: below them stand other cards.
  const top = reached.filter((k) => k.box.row === 0 && k.y - k.box.y === HEAD)
  shiftY(lay, CLOUD_H + CLOUD_GAP)
  const xs = top.map((k) => k.x + CW / 2)
  const center = xs.length ? (Math.min(...xs) + Math.max(...xs)) / 2 : lay.width / 2
  lay.width = Math.max(lay.width, CLOUD_W)
  const x = Math.min(Math.max(0, center - CLOUD_W / 2), lay.width - CLOUD_W)
  const cx = x + CLOUD_W / 2
  const bus = CLOUD_H + CLOUD_GAP / 2
  return {
    x,
    y: 0,
    w: CLOUD_W,
    h: CLOUD_H,
    forwarded: page.internet.inbound === 'forwarded',
    links: top.map((k) => {
      const kx = k.x + CW / 2
      return { to: k, pts: simplify([[cx, CLOUD_H], [cx, bus], [kx, bus], [kx, k.y]]) }
    }),
    others: reached.length - top.length,
  }
}

// --- sizes and rows ----------------------------------------------------------

function sizeBox(b: Box) {
  const n = b.members.length
  b.rowH = Math.max(64, ...b.members.map((k) => k.h))
  if (b.kind === 'node') {
    b.w = Math.max(90, chipWidth(trunc(b.title, 40)) + 24)
    b.h = NODE_H
    return
  }
  if (b.kind === 'gate') {
    b.cols = Math.max(1, n)
    b.rows = 1
  } else {
    b.cols = Math.max(1, Math.min(n, Math.round(Math.sqrt(n * 1.2))))
    b.rows = Math.max(1, Math.ceil(n / b.cols))
  }
  if (b.borders.length) {
    // Each border takes a column of its own, from the right.
    b.cols = Math.max(b.cols, b.borders.length + (n > b.borders.reduce((s, x) => s + x.cards.length, 0) ? 1 : 0))
    b.rows = Math.max(b.rows, ...b.borders.map((x) => x.cards.length), Math.ceil(n / b.cols))
  }
  const gx = b.borders.length > 1 ? GAP + 2 * TIGHT : GAP
  b.w = PAD * 2 + b.cols * CW + (b.cols - 1) * gx
  b.h = HEAD + PAD + b.rows * b.rowH + (b.rows - 1) * (GAP + (b.borders.length ? TIGHT : 0)) + (b.net && b.kind !== 'gate' ? SUBLINE : 0)
}

function sizeCluster(cl: Cluster) {
  const fp = cl.framed ? FP : 0
  const fh = cl.framed ? FH : 0
  cl.w = 2 * fp + cl.main.w + cl.side.reduce((s, b) => s + SIDE_GAP + b.w, 0)
  cl.h = fh + fp + Math.max(cl.main.h, ...cl.side.map((b) => b.h))
}

/**
 * cardWeights are the sort weights of the cards in their box, in one pass over the lines
 * (not once per comparison, A4.2 review): 100 for each line to a side box of the card's own
 * stack, 10 for each line at the card.
 */
function cardWeights(links: Link[]): Map<Card, number> {
  const w = new Map<Card, number>()
  const add = (k: Card, n: number) => w.set(k, (w.get(k) ?? 0) + n)
  for (const l of links) {
    if (l.from.type === 'card') {
      add(l.from, 10)
      if (l.to.type === 'box' && l.from.box.cluster?.side.includes(l.to)) {
        add(l.from, 100)
      }
    }
    if (l.to.type === 'card' && l.to !== l.from) {
      add(l.to, 10)
    }
  }
  return w
}

function rowsOf(lay: Layout): Cluster[][] {
  const { clusters, links } = lay
  // The entries at the top: their own row, or the stack they stand in.
  const top =
    clusters.find((cl) => cl.main.kind === 'gate' && cl.main.key === 'gate') ??
    clusters.find((cl) => [cl.main, ...cl.side].some((b) => b.members.some((k) => isEntry(k.c))))
  const hubRow = clusters.filter((cl) => cl !== top && ([cl.main, ...cl.side].some((b) => b.members.some((k) => k.c.role === 'hub')) || cl.main.kind === 'node'))
  hubRow.sort((a, b) => cmp(a.main.key, b.main.key))
  // Lines from the entries into each stack, counted once (not once per comparison).
  const topLines = new Map<Cluster, number>()
  for (const l of links) {
    const to = l.to.type === 'box' ? l.to.cluster : l.to.type === 'card' ? l.to.box.cluster : null
    if (to && l.from.type === 'card' && isEntry(l.from.c)) {
      topLines.set(to, (topLines.get(to) ?? 0) + 1)
    }
  }
  const fromTop = (cl: Cluster) => topLines.get(cl) ?? 0
  const rest = clusters
    .filter((cl) => cl !== top && !hubRow.includes(cl))
    .sort((a, b) => fromTop(b) - fromTop(a) || b.side.length - a.side.length || b.w * b.h - a.w * a.h || cmp(a.main.key, b.main.key))
  const area = rest.reduce((s, cl) => s + (cl.w + CL_GAP) * (cl.h + 100), 0)
  const maxW = Math.max(Math.sqrt(area) * 1.9, top?.w ?? 0, ...rest.map((cl) => cl.w), hubRow.reduce((s, cl) => s + cl.w + CL_GAP, 0) - CL_GAP)
  const rows: Cluster[][] = []
  if (top) {
    rows.push([top])
  }
  if (hubRow.length) {
    rows.push(hubRow)
  }
  let row: Cluster[] = []
  let w = 0
  for (const cl of rest) {
    if (row.length && w + cl.w > maxW) {
      rows.push(row)
      row = []
      w = 0
    }
    row.push(cl)
    w += cl.w + CL_GAP
  }
  if (row.length) {
    rows.push(row)
  }
  return rows
}

/** placeX sets the x of clusters, boxes and cards and the rows' heights; y comes later. */
function placeX(lay: Layout, rows: Cluster[][]) {
  const widths = rows.map((r) => r.reduce((s, cl, i) => s + cl.w + (i < r.length - 1 ? CL_GAP + cl.gapR : 0), 0))
  const maxW = Math.max(0, ...widths)
  lay.width = maxW
  lay.rows = rows.map((r, ri) => {
    let x = (maxW - (widths[ri] ?? 0)) / 2
    for (const cl of r) {
      cl.row = ri
      cl.x = x
      const fp = cl.framed ? FP : 0
      let bx = x + fp
      for (const b of [cl.main, ...cl.side]) {
        b.x = bx
        b.row = ri
        bx += b.w + SIDE_GAP
      }
      x += cl.w + CL_GAP + cl.gapR
    }
    return { clusters: r, top: 0, bottom: 0, h: Math.max(...r.map((cl) => cl.h)) }
  })
}

/** placeCards puts the cards of a box into its slots, relative to the box. */
function placeCards(b: Box, weights: Map<Card, number>): Map<Card, [number, number]> {
  const out = new Map<Card, [number, number]>()
  const gx = b.borders.length > 1 ? GAP + 2 * TIGHT : GAP
  const gy = GAP + (b.borders.length ? TIGHT : 0)
  const slot = (col: number, row: number): [number, number] => [PAD + col * (CW + gx), HEAD + row * (b.rowH + gy)]
  const used = new Set<string>()
  b.borders.forEach((border, i) => {
    const col = b.cols - 1 - i
    border.cards.forEach((k, row) => {
      if (!out.has(k)) {
        out.set(k, slot(col, row))
        used.add(`${col}:${row}`)
      }
    })
  })
  const free: [number, number, number][] = []
  const center = b.kind === 'gate' ? (b.cols - 1) / 2 : 0
  const fixed = (col: number) => (col >= b.cols - b.borders.length ? 1 : 0)
  for (let row = 0; row < b.rows; row++) {
    for (let col = 0; col < b.cols; col++) {
      if (!used.has(`${col}:${row}`)) {
        free.push([col, row, Math.abs(col - center)])
      }
    }
  }
  free.sort((p, q) => fixed(p[0]) - fixed(q[0]) || p[1] - q[1] || p[2] - q[2] || p[0] - q[0])
  const prio = (k: Card) => (isEntry(k.c) ? -1000 : 0) - (weights.get(k) ?? 0)
  const rest = b.members.filter((k) => !out.has(k)).sort((p, q) => prio(p) - prio(q) || byName(p.c, q.c))
  rest.forEach((k, i) => {
    const s = free[i]
    out.set(k, s ? slot(s[0], s[1]) : slot(0, b.rows + i))
  })
  return out
}

// --- lines -------------------------------------------------------------------

interface Route {
  link: Link
  /** x where the line leaves its source towards the channel. */
  vx: number
  /** Left the card at its side first (a card below the top row of its box). */
  side: { x: number; dy: number } | null
  cs: number // channel above the source row (the row below for an entry)
  ct: number // channel above the target row
  xc: number // x of the way through the rows between
  tx: number // x where it enters the target
  /** Enters a card below the top row of its box at its side, coming down the gap beside it. */
  enter: { x: number; dy: number } | null
  down: boolean // leaves at the bottom (entries)
  direct: [number, number][] | null // a path inside one row, relative to the row's top
  key: string // lines with the same key share their way (same source, lane and target row)
}

const endRow = (e: End) => (e.type === 'card' ? e.box.row : e.type === 'border' ? e.host.row : e.row)
const endCluster = (e: End) => (e.type === 'card' ? e.box.cluster : e.type === 'border' ? e.host.cluster : e.cluster)
const endW = (e: End) => (e.type === 'card' ? CW : e.w)
const endName = (e: End) => (e.type === 'card' ? `c:${e.c.name}` : e.type === 'border' ? `r:${e.net.name}` : `b:${e.key}`)

/** freeSpans are the x ranges that cross rows r0..r1 outside every stack. */
function freeSpans(lay: Layout, r0: number, r1: number): [number, number][] {
  let free: [number, number][] = [[-1e6, 1e6]]
  for (let r = Math.max(0, r0); r <= Math.min(r1, lay.rows.length - 1); r++) {
    for (const cl of lay.rows[r]?.clusters ?? []) {
      const a = cl.x - 12
      const b = cl.x + cl.w + 12
      free = free.flatMap(([s, e]) => (b <= s || a >= e ? [[s, e] as [number, number]] : ([[s, a], [b, e]] as [number, number][]).filter(([u, v]) => v - u > 16)))
    }
  }
  return free
}

function routeOf(lay: Layout, l: Link, cardPos: Map<Card, [number, number]>): Route {
  const a = l.from
  const t = l.to
  const mid = (lay.lanes - 1) / 2
  const ra = endRow(a)
  const rt = endRow(t)
  const ax = a.x + endW(a) / 2 + (l.lane - mid) * Math.min(5, (endW(a) - 40) / Math.max(1, lay.lanes - 1))
  const tx = t.x + endW(t) / 2 + (l.lane - mid) * Math.min(t.type === 'box' ? 14 : 5, (endW(t) - 40) / Math.max(1, lay.lanes - 1))
  const route: Route = { link: l, vx: ax, side: null, cs: ra, ct: rt, xc: ax, tx, enter: null, down: false, direct: null, key: '' }
  // A shared namespace in one box stays in the box.
  if (l.kind === 'shares' && a.type === 'card' && t.type === 'card' && a.box === t.box) {
    const [, ay] = cardPos.get(a) ?? [0, 0]
    const [, ty] = cardPos.get(t) ?? [0, 0]
    const by = a.box.y
    const y0 = by + ay + 24
    const y1 = by + ty + 24
    if (Math.abs(a.x - t.x) < 1) {
      const x = a.x - PAD / 2
      route.direct = [
        [a.x, y0],
        [x, y0],
        [x, y1],
        [t.x, y1],
      ]
    } else {
      const right = t.x > a.x
      const x0 = right ? a.x + CW : a.x
      const x1 = right ? t.x : t.x + CW
      const xm = (x0 + x1) / 2
      route.direct = [
        [x0, y0],
        [xm, y0],
        [xm, y1],
        [x1, y1],
      ]
    }
    return route
  }
  // A neighbour box or a border in the same stack: straight across.
  if (t.type !== 'card' && a.type === 'card' && a.box.cluster === endCluster(t) && ra === rt) {
    const [, ay] = cardPos.get(a) ?? [0, 0]
    const y = a.box.y + ay + 30
    const ty = Math.max(t.y + 18, Math.min(t.y + t.h - 18, y))
    const right = t.x > a.x
    const x0 = right ? a.x + CW : a.x
    const x1 = right ? t.x : t.x + t.w
    const xm = (x0 + x1) / 2
    route.direct = [
      [x0, y],
      [xm, y],
      [xm, ty],
      [x1, ty],
    ]
    return route
  }
  const gate = a.type === 'card' && (a.box.kind === 'gate' || isEntry(a.c))
  route.down = gate && rt > ra
  route.cs = route.down ? ra + 1 : ra
  if (a.type === 'card' && !route.down) {
    const [cx, cy] = cardPos.get(a) ?? [0, 0]
    if (cy > HEAD + 2) {
      // Not in the top row of its box: out at the left, up in the gap between columns.
      route.side = { x: a.x - (cx > PAD + 1 ? GAP / 2 : PAD / 2) - 3 + slotOffset(cy, a.box) + Math.max(-1, Math.min(1, (l.lane - mid) * 0.4)), dy: 12 }
      route.vx = route.side.x
    }
  }
  if (t.type === 'card') {
    const [cx, cy] = cardPos.get(t) ?? [0, 0]
    if (cy > HEAD + 2) {
      // Not in the top row: down the gap left of it and in from the side.
      route.enter = { x: t.x - (cx > PAD + 1 ? GAP / 2 : PAD / 2) + 3 - slotOffset(cy, t.box) + Math.max(-1, Math.min(1, (l.lane - mid) * 0.4)), dy: 30 }
      route.tx = route.enter.x
    }
  }
  route.key = `${endName(a)}|${l.lane}|${route.ct}`
  return route
}

/** slotOffset sets the ways of cards in different rows of a column apart. */
function slotOffset(y: number, b: Box): number {
  const row = Math.round((y - HEAD) / (b.rowH + GAP))
  return ((row % 3) - 1) * 4
}

/** chooseGap picks the free x nearest to want for a way from channel cs to channel ct. */
function chooseGap(lay: Layout, cs: number, ct: number, want: number): { x: number; span: [number, number] } {
  const [r0, r1] = cs < ct ? [cs, ct - 1] : [ct, cs - 1]
  const spans = freeSpans(lay, r0, r1)
  let best: { x: number; span: [number, number] } = { x: want, span: [want - 1e6, want + 1e6] }
  let cost = Infinity
  for (const [a, b] of spans) {
    const x = Math.max(a + 12, Math.min(b - 12, want))
    const c = Math.abs(x - want)
    if (c < cost) {
      cost = c
      best = { x, span: [a, b] }
    }
  }
  return best
}

interface VSeg {
  route: Route
  lo: number // channel range it spans, as row indexes
  hi: number
  span: [number, number]
}

/** spreadDescents moves the ways through the rows apart: one slot per key, none overlapping. */
function spreadDescents(segs: VSeg[]): { widen: Map<string, number> } {
  const placed: { x: number; lo: number; hi: number; key: string }[] = []
  const byKey = new Map<string, number>()
  const widen = new Map<string, number>()
  segs.sort((p, q) => q.hi - q.lo - (p.hi - p.lo) || p.route.xc - q.route.xc || cmp(p.route.key, q.route.key))
  for (const s of segs) {
    const known = byKey.get(s.route.key)
    if (known !== undefined) {
      s.route.xc = known
      continue
    }
    const hits = (x: number) => placed.some((p) => p.key !== s.route.key && Math.abs(p.x - x) < SEP - 0.5 && p.lo <= s.hi && s.lo <= p.hi)
    const ok = (x: number) => x >= s.span[0] + 10 && x <= s.span[1] - 10
    let pick: number | null = null
    let fallback: number | null = null
    for (let k = 0; k < 400 && pick === null; k++) {
      const x = s.route.xc + (k % 2 ? 1 : -1) * Math.ceil(k / 2) * SEP
      if (hits(x)) {
        continue
      }
      fallback ??= x
      if (ok(x)) {
        pick = x
      }
    }
    const x = pick ?? fallback ?? s.route.xc
    if (pick === null) {
      widen.set(`${s.lo}:${Math.round(s.span[0])}`, (widen.get(`${s.lo}:${Math.round(s.span[0])}`) ?? 0) + SEP * 2)
    }
    s.route.xc = x
    byKey.set(s.route.key, x)
    placed.push({ x, lo: s.lo, hi: s.hi, key: s.route.key })
  }
  return { widen }
}

interface HSeg {
  route: Route
  chan: number
  x0: number
  x1: number
  which: 0 | 1 // the first or the second horizontal piece
  owner: string
  track: number
}

/** tracks gives the horizontal pieces of one channel and lane tracks, so that pieces of
 * different owners never lie on each other. */
function assignTracks(segs: HSeg[]): number {
  segs.sort((p, q) => p.x0 - q.x0 || cmp(p.owner, q.owner))
  const ends: { owner: string; x1: number }[][] = []
  const ownerTrack = new Map<string, number>()
  for (const s of segs) {
    let track = ownerTrack.get(s.owner)
    const fits = (t: number) => (ends[t] ?? []).every((e) => e.owner === s.owner || e.x1 + 4 < s.x0)
    if (track === undefined || !fits(track)) {
      track = 0
      while (!fits(track)) {
        track++
      }
    }
    s.track = track
    ownerTrack.set(s.owner, track)
    ;(ends[track] ??= []).push({ owner: s.owner, x1: s.x1 })
  }
  return ends.length
}

function arrange(lay: Layout, ctx: Ctx) {
  for (const k of lay.cards) {
    k.border = k.border ?? null
  }
  lay.boxes.forEach(sizeBox)
  lay.clusters.forEach(sizeCluster)
  const rows = rowsOf(lay)
  let routes: Route[] = []
  let cardPos = new Map<Card, [number, number]>()
  const weights = cardWeights(lay.links)
  for (let round = 0; round < 8; round++) {
    lay.clusters.forEach(sizeCluster)
    placeX(lay, rows)
    cardPos = new Map()
    for (const b of lay.boxes) {
      for (const [k, p] of placeCards(b, weights)) {
        cardPos.set(k, p)
        k.x = b.x + p[0]
      }
    }
    for (const border of lay.borders) {
      border.x = Math.min(...border.cards.map((k) => k.x)) - TIGHT
      border.w = Math.max(...border.cards.map((k) => k.x)) + CW + TIGHT - border.x
    }
    routes = lay.links.map((l) => routeOf(lay, l, cardPos))
    // Lines of one key share their way down: aim at the middle of source and targets.
    const groups = new Map<string, Route[]>()
    for (const r of routes) {
      if (!r.direct && r.cs !== r.ct) {
        const g = groups.get(r.key)
        if (g) {
          g.push(r)
        } else {
          groups.set(r.key, [r])
        }
      }
    }
    const segs: VSeg[] = []
    for (const g of groups.values()) {
      const first = g[0] as Route
      const want = (first.vx + g.reduce((s, r) => s + r.tx, 0) / g.length) / 2
      const { x, span } = chooseGap(lay, first.cs, first.ct, want)
      for (const r of g) {
        r.xc = x
        segs.push({ route: r, lo: Math.min(r.cs, r.ct), hi: Math.max(r.cs, r.ct), span })
      }
    }
    const { widen } = spreadDescents(segs)
    if (widen.size === 0 || round === 7) {
      break
    }
    // Too many ways through one gap: widen it and lay out again.
    let grew = false
    for (const [key, w] of widen) {
      const [lo, x] = key.split(':').map(Number)
      const row = lay.rows[lo ?? 0]
      const left = row?.clusters.filter((cl) => cl.x + cl.w <= (x ?? 0) + 13).at(-1)
      if (left) {
        left.gapR += w
        grew = true
      }
    }
    if (!grew) {
      break
    }
  }

  // Tracks in the channels.
  const lanes = ctx.lanes
  const hsegs: HSeg[] = []
  for (const r of routes) {
    if (r.direct) {
      continue
    }
    const own = r.key || `l${r.link.id}`
    if (r.cs === r.ct) {
      hsegs.push({ route: r, chan: r.cs, x0: Math.min(r.vx, r.tx), x1: Math.max(r.vx, r.tx), which: 0, owner: own, track: 0 })
    } else {
      hsegs.push({ route: r, chan: r.cs, x0: Math.min(r.vx, r.xc), x1: Math.max(r.vx, r.xc), which: 0, owner: own, track: 0 })
      hsegs.push({ route: r, chan: r.ct, x0: Math.min(r.xc, r.tx), x1: Math.max(r.xc, r.tx), which: 1, owner: own, track: 0 })
    }
  }
  const tracks = new Map<string, number>() // chan:lane → number of tracks
  const byChanLane = new Map<string, HSeg[]>()
  for (const s of hsegs) {
    const k = `${s.chan}:${s.route.link.lane}`
    pushTo(byChanLane, k, s)
  }
  for (const [k, list] of byChanLane) {
    tracks.set(k, assignTracks(list))
  }
  // Channel heights and the y of everything.
  const nChan = lay.rows.length + 1
  const laneTop: number[][] = []
  const chanH: number[] = []
  for (let c = 0; c < nChan; c++) {
    let y = CHAN_PAD
    const tops: number[] = []
    for (let lane = 0; lane < lanes; lane++) {
      tops.push(y)
      const n = tracks.get(`${c}:${lane}`) ?? 0
      if (n) {
        y += n * TRACK + LANE_GAP
      }
    }
    laneTop.push(tops)
    chanH.push(c === 0 && y === CHAN_PAD ? 0 : Math.max(CHAN_MIN, y + CHAN_PAD - LANE_GAP))
  }
  let y = chanH[0] ?? 0
  const chanY: number[] = [0]
  lay.rows.forEach((row, ri) => {
    row.top = y
    row.bottom = y + row.h
    for (const cl of row.clusters) {
      cl.y = y
      const off = cl.framed ? FH : 0
      for (const b of [cl.main, ...cl.side]) {
        b.y = y + off
      }
    }
    chanY[ri + 1] = row.bottom
    y = row.bottom + (chanH[ri + 1] ?? CHAN_MIN)
  })
  lay.height = Math.max(y, 1)
  for (const b of lay.boxes) {
    if (b.kind === 'node') {
      continue
    }
    for (const k of b.members) {
      const p = cardPos.get(k) ?? [PAD, HEAD]
      k.x = b.x + p[0]
      k.y = b.y + p[1]
    }
  }
  for (const border of lay.borders) {
    const xs = border.cards.map((k) => k.x)
    const ys = border.cards.map((k) => k.y)
    border.x = Math.min(...xs) - TIGHT
    border.y = Math.min(...ys) - TIGHT
    border.w = Math.max(...xs) + CW + TIGHT - border.x
    border.h = Math.max(...border.cards.map((k) => k.y + k.h)) + TIGHT - border.y
  }
  const yOf = (chan: number, lane: number, track: number) => {
    if (chan === 0) {
      return (chanH[0] ?? 0) - CHAN_PAD - ((laneTop[0]?.[lane] ?? 0) - CHAN_PAD) - track * TRACK
    }
    return (chanY[chan] ?? 0) + (laneTop[chan]?.[lane] ?? CHAN_PAD) + track * TRACK
  }
  const segOf = new Map<Route, HSeg[]>()
  for (const s of hsegs) {
    pushTo(segOf, s.route, s)
  }
  // Lines into one target with the same lane from different networks stand apart.
  const intoTarget = new Map<string, Link[]>()
  for (const r of routes) {
    if (!r.direct) {
      const k = `${endName(r.link.to)}|${r.link.lane}`
      const list = intoTarget.get(k) ?? []
      if (!list.some((l) => l.net?.name === r.link.net?.name)) {
        list.push(r.link)
      }
      intoTarget.set(k, list)
    }
  }
  for (const r of routes) {
    const l = r.link
    // Again with the final positions of source and target.
    const again = routeOf(lay, l, cardPos)
    if (again.direct) {
      l.pts = simplify(again.direct)
      const [x1, y1] = again.direct[again.direct.length - 1] as [number, number]
      const right = (again.direct[0]?.[0] ?? 0) < x1
      l.label = l.kind === 'shares' ? null : { x: right ? x1 - 4 : x1 + 4, y: y1 - 4, anchor: right ? 'end' : 'start' }
      continue
    }
    const k = `${endName(l.to)}|${l.lane}`
    const peers = intoTarget.get(k) ?? [l]
    const idx = Math.max(0, peers.findIndex((p) => p.net?.name === l.net?.name))
    const tx = again.enter ? again.tx : again.tx + (idx - (peers.length - 1) / 2) * SEP
    const vx = again.vx
    const segs = segOf.get(r) ?? []
    const h0 = segs.find((s) => s.which === 0)
    const h1 = segs.find((s) => s.which === 1)
    const a = l.from
    const start: [number, number][] = []
    if (r.down) {
      start.push([vx, a.y + a.h])
    } else if (again.side && a.type === 'card') {
      start.push([a.x, a.y + again.side.dy], [vx, a.y + again.side.dy])
    } else {
      start.push([vx, a.y])
    }
    const t = l.to
    const end: [number, number][] = again.enter && t.type === 'card' ? [[tx, t.y + again.enter.dy], [t.x, t.y + again.enter.dy]] : [[tx, t.y]]
    const y0 = yOf(r.cs, l.lane, h0?.track ?? 0)
    if (r.cs === r.ct) {
      l.pts = [...start, [vx, y0], [tx, y0], ...end]
    } else {
      const y1 = yOf(r.ct, l.lane, h1?.track ?? 0)
      l.pts = [...start, [vx, y0], [r.xc, y0], [r.xc, y1], [tx, y1], ...end]
      l.via = r.xc
    }
    l.pts = simplify(l.pts)
    const [ex, ey] = l.pts[l.pts.length - 1] as [number, number]
    // A line that comes in from the side has its label left of the end, outside the card.
    l.label = again.enter ? { x: ex - 4, y: ey - 4, anchor: 'end' } : { x: ex + 4, y: ey - 6, anchor: 'start' }
  }
}

/** simplify drops repeated points and points on a straight run. */
export function simplify(pts: [number, number][]): [number, number][] {
  const p = pts.filter((q, i) => i === 0 || q[0] !== pts[i - 1]?.[0] || q[1] !== pts[i - 1]?.[1])
  return p.filter((q, i) => {
    if (i === 0 || i === p.length - 1) {
      return true
    }
    const a = p[i - 1] as [number, number]
    const b = p[i + 1] as [number, number]
    return !((a[0] === q[0] && q[0] === b[0]) || (a[1] === q[1] && q[1] === b[1]))
  })
}

/** roundedPath draws points as a path with rounded corners. */
export function roundedPath(pts: [number, number][], r = 8): string {
  if (pts.length === 0) {
    return ''
  }
  const [s0, s1] = pts[0] as [number, number]
  let d = `M${s0},${s1}`
  for (let i = 1; i < pts.length - 1; i++) {
    const [x0, y0] = pts[i - 1] as [number, number]
    const [x1, y1] = pts[i] as [number, number]
    const [x2, y2] = pts[i + 1] as [number, number]
    const l1 = Math.hypot(x1 - x0, y1 - y0)
    const l2 = Math.hypot(x2 - x1, y2 - y1)
    const rr = Math.min(r, l1 / 2, l2 / 2)
    if (rr <= 0) {
      d += ` L${x1},${y1}`
      continue
    }
    d += ` L${x1 - ((x1 - x0) / l1) * rr},${y1 - ((y1 - y0) / l1) * rr} Q${x1},${y1} ${x1 + ((x2 - x1) / l2) * rr},${y1 + ((y2 - y1) / l2) * rr}`
  }
  const [e0, e1] = pts[pts.length - 1] as [number, number]
  return `${d} L${e0},${e1}`
}

// --- search and filter -----------------------------------------------------------

function ip4(s: string): number | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s)
  if (!m) {
    return null
  }
  const parts = m.slice(1).map(Number)
  if (parts.some((p) => p > 255)) {
    return null
  }
  return (((parts[0] ?? 0) << 24) | ((parts[1] ?? 0) << 16) | ((parts[2] ?? 0) << 8) | (parts[3] ?? 0)) >>> 0
}

/** inSubnet reports whether an IPv4 address lies in a subnet such as 10.20.3.0/24. */
export function inSubnet(addr: string, subnet: string): boolean {
  const [base = '', bits = ''] = subnet.split('/')
  const a = ip4(addr)
  const b = ip4(base)
  const n = Number(bits)
  // Without a prefix ("10.20.3.0") Number('') is 0, and every address would be in it.
  if (a === null || b === null || !/^\d{1,2}$/.test(bits) || n > 32) {
    return false
  }
  const mask = n === 0 ? 0 : (~0 << (32 - n)) >>> 0
  return (a & mask) === (b & mask)
}

/** matchesNetwork: a network matches by name, by the start of its subnet or by an address in it. */
export function matchesNetwork(n: GraphNetwork, q: string): boolean {
  const s = q.trim().toLowerCase()
  if (!s) {
    return false
  }
  return n.name.toLowerCase().includes(s) || n.subnets.some((sub) => sub.startsWith(s) || inSubnet(s, sub))
}

/** matchesContainer: by name, project, service, image or the start of one of its addresses. */
export function matchesContainer(c: GraphContainer, q: string): boolean {
  const s = q.trim().toLowerCase()
  if (!s) {
    return false
  }
  return (
    [c.name, c.project ?? '', c.service ?? '', c.image].some((v) => v.toLowerCase().includes(s)) ||
    c.networks.some((e) => [e.ipv4 ?? '', e.ipv6 ?? ''].some((ip) => ip !== '' && ip.split('/')[0]?.startsWith(s)))
  )
}

export type Filter = 'all' | 'running' | 'stopped' | 'unhealthy' | 'ports' | 'hubs'

/** filterMatch tells whether a container passes a filter of the toolbar. */
export function filterMatch(c: GraphContainer, f: Filter): boolean {
  switch (f) {
    case 'all':
      return true
    case 'running':
      return c.state === 'running'
    case 'stopped':
      return c.state !== 'running'
    case 'unhealthy':
      // As the tiles: only a running or paused container has a health that holds.
      return ((c.state === 'running' || c.state === 'paused') && c.health === 'unhealthy') || c.state === 'restarting' || c.state === 'dead'
    case 'ports':
      return portText(c) !== ''
    case 'hubs':
      return !!c.role
  }
}

/** touches tells whether a line belongs to a card: it starts or ends there, or at its box or border. */
export function touches(l: Link, k: Card): boolean {
  return l.from === k || l.to === k || (l.to.type === 'box' && l.to === k.box && l.net !== null && k.c.networks.some((e) => e.network === l.net?.name)) || (l.to.type === 'border' && l.to.cards.includes(k))
}
