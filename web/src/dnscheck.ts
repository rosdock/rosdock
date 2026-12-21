// The DNS check (D-162): rosdock asks a DNS server whether the records that dnsweaver should
// make exist and where they lead. Switched on for all hosts under /api/settings/dns-check, for
// one host under /api/hosts/{host}/dns-check; the results stand on the page of a container.
import { get, post, put } from './api'
import type { Tone } from './components/ui/UiBadge.vue'

export interface DNSServer {
  name: string
  /** "system", or an IP address with an optional port. */
  address: string
}

export const DNS_SYSTEM = 'system'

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
  problem?: { path: string; message: string }
}

export interface DNSCheckSettings {
  enabled: boolean
  interval_minutes: number
  servers: DNSServer[]
}

export const getDNSCheck = () => get<DNSCheckPage>('/api/settings/dns-check')
export const putDNSCheck = (s: DNSCheckSettings) => put<void>('/api/settings/dns-check', s)
export const checkDNSNow = () => post<void>('/api/settings/dns-check/now')
export const putHostDNSCheck = (host: string, enabled: boolean | null) =>
  put<void>(`/api/hosts/${encodeURIComponent(host)}/dns-check`, { enabled })

/** The choices of the interval, in minutes: from 5 minutes to 24 hours. */
export const INTERVALS = [5, 15, 30, 60, 120, 360, 720, 1440] as const

export type DNSState = 'ok' | 'missing' | 'other-target' | 'failed' | 'skipped' | 'pending'

/** One name checked with one DNS server. */
export interface DNSResult {
  container: string
  name: string
  type?: string
  target?: string
  server: string
  state: DNSState
  code?: string
  answers?: string[]
  more?: boolean
  at?: string
  /** Twice in a row missing or elsewhere: it makes a finding. */
  report?: boolean
}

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
 * port; not 0.0.0.0, ::, broadcast or multicast.
 */
export function validServerAddress(a: string): boolean {
  const s = a.trim()
  if (s === DNS_SYSTEM) {
    return true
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
  const v6 = /^\[([0-9a-fA-F:.]+)\](?::(\d{1,5}))?$/.exec(s) ?? /^([0-9a-fA-F:.]+)()$/.exec(s)
  if (v6?.[1]?.includes(':')) {
    const port = v6[2] ? Number(v6[2]) : 53
    const ip = v6[1].toLowerCase()
    // Multicast is ff00::/8: a first group of four digits starting with ff.
    const multicast = /^ff[0-9a-f]{2}:/.test(ip)
    // An IPv4 address at the end, as in ::ffff:192.168.1.1, follows the rules of IPv4.
    const tail = /:(\d{1,3}(?:\.\d{1,3}){3})$/.exec(ip)
    const v4Ok = tail?.[1] === undefined || validServerAddress(tail[1])
    const oneHost = !/^[0:]+$/.test(ip) && !multicast && v4Ok
    return oneHost && port >= 1 && port <= 65535
  }
  return false
}
