import { describe, expect, it } from 'vitest'
import { build, CW, filterMatch, intoView, MAX_LINKS, inSubnet, matchesContainer, matchesNetwork, roundedPath, simplify, touches, type Card, type Layout, type Link } from './graph'
import type { GraphContainer, GraphNetwork, GraphPage, PurposeInfo } from './view'

// Fixtures: purposes, networks and containers as GET /api/hosts/{agent}/graph sends them.
const P = (name: string, cidr: string): PurposeInfo => ({ name, label: name, cidr, pattern: `{service}_${name}`, hub: 'traefik', color: '#06658e', text_color: '#ffffff' })
const N = (name: string, purpose: string, project = '', hub = ''): GraphNetwork => ({
  id: name,
  name,
  project: project || undefined,
  driver: 'bridge',
  subnets: [],
  purpose,
  hub: hub || undefined,
  color: '#123d93',
  color_source: 'auto',
  text_color: '#ffffff',
  members: [],
})
const C = (name: string, project: string, nets: string[], extra: Partial<GraphContainer> = {}): GraphContainer => ({
  id: name,
  name,
  project: project || undefined,
  image: 'img',
  state: 'running',
  networks: nets.map((n, i) => ({ network: n, ipv4: `10.0.${i}.${name.length}` })),
  ports: [],
  outbound: { mode: 'direct' },
  ...extra,
})

function page(networks: GraphNetwork[], containers: GraphContainer[], purposes = [P('web', '10.20.0.0/16'), P('mcp', '10.30.0.0/16')], settings = { collapse_networks_at: 10, lines_max_members: 0 }): GraphPage {
  for (const n of networks) {
    n.members = containers.filter((c) => c.networks.some((e) => e.network === n.name)).map((c) => c.name)
  }
  return { host: 'h', settings, palette: [], purposes, networks, containers, internet: { inbound: 'public', outbound: 'direct', inbound_set: false, cloud: false } }
}

/** A host like the ones the old version was tested with: a proxy, stacks with hub networks, a database. */
function sample(): GraphPage {
  const nets = [
    N('traefik_default', 'stack', 'traefik'),
    N('app_web', 'web', 'app', 'traefik'),
    N('blog_web', 'web', 'blog', 'traefik'),
    N('shop_web', 'web', 'shop', 'traefik'),
    N('shop_mcp', 'mcp', 'shop', 'traefik'),
    N('app_default', 'stack', 'app'),
    N('blog_default', 'stack', 'blog'),
    N('shop_default', 'stack', 'shop'),
    N('mon_default', 'stack', 'mon'),
    N('db_net', 'stack', 'db'),
  ]
  const ctrs = [
    C('traefik', 'traefik', ['traefik_default', 'app_web', 'blog_web', 'shop_web', 'shop_mcp'], { role: 'entry', ports: [{ port: 443, proto: 'tcp', host_port: 443 }] }),
    C('app-app', 'app', ['app_default', 'app_web', 'db_net']),
    C('app-worker', 'app', ['app_default']),
    C('blog-wp', 'blog', ['blog_default', 'blog_web', 'db_net']),
    C('blog-cache', 'blog', ['blog_default']),
    C('shop-front', 'shop', ['shop_default', 'shop_web']),
    C('shop-api', 'shop', ['shop_default', 'shop_web', 'shop_mcp', 'db_net']),
    C('shop-jobs', 'shop', ['shop_default']),
    C('mon-grafana', 'mon', ['mon_default']),
    C('mon-prom', 'mon', ['mon_default']),
    C('db', 'db', ['db_net']),
  ]
  return page(nets, ctrs)
}

const card = (lay: Layout, name: string) => lay.cards.find((k) => k.c.name === name) as Card
const overlaps = (a: { x: number; y: number; w: number; h: number }, b: { x: number; y: number; w: number; h: number }) =>
  a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
const rect = (k: Card) => ({ x: k.x, y: k.y, w: 232, h: k.h })

function segments(l: Link) {
  return l.pts.slice(0, -1).map((p, i) => [p, l.pts[i + 1] as [number, number]] as const)
}

