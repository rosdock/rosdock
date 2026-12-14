// Agents, invites, trust changes and the repository as the browser API delivers them
// (architecture 7.2). Everything from the server is data, never markup (prompt 5.10).
import { getCurrentScope, onScopeDispose } from 'vue'
import { del, get, post, put } from './api'

export type Reach = 'never' | 'connected' | 'delayed' | 'unreachable' | 'docker_missing' | 'revoked'

export interface Host {
  name: string
  operating_system: string
  os_type: string
  kernel_version: string
  architecture: string
  cpus: number
  memory_bytes: number
  docker_version: string
  api_version: string
  system_time: string
}

export interface Agent {
  name: string
  site?: string
  reach: Reach
  since?: string
  last_contact?: string
  muted?: { until: string; reason?: string }
  created: string
  created_by: string
  key_id?: string
  enrolled?: string
  revoked?: string
  server_url?: string
  version?: string
  platform?: string
  clock_skew_seconds?: number
  security_warning?: { code: string; time: string }
  host?: Host
  collected?: string
  timezone?: string
  invite?: { purpose: string; expires: string }
}

export interface AgentList {
  agents: Agent[]
  counts: Record<string, number>
  sites: string[]
  server_key_id: string
  server_fingerprint: string
  default_urls: string[]
  settings_problems: { path: string; message: string }[]
}

export interface Invite {
  agent: string
  token: string
  purpose: string
  expires: string
  server_urls: string[]
  server_fingerprint: string
  created: boolean
  commands: string
}

export interface RepoStatus {
  head: string
  branch: string
  remote: boolean
  remote_host?: string
  remote_head?: string
  last_fetch?: string
  last_change?: string
  state: string
  push_pending: boolean
  unpushed: number
  poll_minutes: number
}

export interface Pending {
  id: string
  kind: string
  agent: string
  old_key_id?: string
  new_key_id: string
  commit: string
  detected: string
}

export interface TrustState {
  pending: Pending[]
  imported?: string
}

const enc = encodeURIComponent

export const listAgents = () => get<AgentList>('/api/agents')
export const getAgent = (name: string) => get<Agent>(`/api/agents/${enc(name)}`)
export const createAgent = (name: string, site: string, serverURLs: string[]) =>
  post<Invite>('/api/agents', { name, site, server_urls: serverURLs })
export const replaceAgent = (name: string, serverURLs: string[]) =>
  post<Invite>(`/api/confirm/agents/${enc(name)}/replace`, { server_urls: serverURLs })
export const revokeAgent = (name: string) => post<void>(`/api/confirm/agents/${enc(name)}/revoke`)
export const muteAgent = (name: string, until: string, reason: string) => put<void>(`/api/agents/${enc(name)}/mute`, { until, reason })
export const unmuteAgent = (name: string) => del<void>(`/api/agents/${enc(name)}/mute`)
export const acknowledgeWarning = (name: string) => post<void>(`/api/agents/${enc(name)}/security-warning/acknowledge`)

export const repoStatus = () => get<RepoStatus>('/api/repo/status')
export const fetchNow = () => post<RepoStatus>('/api/repo/fetch')
export const trustState = () => get<TrustState>('/api/trust/pending')
export const acceptChange = (id: string) => post<void>(`/api/confirm/trust/${enc(id)}/accept`)
export const rejectChange = (id: string) => post<void>(`/api/confirm/trust/${enc(id)}/reject`)
export const acknowledgeImport = () => post<void>('/api/trust/imported/acknowledge')

/** muted reports whether a mute is in effect at now. */
export function muted(a: Pick<Agent, 'muted'>, now = Date.now()): boolean {
  return !!a.muted && Date.parse(a.muted.until) > now
}

/**
 * tone is the colour of a state (prompt 6.23): red for unreachable, grey while muted,
 * amber for delayed and a missing Docker, green for connected.
 */
export function tone(a: Pick<Agent, 'reach' | 'muted'>, now = Date.now()): 'error' | 'warn' | 'ok' | 'muted' {
  if (a.reach === 'connected') {
    return 'ok'
  }
  if (muted(a, now) || a.reach === 'never' || a.reach === 'revoked') {
    return 'muted'
  }
  return a.reach === 'unreachable' ? 'error' : 'warn'
}

/** splitURLs reads one address per line or comma. */
export function splitURLs(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((u) => u.trim())
    .filter((u) => u !== '')
}

/** formatBytes shows a size in binary units through Intl. */
export function formatBytes(n: number, locale: string): string {
  const units = ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte'] as const
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return new Intl.NumberFormat(locale, { style: 'unit', unit: units[i], unitDisplay: 'short', maximumFractionDigits: 1 }).format(v)
}

/**
 * debounce calls fn once after a burst of calls has been quiet for wait milliseconds. Made while a
 * component is set up, it drops a waiting call when the component goes away: a live event just
 * before leaving a page must not load that page afterwards (CI of PR #26: a deleted machine was
 * asked for again and answered 404).
 */
export function debounce(fn: () => void, wait = 400): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined
  if (getCurrentScope()) {
    onScopeDispose(() => clearTimeout(timer))
  }
  return () => {
    clearTimeout(timer)
    timer = setTimeout(fn, wait)
  }
}
