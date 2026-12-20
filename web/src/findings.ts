// The findings (stage A4.3.2, prompt 6.19, D-118, D-122): what rosdock found wrong or risky
// on the hosts and in the settings. Each finding is a code with parameters; title, text and
// what to do come from the language files (findings.codes.<code>), as in docs/findings.md.
import { get, post } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'

export type Level = 'error' | 'warning' | 'info'
export type Kind = 'container' | 'network' | 'volume' | 'route' | 'host' | 'machine' | 'file'
/** Where a finding was hidden: a label of the container, the file of the host, the global file. */
export type HiddenBy = 'label' | 'agent' | 'global'

export interface Finding {
  /** The host; "" for a finding of the settings of all hosts (D-94). */
  agent: string
  code: string
  level: Level
  kind: Kind
  object: string
  /** Every parameter of the code is there; "" where it does not apply. */
  params: Record<string, string>
  first_seen: string
  last_seen: string
  hidden?: { by: HiddenBy; reason: string }
  /** The site of the host, on the lists of the API. */
  site?: string
}

export interface FindingCounts {
  errors: number
  warnings: number
  infos: number
  hidden: number
}

export interface FindingsPage {
  /** Shown findings, errors first. */
  findings: Finding[]
  hidden: Finding[]
  counts: FindingCounts
  /** More findings match than the page lists. */
  truncated?: boolean
  /** The values of the filters: hosts, sites and codes that have findings. */
  hosts: string[]
  sites: string[]
  codes: string[]
}

export interface FindingFilter {
  host?: string
  site?: string
  level?: string
  code?: string
}

export const LEVELS: Level[] = ['error', 'warning', 'info']

export function getFindings(f: FindingFilter = {}): Promise<FindingsPage> {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(f)) {
    if (v) {
      q.set(k, v)
    }
  }
  const s = q.toString()
  return get<FindingsPage>(`/api/findings${s ? `?${s}` : ''}`)
}

export const getHostFindings = (host: string) => get<FindingsPage>(`/api/hosts/${encodeURIComponent(host)}/findings`)

const keyOf = (f: Finding) => ({ code: f.code, kind: f.kind, object: f.object })

/** hideFinding writes the finding with its reason into the file of its host (D-118). */
export const hideFinding = (f: Finding, reason: string) =>
  post<void>(`/api/hosts/${encodeURIComponent(f.agent)}/findings/hide`, { ...keyOf(f), reason })

/** showFinding takes the finding out of the file of its host again. */
export const showFinding = (f: Finding) => post<void>(`/api/hosts/${encodeURIComponent(f.agent)}/findings/show`, keyOf(f))

/**
 * containerOf is the container whose labels and ignore.containers entry hide the finding:
 * the object of a container finding, the target of a route or else its proxy; "" for others.
 * As findings.Finding.Container on the server.
 */
export function containerOf(f: Finding): string {
  if (f.kind === 'container') {
    return f.object
  }
  if (f.kind === 'route') {
    return f.params.container || f.params.proxy || ''
  }
  return ''
}

/**
 * byName: kinds whose findings an entry of the host's file hides by the object's own name
 * (D-159); a file by its path in the host's folder of the repository (D-161).
 */
const byName = (k: Kind) => k === 'network' || k === 'volume' || k === 'file'

/** entryOf is the name under which the host's file hides the finding: the network, the volume or the container. */
export const entryOf = (f: Finding) => (byName(f.kind) ? f.object : containerOf(f))

/** hideable: findings of networks, volumes, containers and routes of a host; the others are fixed instead. */
export const hideable = (f: Finding) => f.agent !== '' && entryOf(f) !== ''

/** sameEntry: a and b are hidden through the same entry of the host's file, with one reason. */
export function sameEntry(a: Finding, b: Finding): boolean {
  if (a.agent !== b.agent) {
    return false
  }
  if (byName(a.kind) || byName(b.kind)) {
    return a.kind === b.kind && a.object === b.object
  }
  return containerOf(a) !== '' && containerOf(a) === containerOf(b)
}

export const levelLook: Record<Level, { tone: Tone; icon: IconName }> = {
  error: { tone: 'error', icon: 'error' },
  warning: { tone: 'warn', icon: 'warn' },
  info: { tone: 'quiet', icon: 'info' },
}

/** rank orders levels: errors first. */
export const rank = (l: Level) => LEVELS.indexOf(l)

type T = (key: string, values?: Record<string, unknown>) => string
type TE = (key: string) => boolean

const values = (f: Finding) => ({ ...f.params, object: f.object, host: f.agent })

/** findingText returns a part of the text of a finding; a code the UI does not know shows itself. */
export function findingText(f: Finding, part: 'title' | 'text' | 'fix', t: T, te: TE): string {
  const key = `findings.codes.${f.code}.${part}`
  if (te(key)) {
    return t(key, values(f))
  }
  return part === 'title' ? f.code : ''
}

/** findingLink is the page of the object of a finding, or undefined. */
export function findingLink(f: Finding): string | undefined {
  const host = `/hosts/${encodeURIComponent(f.agent)}`
  switch (f.kind) {
    case 'container':
      return `${host}/containers/${encodeURIComponent(f.object)}`
    case 'network':
      return `${host}/networks`
    case 'volume':
      return `${host}/volumes`
    case 'route':
      return `${host}/routes`
    case 'host':
      return `/hosts/${encodeURIComponent(f.object)}`
    case 'machine':
      return `/machines/${encodeURIComponent(f.object)}`
    case 'file': {
      // A file of a stack is <stack>/<path>; a file elsewhere in the host's folder has no page.
      const i = f.object.indexOf('/')
      return f.agent && i > 0 ? `${host}/stacks/${encodeURIComponent(f.object.slice(0, i))}` : undefined
    }
  }
  return undefined
}

/**
 * findingsOf is the page of the findings of a host for some codes: several separated by
 * commas, or a group such as socket.* (D-159).
 */
export const findingsOf = (host: string, code: string) => ({ path: '/findings', query: { host, code } })

/** worst returns, per object of a kind, the highest level of its shown findings. */
export function worst(list: Finding[], kind: Kind): Map<string, Level> {
  const out = new Map<string, Level>()
  for (const f of list) {
    if (f.kind !== kind || f.hidden) {
      continue
    }
    const had = out.get(f.object)
    if (had === undefined || rank(f.level) < rank(had)) {
      out.set(f.object, f.level)
    }
  }
  return out
}
