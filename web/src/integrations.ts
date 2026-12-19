// The integrations (D-147): services whose labels rosdock reads, switched on and off for all
// hosts under /api/settings/integrations. rosdock never talks to the services themselves.
import { get, put } from './api'

export const INTEGRATIONS = ['sablier', 'dnsweaver'] as const
export type Integration = (typeof INTEGRATIONS)[number]

export interface IntegrationsPage extends Record<Integration, boolean> {
  /** On how many hosts the labels are in use, for what is on. */
  hosts: Record<Integration, number>
  problem?: { path: string; message: string }
}

/** The guides of the projects. */
export const guides: Record<Integration, string> = {
  sablier: 'https://sablierapp.dev/',
  dnsweaver: 'https://maxfield-allison.github.io/dnsweaver/',
}

export const getIntegrations = () => get<IntegrationsPage>('/api/settings/integrations')
export const putIntegrations = (on: Record<Integration, boolean>) => put<void>('/api/settings/integrations', on)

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