describe('graph layout (D-79)', () => {
  it('no card overlaps another, no stack another', () => {
    const lay = build(sample())
    for (const a of lay.cards) {
      for (const b of lay.cards) {
        if (a !== b) {
          expect(overlaps(rect(a), rect(b)), `${a.c.name} and ${b.c.name}`).toBe(false)
        }
      }
    }
    for (const a of lay.clusters) {
      for (const b of lay.clusters) {
        if (a !== b) {
          expect(overlaps(a, b), `${a.main.key} and ${b.main.key}`).toBe(false)
        }
      }
    }
    for (const k of lay.cards) {
      const b = k.box
      expect(k.x >= b.x && k.x + 232 <= b.x + b.w && k.y >= b.y && k.y + k.h <= b.y + b.h, `${k.c.name} in its box`).toBe(true)
    }
  })

  it('an entry stands at the top: in its own stack when its home network belongs to that stack alone, else in a row of entries', () => {
    const lay = build(sample())
    expect(card(lay, 'traefik').box.kind).toBe('stack')
    expect(lay.rows[0]?.clusters.map((c) => c.project)).toEqual(['traefik'])
    const shared = sample()
    shared.containers.push(C('other', 'other', ['traefik_default']))
    const lay2 = build(shared)
    expect(card(lay2, 'traefik').box.kind).toBe('gate')
    expect(lay2.rows[0]?.clusters.map((c) => c.main.key)).toEqual(['gate'])
    // Two entries of two stacks in one box: both leave it, not only the first by name (A4.2 review).
    const two = page(
      [N('edge_default', 'stack', 'edge')],
      [C('a-proxy', 'a', ['edge_default'], { role: 'entry' }), C('b-proxy', 'b', ['edge_default'], { role: 'entry' })],
    )
    const lay3 = build(two)
    expect([card(lay3, 'a-proxy').box.kind, card(lay3, 'b-proxy').box.kind]).toEqual(['gate', 'gate'])
  })

  it('an empty hub network of one stack is a tight border around its cards; one border per network', () => {
    const lay = build(sample())
    const web = lay.borders.find((b) => b.net.name === 'shop_web')
    expect(web?.cards.map((k) => k.c.name).sort()).toEqual(['shop-api', 'shop-front'])
    // shop-api is in shop_web and shop_mcp: one border only, the larger network wins.
    expect(lay.borders.find((b) => b.net.name === 'shop_mcp')).toBeUndefined()
    expect(card(lay, 'shop-api').border).toBe(web)
    // The border's cards stand in one column, the border around them.
    expect(card(lay, 'shop-api').x).toBe(card(lay, 'shop-front').x)
    for (const k of web?.cards ?? []) {
      expect(k.x > (web?.x ?? 0) && k.y > (web?.y ?? 0) && k.x + 232 < (web?.x ?? 0) + (web?.w ?? 0)).toBe(true)
    }
    // The hub has a line to the border, the cards inside none.
    const toWeb = lay.links.filter((l) => l.net?.name === 'shop_web')
    expect(toWeb.map((l) => (l.from.type === 'card' ? l.from.c.name : ''))).toEqual(['traefik'])
    expect(toWeb[0]?.to).toBe(web)
  })

  it('several empty hub networks in one stack: each its own border, in its own column', () => {
    const p = page(
      [N('graf_default', 'stack', 'graf'), N('graf_web', 'web', 'graf', 'traefik'), N('graf_mcp', 'mcp', 'graf', 'traefik'), N('t', 'stack', 'traefik')],
      [
        C('traefik', 'traefik', ['t', 'graf_web', 'graf_mcp'], { role: 'entry' }),
        C('graf-ui', 'graf', ['graf_default', 'graf_web']),
        C('graf-mcp', 'graf', ['graf_default', 'graf_mcp']),
        C('graf-db', 'graf', ['graf_default']),
      ],
    )
    const lay = build(p)
    expect(lay.borders.map((b) => b.net.name).sort()).toEqual(['graf_mcp', 'graf_web'])
    const [a, b] = lay.borders
    expect(a && b && overlaps(a, b)).toBe(false)
    expect(card(lay, 'graf-ui').x).not.toBe(card(lay, 'graf-mcp').x)
  })

  it('a card in two empty hub networks of the same size: one border, by the order of the purposes', () => {
    const p = page(
      [N('x_default', 'stack', 'x'), N('x_mcp', 'mcp', 'x', 'traefik'), N('x_web', 'web', 'x', 'traefik'), N('t', 'stack', 'traefik')],
      [C('traefik', 'traefik', ['t', 'x_web', 'x_mcp'], { role: 'entry' }), C('x-app', 'x', ['x_default', 'x_web', 'x_mcp']), C('x-db', 'x', ['x_default'])],
    )
    const lay = build(p)
    expect(lay.borders.map((b) => b.net.name)).toEqual(['x_web'])
    // The other network stays a line from its hub.
    expect(lay.links.some((l) => l.net?.name === 'x_mcp' && l.from.type === 'card' && l.from.c.name === 'traefik' && l.to === card(lay, 'x-app'))).toBe(true)
  })

  it('a hub network with residents of its own is a box beside the stack', () => {
    const p = page(
      [N('auth_default', 'stack', 'auth'), N('auth_web', 'web', 'auth', 'traefik'), N('t', 'stack', 'traefik')],
      [
        C('traefik', 'traefik', ['t', 'auth_web'], { role: 'entry' }),
        C('auth-server', 'auth', ['auth_default', 'auth_web']),
        C('auth-outpost', 'auth', ['auth_web']),
        C('auth-db', 'auth', ['auth_default']),
      ],
    )
    const lay = build(p)
    const box = card(lay, 'auth-outpost').box
    expect(box.kind).toBe('hub')
    expect(box.cluster).toBe(card(lay, 'auth-db').box.cluster)
    expect(lay.links.some((l) => l.from === card(lay, 'auth-server') && l.to === box)).toBe(true)
  })

  it('the hub network of another stack: the card stays in its own stack', () => {
    const p = page(
      [N('loki_default', 'stack', 'loki'), N('loki_logs', 'web', 'loki', 'loki'), N('traefik_default', 'stack', 'traefik')],
      [
        C('loki', 'loki', ['loki_default', 'loki_logs'], { role: 'hub' }),
        C('traefik', 'traefik', ['traefik_default'], { role: 'entry' }),
        C('traefik-alloy', 'traefik', ['loki_logs']),
      ],
    )
    const lay = build(p)
    const alloy = card(lay, 'traefik-alloy')
    expect(alloy.box.kind).toBe('sub')
    expect(alloy.box.cluster?.project).toBe('traefik')
    expect(card(lay, 'loki').box.cluster?.project).toBe('loki')
  })

  it('a hub network without a hub is a node, not a guessed line (D-67)', () => {
    const p = page(
      [N('a_default', 'stack', 'a'), N('b_default', 'stack', 'b'), N('shared_web', 'web')],
      [C('a1', 'a', ['a_default', 'shared_web']), C('b1', 'b', ['b_default', 'shared_web'])],
    )
    const lay = build(p)
    const node = lay.boxes.find((b) => b.kind === 'node')
    expect(node?.title).toBe('shared_web')
    expect(lay.links.filter((l) => l.to === node).map((l) => (l.from.type === 'card' ? l.from.c.name : '')).sort()).toEqual(['a1', 'b1'])
  })

  it('lines of the same source and lane into the same target row share their way down', () => {
    const p = sample()
    // Two more rows of stacks below, so that lines from the entry need a way down.
    for (const x of ['k', 'l', 'm', 'n', 'o', 'q']) {
      p.networks.push(N(`${x}_default`, 'stack', x), N(`${x}_web`, 'web', x, 'traefik'))
      p.containers.push(C(`${x}-1`, x, [`${x}_default`, `${x}_web`]), C(`${x}-2`, x, [`${x}_default`]), C(`${x}-3`, x, [`${x}_default`]))
      ;(p.containers[0] as GraphContainer).networks.push({ network: `${x}_web` })
    }
    const lay = build(page(p.networks, p.containers))
    const traefik = card(lay, 'traefik')
    const down = lay.links.filter((l) => l.from === traefik && l.lane === 0 && l.via !== null)
    expect(down.length).toBeGreaterThan(1)
    const byRow = new Map<number, Set<number>>()
    for (const l of down) {
      const row = l.to.type === 'card' ? l.to.box.row : l.to.type === 'border' ? l.to.host.row : l.to.row
      byRow.set(row, (byRow.get(row) ?? new Set()).add(l.via ?? NaN))
    }
    for (const xs of byRow.values()) {
      expect(xs.size).toBe(1)
    }
  })

  it('no line runs through a stack it does not belong to', () => {
    // Many stacks and all purposes: the case where the old version needed more room.
    const purposes = ['p0', 'p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7'].map((n, i) => P(n, `10.${20 + i}.0.0/16`))
    const nets: GraphNetwork[] = [N('t', 'stack', 'traefik')]
    const ctrs: GraphContainer[] = []
    const hubNets: string[] = []
    for (let s = 0; s < 14; s++) {
      const proj = `s${s}`
      nets.push(N(`${proj}_default`, 'stack', proj))
      const pn = `${proj}_p${s % 8}`
      nets.push(N(pn, `p${s % 8}`, proj, 'traefik'))
      hubNets.push(pn)
      ctrs.push(C(`${proj}-a`, proj, [`${proj}_default`, pn, 'shared_db']), C(`${proj}-b`, proj, [`${proj}_default`]))
    }
    nets.push(N('shared_db', 'stack', 'db'))
    ctrs.push(C('db', 'db', ['shared_db']), C('traefik', 'traefik', ['t', ...hubNets], { role: 'entry' }))
    const lay = build(page(nets, ctrs, purposes))
    for (const l of lay.links) {
      const own = new Set([l.from.type === 'card' ? l.from.box.cluster : null, l.to.type === 'card' ? l.to.box.cluster : l.to.type === 'border' ? l.to.host.cluster : l.to.cluster])
      for (const [a, b] of segments(l)) {
        const r = { x: Math.min(a[0], b[0]), y: Math.min(a[1], b[1]), w: Math.abs(a[0] - b[0]) || 0.01, h: Math.abs(a[1] - b[1]) || 0.01 }
        for (const cl of lay.clusters) {
          if (!own.has(cl)) {
            expect(overlaps(r, { x: cl.x + 1, y: cl.y + 1, w: cl.w - 2, h: cl.h - 2 }), `${l.net?.name} through ${cl.main.key}`).toBe(false)
          }
        }
      }
    }
  })

  it('lines of different networks do not lie on each other', () => {
    const lay = build(sample())
    const segs = lay.links.flatMap((l) => segments(l).map(([a, b]) => ({ l, a, b })))
    for (const s of segs) {
      for (const o of segs) {
        if (s.l === o.l || s.l.net?.name === o.l.net?.name || (s.l.from === o.l.from && s.l.lane === o.l.lane)) {
          continue
        }
        if (s.a[0] === s.b[0] && o.a[0] === o.b[0] && Math.abs(s.a[0] - o.a[0]) < 1) {
          const [s0, s1] = [Math.min(s.a[1], s.b[1]), Math.max(s.a[1], s.b[1])]
          const [o0, o1] = [Math.min(o.a[1], o.b[1]), Math.max(o.a[1], o.b[1])]
          expect(Math.min(s1, o1) - Math.max(s0, o0) <= 1, `${s.l.net?.name} on ${o.l.net?.name}`).toBe(true)
        }
        if (s.a[1] === s.b[1] && o.a[1] === o.b[1] && Math.abs(s.a[1] - o.a[1]) < 1) {
          const [s0, s1] = [Math.min(s.a[0], s.b[0]), Math.max(s.a[0], s.b[0])]
          const [o0, o1] = [Math.min(o.a[0], o.b[0]), Math.max(o.a[0], o.b[0])]
          expect(Math.min(s1, o1) - Math.max(s0, o0) <= 1, `${s.l.net?.name} on ${o.l.net?.name}`).toBe(true)
        }
      }
    }
  })

  it('a shared network namespace in the same box stays in the box', () => {
    const p = page([N('vpn_default', 'stack', 'vpn')], [C('vpn', 'vpn', ['vpn_default']), C('vpn-app', 'vpn', [], { shares: 'vpn', network_mode: 'container:vpn' })])
    const lay = build(p)
    expect(card(lay, 'vpn-app').box).toBe(card(lay, 'vpn').box)
    const l = lay.links.find((x) => x.kind === 'shares')
    const box = card(lay, 'vpn').box
    for (const [x, y] of l?.pts ?? []) {
      expect(x >= box.x && x <= box.x + box.w && y >= box.y && y <= box.y + box.h).toBe(true)
    }
    expect(l?.label).toBeNull()
  })

  it('a line into a card below the top row comes in from the left, its label left of the end', () => {
    const p = page(
      [N('t', 'stack', 'traefik'), N('big_default', 'stack', 'big'), ...['a', 'b', 'c', 'd', 'e'].map((x) => N(`big${x}_web`, 'web', 'big', 'traefik'))],
      [
        C('traefik', 'traefik', ['t', 'biga_web', 'bigb_web', 'bigc_web', 'bigd_web', 'bige_web'], { role: 'entry' }),
        ...['a', 'b', 'c', 'd', 'e'].map((x) => C(`big-${x}`, 'big', ['big_default', `big${x}_web`])),
        C('other', 'other', ['big_default', 'bige_web']),
      ],
    )
    const lay = build(p)
    const lower = lay.links.find((l) => l.to.type === 'card' && l.to.y > l.to.box.y + 40)
    expect(lower).toBeDefined()
    if (lower && lower.to.type === 'card') {
      const [x, y] = lower.pts[lower.pts.length - 1] as [number, number]
      const before = lower.pts[lower.pts.length - 2] as [number, number]
      expect(x).toBe(lower.to.x)
      expect(before[1]).toBe(y) // horizontal into the card
      expect(lower.label?.anchor).toBe('end')
      expect((lower.label?.x ?? Infinity) < lower.to.x).toBe(true)
    }
  })

  it('folds the chips of a card with many networks, unfolds on request', () => {
    const nets = Array.from({ length: 6 }, (_, i) => N(`network-with-a-long-name-${i}`, 'stack', 'x'))
    const p = page(nets, [C('many', 'x', nets.map((n) => n.name))], [], { collapse_networks_at: 3, lines_max_members: 0 })
    const folded = build(p)
    expect(card(folded, 'many').chips.at(-1)?.toggle).toBe('more')
    const open = build(p, { expanded: new Set(['many']) })
    expect(card(open, 'many').chips.at(-1)?.toggle).toBe('less')
    expect(card(open, 'many').chips.filter((c) => !c.toggle)).toHaveLength(6)
    expect(card(open, 'many').h).toBeGreaterThan(card(folded, 'many').h)
  })

  it('chips carry the colour and the text colour the server chose', () => {
    const p = page([{ ...N('dark', 'stack', 'x'), color: '#d9d9d9', text_color: '#1b1f27' }], [C('c', 'x', ['dark'])], [])
    const chip = card(build(p), 'c').chips[0]
    expect(chip).toMatchObject({ net: 'dark', color: '#d9d9d9', text: '#1b1f27', home: true })
  })

  it('lines to networks with many members are marked heavy (graph.lines_max_members)', () => {
    const p = sample()
    p.settings.lines_max_members = 3
    const lay = build(p)
    expect(lay.links.filter((l) => l.net?.name === 'db_net').every((l) => l.heavy)).toBe(true)
    expect(lay.links.filter((l) => l.net?.name === 'shop_web').every((l) => !l.heavy)).toBe(true)
  })

  it('draws no lines above MAX_LINKS: the data come from the host (TB6)', () => {
    const nets: GraphNetwork[] = [N('t', 'stack', 'traefik')]
    const ctrs: GraphContainer[] = []
    const hubs: string[] = []
    for (let s = 0; s < 120; s++) {
      nets.push(N(`s${s}_default`, 'stack', `s${s}`), N(`s${s}_web`, 'web', `s${s}`, 'traefik'))
      hubs.push(`s${s}_web`)
    }
    for (let s = 0; s < 120; s++) {
      // every container in 40 hub networks: 4 800 lines
      ctrs.push(C(`s${s}-a`, `s${s}`, [`s${s}_default`, ...hubs.slice(0, 40)]))
    }
    ctrs.push(C('traefik', 'traefik', ['t', ...hubs], { role: 'entry' }))
    const start = performance.now()
    const lay = build(page(nets, ctrs))
    expect(performance.now() - start).toBeLessThan(5000)
    expect(lay.dropped).toBeGreaterThan(MAX_LINKS)
    expect(lay.links).toEqual([])
    expect(lay.cards).toHaveLength(121)
    expect(build(sample()).dropped).toBe(0)
  })

  it('sorts a large box below MAX_LINKS in time: the weights come in one pass (TB6)', () => {
    const nets: GraphNetwork[] = [N('big_default', 'stack', 'big'), N('o0_default', 'stack', 'o0'), N('o1_default', 'stack', 'o1')]
    const ctrs: GraphContainer[] = [C('o0-a', 'o0', ['o0_default']), C('o1-a', 'o1', ['o1_default'])]
    for (let i = 0; i < 1900; i++) {
      // 1 900 cards with a line into the box of each other stack (3 800 lines, below MAX_LINKS,
      // no border), 8 000 more cards without lines in the same box
      ctrs.push(C(`big-${i}`, 'big', ['big_default', 'o0_default', 'o1_default']))
    }
    for (let i = 0; i < 8000; i++) {
      ctrs.push(C(`calm-${i}`, 'big', ['big_default']))
    }
    const start = performance.now()
    const lay = build(page(nets, ctrs))
    const took = performance.now() - start
    expect(lay.dropped).toBe(0)
    expect(lay.links.length).toBeGreaterThan(3500)
    expect(lay.borders).toEqual([])
    // 1.2 s with the weights once per comparison, 0.5 s with them in one pass, 0.06 s since the
    // stack of a box is judged once per box instead of once per card. A slow CI runner under
    // load took 13 times as long, so the limit only catches a layout that grows out of hand.
    expect(took).toBeLessThan(4000)
  })

  it('touches: the lines of a card, also into its box and its border', () => {
    const lay = build(sample())
    const api = card(lay, 'shop-api')
    expect(lay.links.filter((l) => touches(l, api)).map((l) => l.net?.name).sort()).toEqual(['db_net', 'shop_mcp', 'shop_web'])
  })
})

