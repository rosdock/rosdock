// The DNS check (D-162): rosdock asks a DNS server whether the records that dnsweaver should
// make exist and where they lead. Switched on for all hosts under /api/settings/dns-check, for
// one host under /api/hosts/{host}/dns-check; the results stand on the page of a container.
import { get, post, put } from './api'
import type { Tone } from './components/ui/UiBadge.vue'

export interface DNSServer {
  name: string
  /** "system", an IP address with an optional port, tls://… or https://…. */
  address: string
  /** Where the names should lead at this DNS server, before their own target; "" for none. */
  target: string
  /** A missing name or one that leads elsewhere makes a finding; else the answers only show. */
  findings: boolean
}

export const DNS_SYSTEM = 'system'

/** At most this many DNS servers, as on the server. */
export const MAX_SERVERS = 5

/** How a DNS server is asked: the system's, by UDP and TCP, over TLS, over HTTPS. */
export type DNSKind = 'system' | 'dns' | 'tls' | 'https'

/** kindOf tells the kind of a DNS server by its address. */
export function kindOf(address: string): DNSKind {
  if (address === DNS_SYSTEM) {
    return 'system'
  }
  if (address.startsWith('tls://')) {
    return 'tls'
  }
  return address.startsWith('https://') ? 'https' : 'dns'
}

/** The result of the button Test. */
export interface DNSTestResult {
  state: DNSState
  code?: string
  answers?: string[]
  more?: boolean
}

/** The state of a DNS server, for the page of the settings. */
export interface DNSServerStatus {
  name: string
  /** host:port asked; "" when the system names none. */
  address: string
  paused?: boolean
  names: number
  failed: number
  last?: string
  code?: string
  now_at?: string
}

export interface DNSCheckPage {
  enabled: boolean
  interval_minutes: number
  servers: DNSServer[]
  /** The DNS server of the system that rosdock runs on, as host:port; "" if none. */
  system: string
  status: DNSServerStatus[]
  /** How many hosts have a switch of their own. */
  own: number
  /** The agents look the names up too, and their answers make findings (D-171). */
  agents?: boolean
  agent_findings?: boolean
  /** The state of the lookup by each agent that looks names up now. */
  views?: DNSViewStatus[]
  /** How many agents could look names up, and how many hosts have a switch of their own for it. */
  remote?: number
  own_agent?: number
  problem?: { path: string; message: string }
}

/** The state of the lookup by one agent at the DNS server of its own system (D-171). */
export interface DNSViewStatus {
  agent: string
  /** host:port that the agent asked the last time. */
  address?: string
  names: number
  failed: number
  last?: string
  /** Why the last round gave no answers, such as dns.agent_old. */
  code?: string
  code_at?: string
}

export interface DNSCheckSettings {
  enabled: boolean
  interval_minutes: number
  servers: DNSServer[]
  agents?: boolean
  agent_findings?: boolean
}

export const getDNSCheck = () => get<DNSCheckPage>('/api/settings/dns-check')
export const putDNSCheck = (s: DNSCheckSettings) => put<void>('/api/settings/dns-check', s)
export const checkDNSNow = () => post<void>('/api/settings/dns-check/now')
export const testDNS = (address: string, name: string, target: string) =>
  post<DNSTestResult>('/api/settings/dns-check/test', { address, name, target })
export const putHostDNSCheck = (host: string, enabled: boolean | null) =>
  put<void>(`/api/hosts/${encodeURIComponent(host)}/dns-check`, { enabled })
export const putHostDNSAgent = (host: string, enabled: boolean | null) =>
  put<void>(`/api/hosts/${encodeURIComponent(host)}/dns-check/agent`, { enabled })
export const putHostDNSSkip = (host: string, skip: string[]) =>
  put<void>(`/api/hosts/${encodeURIComponent(host)}/dns-check/skip`, { skip })

/** A name entered by hand at a host, with where it should lead; "" for the target of the host. */
export interface DNSName {
  name: string
  target: string
}

/** At most this many names by hand per host, as on the server. */
export const MAX_NAMES = 100

export const putHostDNSNames = (host: string, target: string, names: DNSName[]) =>
  put<void>(`/api/hosts/${encodeURIComponent(host)}/dns-check/names`, { target, names })

/** validDNSName mirrors the server: a DNS name of at least two labels, _ allowed, no wildcard. */
export function validDNSName(n: string): boolean {
  const s = n.trim().replace(/\.$/, '')
  return s.includes('.') && validHostName(s.replaceAll('_', 'x'))
}

