// The export of the UI (prompt 6.17, D-140). The server builds the data set rosdock-export/2,
// anonymised there when asked, and logs the export; the browser saves it as JSON or draws SVG
// and PNG from it with the layout of the screen (exportsvg.ts). With anonymising on, no real
// name reaches the browser. docs/export.schema.json describes the data set.
import type { Reach } from './agents'
import { post } from './api'
import type { HiddenBy, Kind, Level } from './findings'
import type { Port } from './hosts'
import type { RouteState } from './routes'
import type { GraphContainer, GraphInternet, GraphNetwork, GraphPage, GraphSettings, PurposeInfo } from './view'
import { stripPNG, zip, type ZipFile } from './zip'

/**
 * md and csv: the findings as a report and as a table (findingsreport.ts, D-146); hosts_csv:
 * the table of the hosts (hostscsv.ts).
 */
export type ExportFormat = 'json' | 'svg' | 'png' | 'md' | 'csv' | 'hosts_csv'
export type ExportScope = 'host' | 'selection' | 'all'
export type Pictures = 'one' | 'each'

export interface ExportRequest {
  scope: ExportScope
  hosts: string[]
  format: ExportFormat
  anonymized: boolean
  /** With anonymized: keep the real stack names (D-140). */
  stack_names: boolean
  /** SVG and PNG: one picture, or one per host in a ZIP file. */
  pictures?: Pictures
}

export interface ExportNetwork extends Omit<GraphNetwork, 'id'> {
  id?: string
}

export interface ExportContainer extends Omit<GraphContainer, 'id' | 'ports'> {
  id?: string
  ports: (Port & { exposure?: string })[]
  labels: Record<string, string>
  mounts: { type: string; name?: string; source?: string; destination: string; rw: boolean }[]
}

/** A finding; the times and the reason are missing when anonymised, as are free texts in params. */
export interface ExportFinding {
  code: string
  level: Level
  kind: Kind
  object: string
  params: Record<string, string>
  first_seen?: string
  last_seen?: string
  hidden?: { by: HiddenBy; reason?: string }
}

export interface ExportHost {
  name: string
  site?: string
  collected?: string
  /** What the host list shows besides. */
  reach?: Reach
  muted?: boolean
  own?: boolean
  /** Anonymised without vmid. */
  machine?: { name: string; kind?: 'vm' | 'lxc' | 'bare-metal'; vmid?: number }
  /** Containers with a new image under their tag (also pulled already) and with a higher tag. */
  updates?: { update: number; newer: number }
  internet: GraphInternet
  networks: ExportNetwork[]
  containers: ExportContainer[]
  volumes: { name: string; driver: string; size_bytes: number; containers: string[] }[]
  images: { id?: string; tags: string[]; size_bytes: number; created?: string; containers: string[] }[]
  proxies: { container: string; kind: string; listeners: { name: string; port?: number; exposure: string }[]; exposure: string }[]
  routes: { proxy: string; hosts: string[]; paths: string[]; state: RouteState; exposure: string }[]
  findings: ExportFinding[]
}

/** The data set rosdock-export/2. */
export interface ExportData {
  format: 'rosdock-export/2'
  anonymized: boolean
  stack_names: boolean
  instance: string
  created: string
  scope: ExportScope
  graph: GraphSettings
  purposes: (Omit<PurposeInfo, 'pattern'> & { pattern?: string })[]
  hosts: ExportHost[]
  /** The findings of the settings, which belong to no host; only with the scope all. */
  findings?: ExportFinding[]
}

export const requestExport = (r: ExportRequest) => post<ExportData>('/api/export', r)

/** graphPage turns a host of the data set into what the layout of the graph reads. */
export function graphPage(data: ExportData, h: ExportHost): GraphPage {
  return {
    host: h.name,
    collected: h.collected,
    settings: data.graph,
    palette: [],
    purposes: data.purposes.map((p) => ({ ...p, pattern: p.pattern ?? '' })),
    networks: h.networks.map((n) => ({ ...n, id: n.id ?? n.name })),
    containers: h.containers.map((c) => ({ ...c, id: c.id ?? c.name })),
    internet: h.internet,
  }
}

const utcTime = (iso: string) => `${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC`

/** madeBy are the lines on every export for people: from where and when, and whether it is anonymised. */
export function madeBy(data: ExportData, t: (key: string, values?: Record<string, unknown>) => string): string[] {
  const lines = [t('export.footer.made', { instance: data.instance, time: utcTime(data.created) })]
  if (data.anonymized) {
    lines.push(data.stack_names ? `${t('export.footer.anon')} ${t('export.footer.stacks')}` : t('export.footer.anon'))
  }
  return lines
}

/** safe keeps letters, digits, dot, dash and underscore in a part of a file name. */
const safe = (s: string) => s.replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '') || 'host'

/**
 * fileName names an export (6.17, D-140): the server's name, then the host or "hosts", the
 * date in UTC and "-anon"; anonymised, the server is only "rosdock", e.g.
 * rosdock-hosts-2026-12-11-anon.svg. host names the file of one host in a ZIP file.
 */