describe('search and filter', () => {
  it('finds networks by name, by the start of a subnet and by an address in it', () => {
    const n = { ...N('app_web', 'web'), subnets: ['10.20.3.0/24'] }
    for (const q of ['APP', '10.20', '10.20.3.0/24', '10.20.3.77']) {
      expect(matchesNetwork(n, q), q).toBe(true)
    }
    for (const q of ['10.20.4.1', 'db', '', '10.2.']) {
      expect(matchesNetwork(n, q), q).toBe(false)
    }
    expect(inSubnet('10.20.3.255', '10.20.3.0/24')).toBe(true)
    expect(inSubnet('10.20.4.0', '10.20.3.0/24')).toBe(false)
    expect(inSubnet('x', '10.20.3.0/24')).toBe(false)
    // A subnet without a prefix is no /0 (A4.2 review); /0 written out still is.
    expect(inSubnet('192.168.1.1', '10.20.3.0')).toBe(false)
    expect(inSubnet('192.168.1.1', '10.20.3.0/')).toBe(false)
    expect(inSubnet('192.168.1.1', '10.20.3.0/33')).toBe(false)
    expect(inSubnet('192.168.1.1', '0.0.0.0/0')).toBe(true)
  })

  it('finds containers by name, stack, image and the start of an address', () => {
    const c = C('shop-api', 'shop', ['shop_default'])
    c.networks[0] = { network: 'shop_default', ipv4: '172.19.0.2/16' }
    for (const q of ['api', 'SHOP', 'img', '172.19.0']) {
      expect(matchesContainer(c, q), q).toBe(true)
    }
    expect(matchesContainer(c, '172.18')).toBe(false)
  })

  it('filters by state, health, ports and roles', () => {
    const run = C('a', '', [], { ports: [{ port: 80, proto: 'tcp', host_port: 8080 }] })
    const sick = C('b', '', [], { health: 'unhealthy', role: 'hub' })
    const off = C('c', '', [], { state: 'exited' })
    expect([run, sick, off].filter((c) => filterMatch(c, 'running')).map((c) => c.name)).toEqual(['a', 'b'])
    expect([run, sick, off].filter((c) => filterMatch(c, 'stopped')).map((c) => c.name)).toEqual(['c'])
    expect([run, sick, off].filter((c) => filterMatch(c, 'unhealthy')).map((c) => c.name)).toEqual(['b'])
    expect([run, sick, off].filter((c) => filterMatch(c, 'ports')).map((c) => c.name)).toEqual(['a'])
    expect([run, sick, off].filter((c) => filterMatch(c, 'hubs')).map((c) => c.name)).toEqual(['b'])
    // Docker keeps the health of a stopped container, unhealthy; a paused one keeps a health that holds.
    const stale = C('d', '', [], { state: 'exited', health: 'unhealthy' })
    const paused = C('e', '', [], { state: 'paused', health: 'unhealthy' })
    expect([stale, paused].filter((c) => filterMatch(c, 'unhealthy')).map((c) => c.name)).toEqual(['e'])
  })
})

