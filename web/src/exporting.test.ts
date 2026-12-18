import { describe, expect, it } from 'vitest'
import { fileName, graphPage, makeFile, pngScale, type ExportData, type ExportHost, type ExportRequest } from './exporting'
import { esc, renderSVG } from './exportsvg'
import { build } from './graph'
import { crc32, pngChunks, stripPNG, zip } from './zip'

const t = (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key)
const te = () => false

function host(name: string): ExportHost {
  return {
    name,
    site: 'site-1',
    internet: { inbound: 'public', outbound: 'direct', inbound_set: true, cloud: true },
    networks: [
      { name: 'network-1', driver: 'bridge', subnets: ['10.133.44.0/24'], purpose: 'web', hub: 'container-1', color: '#2855ad',
        color_source: 'auto', text_color: '#ffffff', members: ['container-1', 'container-2'] },
      { name: 'network-2', project: 'stack-1', driver: 'bridge', subnets: ['172.25.176.0/24'], purpose: 'stack', color: '#952c63',
        color_source: 'auto', text_color: '#ffffff', members: ['container-2'] },
    ],
    containers: [
      { name: 'container-1', image: 'traefik:v3.5', state: 'running', role: 'entry', networks: [{ network: 'network-1', ipv4: '10.133.44.2/24' }],
        ports: [{ port: 443, proto: 'tcp', host_ip: '0.0.0.0', host_port: 443, exposure: 'internet' }], outbound: { mode: 'direct' },
        reach: { exposure: 'internet', proxy: true, cloud: true }, labels: {}, mounts: [] },
      { name: 'container-2', project: 'stack-1', image: 'registry-1.example/image-1:tag-1', state: 'running',
        networks: [{ network: 'network-1' }, { network: 'network-2' }], ports: [], outbound: { mode: 'none' },
        reach: { exposure: 'internet', state: 'open', routes: 1 }, labels: {}, mounts: [] },
    ],
    volumes: [],
    images: [],
    proxies: [],
    routes: [],
    findings: [],
  }
}

function data(over: Partial<ExportData> = {}): ExportData {
  return {
    format: 'rosdock-export/2',
    anonymized: true,
    stack_names: false,
    instance: 'rosdock',
    created: '2026-12-18T09:30:00Z',
    scope: 'all',
    graph: { collapse_networks_at: 10, lines_max_members: 0 },
    purposes: [{ name: 'web', label: 'web', cidr: '10.133.0.0/16', color: '#06658e', text_color: '#ffffff' }],
    hosts: [host('host-1'), host('host-2')],
    ...over,
  }
}

describe('file names (6.17, D-140)', () => {
  it('names the server, the hosts, the day and -anon', () => {
    expect(fileName(data(), 'svg')).toBe('rosdock-hosts-2026-12-18-anon.svg')
    expect(fileName(data({ anonymized: false, instance: 'rosdock.example.org' }), 'json')).toBe('rosdock.example.org-hosts-2026-12-18.json')
    expect(fileName(data({ anonymized: false, instance: 'srv', scope: 'host', hosts: [host('nas.example.org')] }), 'png')).toBe(
      'srv-nas.example.org-2026-12-18.png',
    )
    expect(fileName(data(), 'png', 'host-2')).toBe('rosdock-host-2-2026-12-18-anon.png')
    expect(fileName(data({ anonymized: false, instance: 'a b/../c' }), 'zip')).toBe('a-b-..-c-hosts-2026-12-18.zip')
  })
})

describe('the graph of the export', () => {
  it('reads the data set as the screen reads the graph page', () => {
    const p = graphPage(data(), host('host-1'))
    expect(p.host).toBe('host-1')
    expect(p.networks[0]?.id).toBe('network-1')
    expect(p.purposes[0]?.pattern).toBe('')
    const l = build(p)
    expect(l.cards.map((k) => k.c.name).sort()).toEqual(['container-1', 'container-2'])
    expect(l.cloud).not.toBeNull()
  })
})

