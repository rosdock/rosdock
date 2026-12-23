// The page of the domains (D-186): every name of every host that the DNS check asks about, or
// would with the check on for its host, with what the DNS servers and the agents answer.
import { get, put } from './api'
import type { DNSResult } from './dnscheck'
import type { ListQuery, Page } from './hosts'

/** The answers of the agents to one name (D-171), counted by state. */
export interface DomainAgents {
  ok: number
  missing: number
  other: number
  failed: number
  pending: number
  /** The hosts of the agents that found it missing or elsewhere, at most 10. */
  problems: string[]
  more?: boolean
}

export interface DomainRow {
  host: string
  site?: string
  /** The container the name counts at (D-185); none for a name entered by hand. */
  container?: string
  name: string
  /** dnsweaver, the kind of a proxy, none by hand. */
  source?: string
  type?: string
  /** Where it should lead: its own target or that of the host. */
  target?: string
  /** The DNS check is on for the host. */
  checked: boolean
  /** Why the name is not asked about: wildcard, type or name. */
  skip?: string
  /** The answers of the DNS servers of the settings. */
  results: DNSResult[]
  agents: DomainAgents
  /** A DNS server or an agent found it missing or elsewhere. */
  problem: boolean
  /** The agents that look the name up too, besides those of its site (D-186). */
  also_from: string[]
}

/** An agent that looks names up (D-171), and its site. */
export interface DomainLooker {
  host: string
  site?: string
}

/** A name that agents look up too, as the settings have it. */
export interface DomainAlsoFrom {
  name: string
  agents: string[]
}

export interface DomainsPage extends Page<DomainRow> {
  /** The DNS check is on in the global settings. */
  enabled: boolean
  sites: string[]
  hosts: string[]
  /** The agents that look names up, for the choice of who looks a name up too. */
  lookers: DomainLooker[]
  /** Names no host names any more whose agents still stand in the settings; only in a list of every host (empty otherwise). */
  unused?: DomainAlsoFrom[]
}

function query(q: ListQuery): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(q)) {
    if (v !== undefined && v !== '') {
      p.set(k, String(v))
    }
  }
  const s = p.toString()
  return s ? `?${s}` : ''
}

export const listDomains = (q: ListQuery = {}) => get<DomainsPage>(`/api/domains${query(q)}`)

/** Sets the agents that look a name up too (D-186); none leaves it to the agents of its site. */
export const setAlsoFrom = (name: string, agents: string[]) => put<void>('/api/domains/also-from', { name, agents })

/** Whether an agent looks the names of a host up anyway: it is at the same site, or it is the host itself. */
export function sameSite(l: DomainLooker, host: string, site?: string): boolean {
  return l.host === host || (!!site && l.site === site)
}

/** The agents of one name in a few words: how many agree, and who found it missing or elsewhere. */
export function agentsSum(a: DomainAgents): number {
  return a.ok + a.missing + a.other + a.failed + a.pending
}