describe('paths', () => {
  it('drops repeated and straight points, rounds corners', () => {
    expect(
      simplify([
        [0, 0],
        [0, 0],
        [0, 5],
        [0, 10],
        [10, 10],
      ]),
    ).toEqual([
      [0, 0],
      [0, 10],
      [10, 10],
    ])
    expect(roundedPath([[0, 0], [0, 10], [10, 10]], 4)).toBe('M0,0 L0,6 Q0,10 4,10 L10,10')
  })
})

describe('internet cloud (D-66, A4.3.1)', () => {
  it('stands above the top row with a line down to each proxy there', () => {
    const p = sample()
    p.internet.cloud = true
    const proxy = p.containers.find((c) => c.name === 'traefik') as GraphContainer
    proxy.reach = { exposure: 'internet', proxy: true, cloud: true }
    const low = p.containers.find((c) => c.name === 'shop-front') as GraphContainer
    low.reach = { exposure: 'internet', state: 'open', direct: true, cloud: true }
    const lay = build(p)
    const cl = lay.cloud
    expect(cl).not.toBeNull()
    if (!cl) return
    const card = lay.cards.find((k) => k.c.name === 'traefik') as Card
    expect(cl.links.map((l) => l.to.c.name)).toEqual(['traefik'])
    const pts = cl.links[0]?.pts ?? []
    expect(pts[0]).toEqual([cl.x + cl.w / 2, cl.h])
    expect(pts.at(-1)).toEqual([card.x + CW / 2, card.y])
    // The container lower down keeps only the mark on its card.
    expect(cl.others).toBe(1)
    expect(cl.forwarded).toBe(false)
    // Everything moved down below the cloud, lines and labels too.
    expect(Math.min(...lay.cards.map((k) => k.y))).toBeGreaterThan(cl.y + cl.h)
    expect(Math.min(...lay.links.flatMap((l) => l.pts.map(([, y]) => y)))).toBeGreaterThan(cl.y + cl.h)
    expect(cl.x).toBeGreaterThanOrEqual(0)
    expect(cl.x + cl.w).toBeLessThanOrEqual(lay.width)
  })

  it('is dashed behind a router and absent when nothing is reached', () => {
    const p = sample()
    expect(build(p).cloud).toBeNull()
    p.internet = { ...p.internet, inbound: 'forwarded', cloud: true }
    expect(build(p).cloud?.forwarded).toBe(true)
  })
})

describe('intoView', () => {
  it('moves a span as little as it can to lie within the room', () => {
    expect(intoView(100, 50, 400, 16)).toBe(0) // already inside
    expect(intoView(380, 50, 400, 16)).toBe(-46) // over the far end: its end at 384
    expect(intoView(-30, 50, 400, 16)).toBe(46) // over the near end: its start at 16
    expect(intoView(-30, 500, 400, 16)).toBe(46) // larger than the room: its start shows
    expect(intoView(300, 500, 400, 16)).toBe(-284)
  })
})