describe('SVG (6.17)', () => {
  const svg = (d = data(), font?: string) =>
    renderSVG(d, d.hosts, { t, te }, { font, footer: ['export.footer.made', 'export.footer.anon'], title: 'export.pictureTitle' }).svg

  it('has no script, no link and nothing from elsewhere', () => {
    const s = svg(data(), 'AAAA')
    expect(s).not.toMatch(/<script|<foreignObject|<image|<a\b|href|on[a-z]+=|javascript:/i)
    // The only address is the name of the SVG namespace, which nothing loads.
    expect(s.match(/https?:\/\/[^"]*/g)).toEqual(['http://www.w3.org/2000/svg'])
    expect(s).toContain('@font-face{font-family:Inter')
    expect(s).toContain('url(data:font/woff2;base64,AAAA)')
    expect(s.match(/url\(([^)]*)\)/g)?.every((u) => u.startsWith('url(#') || u.startsWith('url(data:font/woff2'))).toBe(true)
  })

  it('draws each host with its name and the footer', () => {
    const s = svg()
    expect(s).toContain('>host-1<')
    expect(s).toContain('>host-2<')
    expect(s).toContain('container-2')
    expect(s).toContain('export.footer.anon')
    expect(s).toContain('url(#hatch-far)') // the open route of container-2 from the internet
    expect(s.startsWith('<?xml')).toBe(true)
  })

  it('escapes every text', () => {
    const d = data()
    const h = host('<b>&"x"</b>')
    h.containers[0]!.name = '<script>alert(1)</script>'
    d.hosts = [h]
    const s = svg(d)
    expect(s).not.toContain('<script>')
    expect(s).not.toContain('<b>')
    expect(s).toContain('&lt;b&gt;&amp;&quot;x&quot;&lt;/b&gt;')
    expect(esc(`<&>"'`)).toBe('&lt;&amp;&gt;&quot;&#39;')
  })

  it('names a host without containers', () => {
    const d = data()
    d.hosts = [{ ...host('host-3'), containers: [], networks: [] }]
    expect(svg(d)).toContain('graph.empty')
  })
})

describe('files', () => {
  const req = (over: Partial<ExportRequest>): ExportRequest => ({ scope: 'all', hosts: [], format: 'svg', anonymized: true, stack_names: false, ...over })
  const maker = {
    svg: (hosts: ExportHost[]) => ({ svg: `<svg>${hosts.map((h) => h.name).join()}</svg>`, width: 10, height: 10 }),
    png: () => Promise.resolve(new Uint8Array([1, 2, 3])),
  }

  it('saves JSON as the server sent it', async () => {
    const f = await makeFile(data(), req({ format: 'json' }), maker)
    expect(f.name).toBe('rosdock-hosts-2026-12-18-anon.json')
    expect(JSON.parse(await f.blob.text()).format).toBe('rosdock-export/2')
  })

  it('makes one picture or a ZIP file with one per host', async () => {
    const one = await makeFile(data(), req({ pictures: 'one' }), maker)
    expect(one.name).toBe('rosdock-hosts-2026-12-18-anon.svg')
    expect(await one.blob.text()).toBe('<svg>host-1,host-2</svg>')
    const each = await makeFile(data(), req({ format: 'png', pictures: 'each' }), maker)
    expect(each.name).toBe('rosdock-hosts-2026-12-18-anon.zip')
    const bytes = new Uint8Array(await each.blob.arrayBuffer())
    const text = new TextDecoder().decode(bytes)
    expect(text).toContain('rosdock-host-1-2026-12-18-anon.png')
    expect(text).toContain('rosdock-host-2-2026-12-18-anon.png')
  })

  it('keeps two hosts apart whose file names would be the same', async () => {
    const d = data({ anonymized: false, stack_names: true, instance: 'srv' })
    d.hosts[0]!.name = 'web 1'
    d.hosts[1]!.name = 'web-1'
    const f = await makeFile(d, req({ format: 'png', pictures: 'each', anonymized: false, stack_names: true }), maker)
    const text = new TextDecoder().decode(new Uint8Array(await f.blob.arrayBuffer()))
    expect(text).toContain('srv-web-1-2026-12-18.png')
    expect(text).toContain('srv-web-1-2-2026-12-18.png')
  })

  it('scales a PNG to twice the size, less for a very large picture', () => {
    expect(pngScale(1000, 800)).toBe(2)
    expect(pngScale(12000, 800)).toBeCloseTo(16384 / 12000)
    expect(pngScale(40000, 40000)).toBe(0)
  })
})

describe('ZIP', () => {
  it('computes the CRC-32 of ZIP and PNG', () => {
    expect(crc32(new TextEncoder().encode('123456789'))).toBe(0xcbf43926)
  })

  it('stores files with their names, sizes and checksums', () => {
    const a = new TextEncoder().encode('hello')
    const z = zip([{ name: 'ä.txt', data: a }], new Date('2026-12-18T09:30:00Z'))
    const v = new DataView(z.buffer)
    expect(v.getUint32(0, true)).toBe(0x04034b50)
    expect(v.getUint16(6, true)).toBe(0x0800) // UTF-8 names
    expect(v.getUint32(14, true)).toBe(crc32(a))
    expect(v.getUint32(18, true)).toBe(5)
    const end = z.length - 22
    expect(v.getUint32(end, true)).toBe(0x06054b50)
    expect(v.getUint16(end + 10, true)).toBe(1)
    const centralAt = v.getUint32(end + 16, true)
    expect(v.getUint32(centralAt, true)).toBe(0x02014b50)
    expect(new TextDecoder().decode(z.subarray(30, 30 + 6))).toBe('ä.txt')
  })
})

describe('PNG metadata (6.17)', () => {
  function chunk(type: string, body: Uint8Array): Uint8Array {
    const out = new Uint8Array(12 + body.length)
    const v = new DataView(out.buffer)
    v.setUint32(0, body.length)
    out.set(new TextEncoder().encode(type), 4)
    out.set(body, 8)
    v.setUint32(8 + body.length, crc32(out, 4, 8 + body.length))
    return out
  }
  const sig = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10])
  const text = new TextEncoder().encode('Comment\0host nas.example.org 192.168.1.5')
  const png = new Uint8Array([
    ...sig,
    ...chunk('IHDR', new Uint8Array(13)),
    ...chunk('tEXt', text),
    ...chunk('iTXt', text),
    ...chunk('zTXt', text),
    ...chunk('eXIf', new Uint8Array(4)),
    ...chunk('tIME', new Uint8Array(7)),
    ...chunk('IDAT', new Uint8Array([1, 2, 3])),
    ...chunk('IEND', new Uint8Array(0)),
  ])

  it('keeps only the chunks of the picture', () => {
    const out = stripPNG(png)
    expect(pngChunks(out)).toEqual(['IHDR', 'IDAT', 'IEND'])
    expect(new TextDecoder('latin1').decode(out)).not.toMatch(/nas\.example|192\.168/)
  })

  it('refuses what is not a PNG', () => {
    expect(() => stripPNG(new Uint8Array([1, 2, 3]))).toThrow()
    expect(() => stripPNG(png.subarray(0, png.length - 5))).toThrow()
  })
})
