// The page of the domains (D-186): every name of every host that the DNS check asks about, or
// would with the check on for its host, with what the DNS servers and the agents answer.
import { get } from './api'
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
}

export interface DomainsPage extends Page<DomainRow> {
  /** The DNS check is on in the global settings. */
  enabled: boolean
  sites: string[]
  hosts: string[]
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

/** The agents of one name in a few words: how many agree, and who found it missing or elsewhere. */
export function agentsSum(a: DomainAgents): number {
  return a.ok + a.missing + a.other + a.failed + a.pending
}