/** dnsKey is a name as the check compares it: lower case, without the final dot. */
export const dnsKey = (n: string) => n.trim().replace(/\.$/, '').toLowerCase()

/** The choices of the interval, in minutes: from 5 minutes to 24 hours. */
export const INTERVALS = [5, 15, 30, 60, 120, 360, 720, 1440] as const

export type DNSState = 'ok' | 'missing' | 'other-target' | 'failed' | 'skipped' | 'pending'

/** One name checked with one DNS server. */
export interface DNSResult {
  container: string
  name: string
  /** Where the name comes from (D-185): dnsweaver, the kind of a proxy, none by hand. */
  source?: string
  type?: string
  target?: string
  server: string
  state: DNSState
  code?: string
  answers?: string[]
  more?: boolean
  at?: string
  /** Twice in a row missing or elsewhere at a DNS server with findings: it makes a finding. */
  report?: boolean
  /** The target of the DNS server, which comes before the target of the record. */
  expect?: string
  /** The DNS server makes no findings; its answers only show. */
  quiet?: boolean
  /** The host whose agent asked the DNS server of its own system (D-171); server is then its address. */
  view?: string
}

/**
 * codeText says why a name has no answer. Codes of the agents have a dot (dns.agent_old,
 * job.expired); a code without a text of its own shows as itself.
 */
export function codeText(r: { code?: string; view?: string }, t: (key: string, params?: Record<string, unknown>) => string, te: (key: string) => boolean): string {
  const code = r.code ?? ''
  const key = `dnsCheck.code.${code === 'limit' && r.view ? 'limit_agent' : code.replaceAll('.', '_')}`
  return te(key) ? t(key) : t('dnsCheck.code.other', { code })
}

/**
 * splitAnswers returns the keys (name, type and target of the record) of the names that the DNS
 * servers answer differently, a hint at split DNS (D-162). Only answers count, not failures.
 */
export function splitAnswers(results: DNSResult[]): Set<string> {
  const seen = new Map<string, string>()
  const out = new Set<string>()
  for (const r of results) {
    if (r.state !== 'ok' && r.state !== 'missing' && r.state !== 'other-target') {
      continue
    }
    const key = recordKey(r)
    const answer = r.state === 'missing' ? '-' : [...(r.answers ?? [])].sort().join(' ')
    const before = seen.get(key)
    if (before === undefined) {
      seen.set(key, answer)
    } else if (before !== answer) {
      out.add(key)
    }
  }
  return out
}

/** recordKey names the record of a result, the same for every DNS server. */
export const recordKey = (r: DNSResult) => `${r.name}|${r.type ?? ''}|${r.target ?? ''}`

/** rowKey names a row of the results: the record, the agent and the DNS server. */
export const rowKey = (r: DNSResult) => `${recordKey(r)}|${r.view ?? ''}|${r.server}`

/** toneOf is the badge of a result. */
export function toneOf(r: DNSResult): Tone {
  switch (r.state) {
    case 'ok':
      return 'ok'
    case 'missing':
    case 'other-target':
      return r.report ? 'error' : 'warn'
    case 'failed':
      return 'warn'
    default:
      return 'quiet'
  }
}

/**
 * validServerAddress mirrors the server: "system", the IP address of one machine, or one with a
 * port, not 0.0.0.0, ::, broadcast or multicast; tls:// with a name or such an address and an
 * optional port; https:// with a name or an address, an optional port and path, nothing else.
 */
