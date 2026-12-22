// The integrations (D-147): services whose labels rosdock reads, switched on and off for all
// hosts under /api/settings/integrations, and for one host alone under
// /api/hosts/{host}/integrations (D-158). rosdock never talks to the services themselves.
import { get, put } from './api'
import type { DNSName, DNSResult } from './dnscheck'

export const INTEGRATIONS = ['sablier', 'dnsweaver'] as const
export type Integration = (typeof INTEGRATIONS)[number]

export interface IntegrationsPage extends Record<Integration, boolean> {
  /** On how many hosts the labels are in use, for what is on. */
  hosts: Record<Integration, number>
  /** How many hosts have a switch of their own (D-158). */
  own: Record<Integration, number>
  problem?: { path: string; message: string }
}

/** The guides of the projects. */
export const guides: Record<Integration, string> = {
  sablier: 'https://sablierapp.dev/',
  dnsweaver: 'https://maxfield-allison.github.io/dnsweaver/',
}

export const getIntegrations = () => get<IntegrationsPage>('/api/settings/integrations')
export const putIntegrations = (on: Record<Integration, boolean>) => put<void>('/api/settings/integrations', on)

/** The switches of one host (D-158): null follows the global switch. */
export type IntegrationOverrides = Record<Integration, boolean | null>

export interface HostIntegrations {
  own: IntegrationOverrides
  global: Record<Integration, boolean>
  /** The switch of the DNS check of the host, null to follow global_dns_check (D-162). */
  dns_check: boolean | null
  global_dns_check: boolean
  /** The switch of the lookup by the agent of the host, null to follow global_dns_agent (D-171). */
  dns_agent?: boolean | null
  global_dns_agent?: boolean
  /** The host has an agent of its own; the server's own host asks as the server does. */
  remote?: boolean
  /** The names of the DNS servers of the global settings, and those this host leaves out. */
  dns_servers?: string[]
  dns_skip?: string[]
  /** Where the names of the host lead when a record names no target; "" for none. */
  dns_target?: string
  /** The names entered by hand, and what the DNS servers said about them (null: check off). */
  dns_names?: DNSName[]
  dns_results?: DNSResult[] | null
}

export const putHostIntegrations = (host: string, o: IntegrationOverrides) =>
  put<void>(`/api/hosts/${encodeURIComponent(host)}/integrations`, o)

const DAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']

/** weekdays writes the days of a label of Sablier ("Mon,Friday") in the language of the page. */
export function weekdays(label: string, locale: string): string {
  const name = new Intl.DateTimeFormat(locale, { weekday: 'long', timeZone: 'UTC' })
  return label
    .split(',')
    .map((d) => d.trim())
    .filter(Boolean)
    .map((d) => {
      const i = DAYS.indexOf(d.slice(0, 3).toLowerCase())
      return i < 0 ? d : name.format(Date.UTC(2023, 0, 1 + i)) // 1 January 2023 was a Sunday
    })
    .join(', ')
}
