// What the objects that tasks are linked to look like now (D-167): a host, a stack or a
// container shows a few facts beside the link, such as "3 of 3 running" or "Update available".
// The data comes from the lists that the host pages use, one request per host and list.
import { tone, type Reach } from './agents'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'
import { listContainers, listHosts, liveHealth, listNetworks, listVolumes, unnamed, type ContainerRow, type HostRow } from './hosts'
import { getStacks, type Stack } from './stacks'
import { linkKind, type Link } from './tasks'
import { stateLabel, stateLook } from './updates'
import { listMachines } from './view'

/** The data for the facts; a host missing in a map was not asked or could not be read. */
export interface LinkData {
  hosts: Map<string, HostRow>
  containers: Map<string, ContainerRow[]>
  stacks: Map<string, Stack[]>
}

export interface Fact {
  tone: Tone
  icon?: IconName
  label: string
}

/** At most this many hosts are asked for their containers and stacks, so a long list stays quick. */
export const MAX_HOSTS = 20

export const emptyData = (): LinkData => ({ hosts: new Map(), containers: new Map(), stacks: new Map() })

/**
 * loadLinkData asks what the facts of links need: the host list once, and for the hosts with a
 * linked stack or container their containers and stacks. A request that fails leaves its part
 * out; the links show without facts then.
 */
export async function loadLinkData(links: Link[]): Promise<LinkData> {
  const out = emptyData()
  if (!links.length) {
    return out
  }
  const deep = [...new Set(links.filter((l) => l.host && (l.stack || l.container)).map((l) => l.host!))].slice(0, MAX_HOSTS)
  const parts: Promise<unknown>[] = [
    listHosts({ limit: 500 }).then((p) => p.items.forEach((h) => out.hosts.set(h.name, h))),
    ...deep.map((h) => listContainers(h, { limit: 500 }).then((p) => out.containers.set(h, p.items))),
    ...deep.filter((h) => links.some((l) => l.host === h && l.stack)).map((h) => getStacks(h).then((p) => out.stacks.set(h, p.stacks))),
  ]
  await Promise.allSettled(parts)
  return out
}

type T = (key: string, values?: Record<string, unknown>) => string
type TE = (key: string) => boolean

const reachTones: Record<ReturnType<typeof tone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
const reachIcons: Record<Reach, IconName> = {
  connected: 'ok',
  delayed: 'clock',
  unreachable: 'error',
  docker_missing: 'warn',
  never: 'minus',
  revoked: 'minus',
}

function findingFacts(c: { errors?: number; warnings?: number }, t: T): Fact[] {
  if (c.errors) {
    return [{ tone: 'error', icon: 'error', label: t('findings.count.errors', { count: c.errors }) }]
  }
  if (c.warnings) {
    return [{ tone: 'warn', icon: 'warn', label: t('findings.count.warnings', { count: c.warnings }) }]
  }
  return []
}

function runningFact(running: number, total: number, t: T): Fact {
  return { tone: total && running === total ? 'ok' : running ? 'warn' : 'quiet', icon: running ? 'ok' : 'stop', label: t('hosts.running', { running, total }) }
}

function updateFacts(rows: ContainerRow[], t: T): Fact[] {
  const updates = rows.filter((c) => c.update === 'update' || c.update === 'moved').length
  const upgrades = rows.filter((c) => c.update === 'newer' || c.newer).length
  const out: Fact[] = []
  if (updates) {
    out.push({ ...stateLook('update'), label: t('tasks.info.updates', { count: updates }) })
  }
  if (upgrades) {
    out.push({ ...stateLook('newer'), label: t('tasks.info.upgrades', { count: upgrades }) })
  }
  return out
}

/** linkFacts says how the object of a link is now; nothing where there is no data or nothing to say. */
export function linkFacts(l: Link, d: LinkData, t: T, te: TE): Fact[] {
  const kind = linkKind(l)
  const host = l.host ? d.hosts.get(l.host) : undefined
  switch (kind) {
    case 'host': {
      if (!host) {
        return []
      }
      const reach: Fact = { tone: reachTones[tone(host)], icon: reachIcons[host.reach] ?? 'minus', label: t(`agents.state.${host.reach}`) }
      if (host.reach !== 'connected') {
        return [reach]
      }
      const c = host.counts
      const out = [runningFact(c.running, c.containers, t), ...findingFacts(c, t)]
      const updates = (c.updates ?? 0) + (c.pulled ?? 0)
      if (updates) {
        out.push({ ...stateLook('update'), label: t('tasks.info.updates', { count: updates }) })
      }
      return out
    }
    case 'stack': {
      const stack = d.stacks.get(l.host!)?.find((s) => s.name === l.stack)
      const rows = d.containers.get(l.host!)?.filter((c) => c.project === (stack?.project ?? l.stack)) ?? []
      if (!stack) {
        return rows.length ? [runningFact(rows.filter((c) => c.state === 'running').length, rows.length, t), ...updateFacts(rows, t)] : []
      }
      return [runningFact(stack.running, stack.containers, t), ...updateFacts(rows, t)]
    }
    case 'container': {
      const c = d.containers.get(l.host!)?.find((x) => x.name === l.container)
      if (!c) {
        return []
      }
      const key = `containers.states.${c.state}`
      const out: Fact[] = [{ tone: c.state === 'running' ? 'ok' : 'quiet', icon: c.state === 'running' ? 'ok' : 'stop', label: te(key) ? t(key) : c.state }]
      if (liveHealth(c.state, c.health) === 'unhealthy') {
        out.push({ tone: 'error', icon: 'rejected', label: t('containers.health.unhealthy') })
      }
      if (c.update && c.update !== 'ok' && c.update !== 'pending' && c.update !== 'local') {
        out.push({ ...stateLook(c.update), label: stateLabel({ state: c.update, newer: c.newer }, t, te) })
      } else if (c.newer) {
        out.push({ ...stateLook('newer'), label: stateLabel({ state: 'newer', newer: c.newer }, t, te) })
      }
      return out
    }
  }
  return []
}

/**
 * objectNames lists the names that a new link of this kind can take on host, for the browser
 * to offer while typing (D-167); a name it does not list stays allowed, such as a stack not
 * made yet. Volumes without a name are left out: nobody types a checksum.
 */
export async function objectNames(kind: string, host: string): Promise<string[]> {
  const sorted = (list: string[]) => [...new Set(list)].sort((a, b) => a.localeCompare(b))
  switch (kind) {
    case 'container':
      return host ? sorted((await listContainers(host, { limit: 500 })).items.map((c) => c.name)) : []
    case 'stack':
      return host ? sorted((await getStacks(host)).stacks.map((x) => x.name)) : []
    case 'network':
      return host ? sorted((await listNetworks(host, { limit: 500 })).items.map((n) => n.name)) : []
    case 'volume':
      return host ? sorted((await listVolumes(host, { limit: 500 })).items.filter((v) => !unnamed(v)).map((v) => v.name)) : []
    case 'machine':
      return sorted((await listMachines({ limit: 500 })).items.map((m) => m.name))
  }
  return []
}