export function fileName(data: ExportData, ext: string, host?: string): string {
  const what = host ?? (data.scope === 'host' && data.hosts.length === 1 ? data.hosts[0]?.name ?? 'host' : 'hosts')
  const date = data.created.slice(0, 10)
  return `${safe(data.anonymized ? 'rosdock' : data.instance)}-${safe(what)}-${date}${data.anonymized ? '-anon' : ''}.${ext}`
}

/** download saves a file in the browser. */
export function download(blob: Blob, name: string): void {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.rel = 'noopener'
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

/** jsonBlob is the data set as a file. */
export const jsonBlob = (data: ExportData) => new Blob([`${JSON.stringify(data, null, 2)}\n`], { type: 'application/json' })

/** The most pixels a PNG gets; browsers refuse larger canvases. */
export const MAX_PNG_SIDE = 16384
export const MAX_PNG_PIXELS = 120_000_000

/** pngScale is the scale of a PNG: twice the size of the SVG (6.17), less when that is too large; 0 if even half is. */
export function pngScale(width: number, height: number, want = 2): number {
  const s = Math.min(want, MAX_PNG_SIDE / width, MAX_PNG_SIDE / height, Math.sqrt(MAX_PNG_PIXELS / (width * height)))
  return s >= 0.5 ? s : 0
}

/** TOO_BIG is the error of a picture that does not fit into a PNG. */
export const TOO_BIG = 'export.too_big'

/** What makeFile needs besides the data: the drawing, and the PNG from the browser. */
export interface FileMaker {
  svg: (hosts: ExportHost[]) => Picture
  png: (p: Picture) => Promise<Uint8Array<ArrayBuffer>>
  /** The table of the hosts, for hosts_csv. */
  table?: (data: ExportData) => string
}

export interface Picture {
  svg: string
  width: number
  height: number
}

export interface ExportFile {
  blob: Blob
  name: string
}

/**
 * makeFile turns the data set into the file to save: JSON, one picture, or one picture per
 * host in a ZIP file.
 */
export async function makeFile(data: ExportData, req: ExportRequest, m: FileMaker): Promise<ExportFile> {
  if (req.format === 'json') {
    return { blob: jsonBlob(data), name: fileName(data, 'json') }
  }
  if (req.format === 'hosts_csv') {
    if (!m.table) {
      throw new Error('no maker for the table of the hosts')
    }
    return { blob: new Blob([m.table(data)], { type: 'text/csv;charset=utf-8' }), name: fileName(data, 'csv') }
  }
  const one = async (hosts: ExportHost[]): Promise<Uint8Array<ArrayBuffer>> => {
    const p = m.svg(hosts)
    return req.format === 'svg' ? new TextEncoder().encode(p.svg) : m.png(p)
  }
  const type = req.format === 'svg' ? 'image/svg+xml' : 'image/png'
  if (req.pictures === 'each' && data.hosts.length > 1) {
    const files: ZipFile[] = []
    const used = new Set<string>()
    for (const h of data.hosts) {
      // Names such as "web 1" and "web-1" give the same file name; a number keeps both.
      let name = fileName(data, req.format, h.name)
      for (let i = 2; used.has(name); i++) {
        name = fileName(data, req.format, `${h.name}-${i}`)
      }
      used.add(name)
      files.push({ name, data: await one([h]) })
    }
    return { blob: new Blob([zip(files, new Date(data.created))], { type: 'application/zip' }), name: fileName(data, 'zip') }
  }
  return { blob: new Blob([await one(data.hosts)], { type }), name: fileName(data, req.format) }
}

/** svgToPNG draws a picture into a canvas at the scale of pngScale and returns the PNG without metadata. */
export async function svgToPNG(p: Picture): Promise<Uint8Array<ArrayBuffer>> {
  const scale = pngScale(p.width, p.height)
  if (!scale) {
    throw new Error(TOO_BIG)
  }
  const url = URL.createObjectURL(new Blob([p.svg], { type: 'image/svg+xml' }))
  try {
    const img = new Image()
    img.src = url
    await img.decode()
    const canvas = document.createElement('canvas')
    canvas.width = Math.round(p.width * scale)
    canvas.height = Math.round(p.height * scale)
    const ctx = canvas.getContext('2d')
    if (!ctx) {
      throw new Error(TOO_BIG)
    }
    ctx.scale(scale, scale)
    ctx.drawImage(img, 0, 0, p.width, p.height)
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
    if (!blob) {
      throw new Error(TOO_BIG)
    }
    return stripPNG(new Uint8Array(await blob.arrayBuffer()))
  } finally {
    URL.revokeObjectURL(url)
  }
}

/** base64 writes bytes as base64, in pieces so that large fonts do not overflow the stack. */
export function base64(bytes: Uint8Array): string {
  let s = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    s += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return btoa(s)
}