export function validServerAddress(a: string): boolean {
  const s = a.trim()
  if (s === DNS_SYSTEM) {
    return true
  }
  if (s.length > 300 || /[\s\x7f-\uffff]/.test(s)) {
    return false
  }
  if (s.startsWith('tls://')) {
    return validHostPort(s.slice(6))
  }
  if (s.startsWith('https://')) {
    const m = /^https:\/\/([^/?#@]+)(\/[^?#]*)?$/.exec(s)
    const path = m?.[2] ?? ''
    return !!m && validHostPort(m[1] ?? '') && path.length <= 200 && !/[{}\\%]|\/\.\.(\/|$)/.test(path)
  }
  return validPlain(s)
}

/** validHostPort: a name or the IP address of one machine (IPv6 in brackets), and a port. */
function validHostPort(s: string): boolean {
  if (s === '') {
    return false
  }
  if (validPlain(s) || (s.startsWith('[') && s.endsWith(']') && validPlain(s.slice(1, -1)) && s.includes(':'))) {
    return true
  }
  const m = /^([^:[\]]+)(?::(\d{1,5}))?$/.exec(s)
  const port = m?.[2] === undefined ? 1 : Number(m[2])
  return !!m && validHostName(m[1] ?? '') && port >= 1 && port <= 65535 && (m[2] === undefined || String(port) === m[2])
}

/** validHostName: labels of letters, digits and -, not at their ends, the last one not a number. */
export function validHostName(n: string): boolean {
  const labels = n.split('.')
  return (
    n.length > 0 &&
    n.length <= 253 &&
    labels.every((l) => /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/i.test(l)) &&
    !/^\d+$/.test(labels[labels.length - 1] ?? '')
  )
}

/** validTarget mirrors the server: empty, the IP address of one machine, or a DNS name. */
export function validTarget(t: string): boolean {
  const s = t.trim()
  return s === '' || validPlain(s, false) || validHostName(s.replace(/\.$/, '').replaceAll('_', 'x'))
}

/** validPlain: the IP address of one machine, with a port unless noPort. */
function validPlain(s: string, port = true): boolean {
  if (!port && (s.includes('[') || /^[\d.]+:/.test(s))) {
    return false
  }
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?::(\d{1,5}))?$/.exec(s)
  if (v4) {
    const port = v4[5] === undefined ? 53 : Number(v4[5])
    const parts = v4.slice(1, 5)
    const ip = parts.join('.')
    const first = Number(parts[0])
    const oneHost = ip !== '0.0.0.0' && ip !== '255.255.255.255' && !(first >= 224 && first <= 239)
    return parts.every((p) => Number(p) <= 255 && String(Number(p)) === p) && oneHost && port >= 1 && port <= 65535
  }
  const v6 = /^\[([0-9a-fA-F:.]+)\]:(\d{1,5})$/.exec(s) ?? /^([0-9a-fA-F:.]+)()$/.exec(s)
  const groups = v6?.[1] === undefined ? undefined : ipv6Groups(v6[1])
  if (v6 && groups) {
    const port = v6[2] ? Number(v6[2]) : 53
    const zero = groups.every((g) => g === 0)
    const multicast = (groups[0] ?? 0) >= 0xff00
    // ::ffff:192.168.1.1 is an IPv4 address and follows its rules, as on the server.
    const mapped = groups.slice(0, 5).every((g) => g === 0) && groups[5] === 0xffff
    const v4 = [(groups[6] ?? 0) >> 8, (groups[6] ?? 0) & 255, (groups[7] ?? 0) >> 8, (groups[7] ?? 0) & 255].join('.')
    const oneHost = !zero && !multicast && (!mapped || validServerAddress(v4))
    return oneHost && port >= 1 && port <= 65535
  }
  return false
}

/** ipv6Groups returns the eight groups of an IPv6 address, undefined if it is none. */
function ipv6Groups(ip: string): number[] | undefined {
  const parts = ip.split('::')
  if (parts.length > 2) {
    return undefined
  }
  // An IPv4 address may only stand at the very end of the address.
  const side = (p: string, v4End: boolean): number[] | undefined => {
    if (p === '') {
      return []
    }
    const out: number[] = []
    const items = p.split(':')
    for (const [i, g] of items.entries()) {
      const four = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(g)
      if (four && v4End && i === items.length - 1) {
        const b = four.slice(1, 5).map(Number)
        if (b.some((x, j) => x > 255 || String(x) !== four[j + 1])) {
          return undefined
        }
        out.push(((b[0] ?? 0) << 8) | (b[1] ?? 0), ((b[2] ?? 0) << 8) | (b[3] ?? 0))
      } else if (/^[0-9a-f]{1,4}$/i.test(g)) {
        out.push(parseInt(g, 16))
      } else {
        return undefined
      }
    }
    return out
  }
  const head = side(parts[0] ?? '', parts.length === 1)
  const tail = parts.length === 2 ? side(parts[1] ?? '', true) : []
  if (!head || !tail) {
    return undefined
  }
  if (parts.length === 1) {
    return head.length === 8 ? head : undefined
  }
  const fill = 8 - head.length - tail.length
  return fill >= 1 ? [...head, ...Array<number>(fill).fill(0), ...tail] : undefined
}
