// Hosts and their Docker data as the browser API delivers them (architecture 7.2, prompt
// 6.18): agents and the server's own host alike. Hidden values arrive as ***; a reveal
// brings the plaintext into the memory of the page only.
import { get, post, put } from './api'
import type { Host, Reach } from './agents'
import type { HostIntegrations } from './integrations'
import type { UpdateStatus } from './updates'

export interface HostInfo {
  name: string
  own?: boolean
  site?: string
  reach: Reach
  since?: string
  last_contact?: string
  muted?: { until: string; reason?: string }
  version?: string
  platform?: string
  clock_skew_seconds?: number
  collected?: string
  /** IANA name from _rosdock.yml (prompt 8.1). */
  timezone?: string
  /** The machine the host runs on, as its file names it (6.24). */
  machine?: { name: string; kind?: 'vm' | 'lxc' | 'bare-metal'; vmid?: number }
}

export interface Counts {
  containers: number
  running: number
  unhealthy: number
  /** Containers with access to the Docker socket. */
  sockets?: number
  /** Stopped, Sablier starts them on demand (D-70, D-123). */
  sleeping?: number
  /** Routes without protection, apart from own login and public (6.15). */
  open_routes?: number
  volumes: number
  orphaned_volumes: number
  images: number
  orphaned_images: number
  networks: number
  empty_networks: number
  /** Findings with level error and warning that are not hidden (D-122). */
  errors?: number
  warnings?: number
  /** Containers with a new image under their tag, a higher tag, a pulled image (D-129). */
  updates?: number
  upgrades?: number
  pulled?: number
}

export interface HostRow extends HostInfo {
  docker_version?: string
  operating_system?: string
  system_time?: string
  counts: Counts
  /** What its containers used, now and over 24 hours; missing without a value in them (D-174). */
  usage?: HostUsage
}

/** The shares of the CPUs and the memory of a host that its containers used, in percent. */
export interface HostUsage {
  /** Unix seconds of the newest value. */
  at: number
  /** The newest value is older than three intervals of measuring: cpu and memory are null. */
  stale?: boolean
  cpu: number | null
  memory: number | null
  /** The means of the 96 quarter hours of the last 24 hours, oldest first. */
  cpu_24h: (number | null)[]
  memory_24h: (number | null)[]
}

export interface UsageTotal {
  count: number
  active: number
  size_bytes: number
  reclaimable_bytes: number
}

export interface DiskUsage {
  collected: string
  images: UsageTotal
  containers: UsageTotal
  volumes: UsageTotal
  build_cache: UsageTotal
}

/** How a person gets to a host to update it by hand (D-145). */
export interface HostAccess {
  /** An address such as root@192.168.1.5. */
  ssh?: string
  /** The link that opens the program for ssh on the computer of the person. */
  ssh_link?: string
  /** A page that leads to a terminal of the host, such as one of MeshCentral. */
  url?: string
  /** Updates any stack of the host; {stack} becomes its name. */
  command?: string
}

export interface HostDetail extends HostInfo {
  access?: HostAccess
  /** The switches of this host and the global ones it follows (D-158). */
  integrations: HostIntegrations
  host?: Host & { storage_driver?: string }
  disk_usage?: DiskUsage
  counts: Counts
}

export interface Page<T> {
  items: T[]
  total: number
}

/** The containers of one Compose stack of a host; without project those outside a stack. */
export interface StackCount {
  project?: string
  containers: number
  running: number
}

/** The container list; stacks (with group=stack) count all containers, also those not listed. */
export interface ContainerPage extends Page<ContainerRow> {
  stacks?: StackCount[]
}

export interface Port {
  port: number
  proto: string
  host_ip?: string
  host_port?: number
}

export interface ContainerRow {
  id: string
  name: string
  image: string
  state: string
  health?: string
  started_at?: string
  finished_at?: string
  exit_code?: number
  restart_count?: number
  project?: string
  service?: string
  ports?: Port[]
  /** The update state of its image (D-129) and a higher tag, if there is one. */
  update?: string
  newer?: string
}

export interface Endpoint {
  network: string
  network_id: string
  ipv4?: string
  ipv6?: string
  gateway?: string
  mac?: string
  aliases?: string[]
  dns_names?: string[]
  /** The addresses fixed in the Compose file (ipv4_address, ipv6_address), D-124. */
  fixed_ipv4?: string
  fixed_ipv6?: string
}

export interface Mount {
  type: string
  name?: string
  source?: string
  destination: string
  driver?: string
  rw: boolean
}

export interface Resources {
  nano_cpus?: number
  cpu_shares?: number
  cpu_quota?: number
  cpu_period?: number
  cpuset_cpus?: string
  memory_bytes?: number
  memory_reservation_bytes?: number
  memory_swap_bytes?: number
  pids_limit?: number
  shm_size_bytes?: number
}

export interface Container {
  id: string
  name: string
  image: string
  image_id: string
  created?: string
  state: string
  health?: string
  started_at?: string
  finished_at?: string
  exit_code?: number
  oom_killed?: boolean
  restart_count?: number
  restart_policy?: string
  restart_max?: number
  labels?: Record<string, string>
  ports?: Port[]
  network_mode?: string
  networks?: Endpoint[]
  /** Further names in /etc/hosts of the container: "name:address" or "name=address" (D-124). */
  extra_hosts?: string[]
  mounts?: Mount[]
  resources?: Resources
  user?: string
  privileged?: boolean
  read_only?: boolean
  cap_add?: string[]
  cap_drop?: string[]
  devices?: string[]
  security_opt?: string[]
  pid_mode?: string
  ipc_mode?: string
  healthcheck?: Healthcheck
  entrypoint?: string[]
  cmd?: string[]
  env?: string[]
  working_dir?: string
  hostname?: string
  log_driver?: string
  log_options?: Record<string, string>
  truncated?: boolean
}

export interface ContainerDetail {
  container: Container
  /** The update state of its image (D-129); missing while the server checks nothing. */
  update?: UpdateStatus
  collected: string
  timezone?: string
  system_time?: string
}

export interface VolumeRow {
  name: string
  driver: string
  scope?: string
  created?: string
  options?: Record<string, string>
  labels?: Record<string, string>
  size_bytes: number
  project?: string
  used_by: string[]
  orphaned: boolean
}

export interface ImageRow {
  id: string
  tags?: string[]
  digests?: string[]
  created?: string
  size_bytes: number
  labels?: Record<string, string>
  used_by: string[]
  orphaned: boolean
  /** The update state of its containers, the one needing most action (D-129). */
  update?: string
  /** The higher tag, for an upgrade. */
  newer?: string
}

export interface Member {
  container: string
  ipv4?: string
  ipv6?: string
  aliases?: string[]
}

export interface NetworkRow {
  id: string
  name: string
  driver: string
  scope?: string
  created?: string
  internal?: boolean
  attachable?: boolean
  ipam_driver?: string
  subnets?: { subnet: string; gateway?: string; ip_range?: string }[]
  options?: Record<string, string>
  labels?: Record<string, string>
  members: Member[]
  empty: boolean
}

/** A hidden value: an environment variable or a label by name, an argument by index. */
export type ValueRef =
  | { kind: 'env' | 'label'; name: string }
  | { kind: 'cmd' | 'entrypoint' | 'healthcheck'; index: number }

export interface RevealedValue {
  kind: string
  name?: string
  index?: number
  value: string
}

/** Query of a list (architecture 7.2): text, sort key, page and the filters of the list. */
export type ListQuery = Record<string, string | number | undefined>

const enc = encodeURIComponent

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

const base = (host: string) => `/api/hosts/${enc(host)}`

export const listHosts = (q: ListQuery = {}) => get<Page<HostRow>>(`/api/hosts${query(q)}`)
export const getHost = (host: string) => get<HostDetail>(base(host))
/**
 * The ways into a host as one field holds them, one per line: a line with http:// or
 * https:// is the web page, any other the ssh address, also when typed as a whole command
 * ("ssh root@…"). At most one of each kind: `twice` names the kind given more than once.
 */
export function splitAccess(text: string): { ssh: string; url: string; twice?: 'ssh' | 'url' } {
  const out: { ssh: string; url: string; twice?: 'ssh' | 'url' } = { ssh: '', url: '' }
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line) {
      continue
    }
    const kind = /^https?:\/\//i.test(line) ? 'url' : 'ssh'
    if (out[kind]) {
      out.twice ??= kind
      continue
    }
    out[kind] = kind === 'ssh' ? line.replace(/^ssh\s+/i, '') : line
  }
  return out
}

/** The same ways as lines for the field: the ssh address first, then the page. */
export const joinAccess = (a?: Pick<HostAccess, 'ssh' | 'url'>) => [a?.ssh, a?.url].filter(Boolean).join('\n')

/** putHostAccess sets how a person gets to the host; what is empty is removed. */
export const putHostAccess = (host: string, a: Pick<HostAccess, 'ssh' | 'url' | 'command'>) => put<void>(`${base(host)}/access`, a)
export const listContainers = (host: string, q: ListQuery = {}) => get<ContainerPage>(`${base(host)}/containers${query(q)}`)
export const getContainer = (host: string, key: string) => get<ContainerDetail>(`${base(host)}/containers/${enc(key)}`)
export const listVolumes = (host: string, q: ListQuery = {}) => get<Page<VolumeRow>>(`${base(host)}/volumes${query(q)}`)
export const listImages = (host: string, q: ListQuery = {}) => get<Page<ImageRow>>(`${base(host)}/images${query(q)}`)
export const listNetworks = (host: string, q: ListQuery = {}) => get<Page<NetworkRow>>(`${base(host)}/networks${query(q)}`)

/** reveal asks the host for one hidden value of a container, or for all of them (D-82). */
export function reveal(host: string, container: string, ref: ValueRef | 'all') {
  return post<{ values: RevealedValue[] }>(`${base(host)}/containers/${enc(container)}/reveal`, ref === 'all' ? { all: true } : { value: ref })
}

/** unnamed reports a volume that Docker named itself: 64 hex digits (D-144). */
export const unnamed = (v: Pick<VolumeRow, 'name'>) => /^[0-9a-f]{64}$/.test(v.name)

/** The mark of a hidden value (prompt 6.18). */
export const MASK = '***'

/** hidden reports whether a text holds a hidden value. */
export function hidden(text: string): boolean {
  return text.includes(MASK)
}

/** splitEnv splits NAME=value; an entry without = has no value. */
export function splitEnv(entry: string): [string, string] {
  const i = entry.indexOf('=')
  return i < 0 ? [entry, ''] : [entry.slice(0, i), entry.slice(i + 1)]
}

/** refKey names a value in the map of revealed values of a page. */
export function refKey(v: { kind: string; name?: string; index?: number }): string {
  return v.kind === 'env' || v.kind === 'label' ? `${v.kind}:${v.name ?? ''}` : `${v.kind}:${v.index ?? 0}`
}

/** hiddenRefs lists every hidden value of a container, for "reveal all". */
export function hiddenRefs(c: Container): ValueRef[] {
  const out: ValueRef[] = []
  for (const e of c.env ?? []) {
    const [name, value] = splitEnv(e)
    if (hidden(value)) {
      out.push({ kind: 'env', name })
    }
  }
  for (const [name, value] of Object.entries(c.labels ?? {}).sort(([a], [b]) => a.localeCompare(b))) {
    if (hidden(value)) {
      out.push({ kind: 'label', name })
    }
  }
  const args = (kind: 'entrypoint' | 'cmd' | 'healthcheck', list: string[] | undefined) =>
    (list ?? []).forEach((a, index) => {
      if (hidden(a)) {
        out.push({ kind, index })
      }
    })
  args('entrypoint', c.entrypoint)
  args('cmd', c.cmd)
  args('healthcheck', c.healthcheck?.test)
  return out
}

/** shortID shows the first 12 hex digits of an ID, as Docker does. */
export function shortID(id: string): string {
  return id.replace(/^sha256:/, '').slice(0, 12)
}

/** utcOffset reads the offset of an RFC 3339 time, such as +01:00 or Z (prompt 6.18: the host's clock). */
export function utcOffset(rfc3339: string): string {
  const m = /(Z|[+-]\d{2}:\d{2})$/.exec(rfc3339)
  if (!m) {
    return ''
  }
  return m[1] === 'Z' ? '+00:00' : (m[1] ?? '')
}

/** zoneOf is the zone of a host for its times (prompt 8.1). */
export function zoneOf(h: { timezone?: string; system_time?: string; host?: { system_time?: string } } | null | undefined) {
  if (!h) {
    return undefined
  }
  return { timezone: h.timezone, offset: utcOffset(h.system_time ?? h.host?.system_time ?? '') || undefined }
}

/**
 * portLines writes the ports of a container short, for a table: a port published
 * on every address (0.0.0.0 or ::) without the address, so that its IPv4 and IPv6 entries
 * become one line; a port on one address keeps it. The page of the container shows them all.
 */
export function portLines(ports: Port[] | undefined): string[] {
  const out: string[] = []
  for (const p of ports ?? []) {
    let line = `${p.port}/${p.proto}`
    if (p.host_port) {
      const ip = p.host_ip ?? ''
      const at = ip === '' || ip === '0.0.0.0' || ip === '::' ? '' : ip.includes(':') ? `[${ip}]:` : `${ip}:`
      line = `${at}${p.host_port} → ${line}`
    }
    if (!out.includes(line)) {
      out.push(line)
    }
  }
  return out
}

/**
 * containerParts splits the containers of a host for the ring of the host list:
 * running (healthy or without a healthcheck), running but unhealthy, sleeping (stopped, Sablier
 * starts them on demand, D-123) and not running. The parts add up to the whole.
 */
export function containerParts(c: Pick<Counts, 'containers' | 'running' | 'unhealthy' | 'sleeping'>): {
  running: number
  unhealthy: number
  sleeping: number
  stopped: number
} {
  const unhealthy = Math.min(c.unhealthy, c.running)
  const down = Math.max(0, c.containers - c.running)
  const sleeping = Math.min(c.sleeping ?? 0, down)
  return { running: c.running - unhealthy, unhealthy, sleeping, stopped: down - sleeping }
}

/** The health check of a container; disabled: switched off for it, also when its image has one. */
export interface Healthcheck {
  disabled?: boolean
  test: string[]
  interval_ms?: number
  timeout_ms?: number
  start_period_ms?: number
  retries?: number
}

/** healthcheckOff says whether the check is switched off; an older agent sends the test NONE. */
export function healthcheckOff(h: Healthcheck): boolean {
  return h.disabled === true || h.test[0] === 'NONE'
}

/**
 * liveHealth is the health of a container that holds: only a running or paused one has one. Docker
 * keeps the health of a stopped container and marks it unhealthy, which an older agent sends.
 */
export function liveHealth(state: string, health?: string): string {
  return state === 'running' || state === 'paused' ? (health ?? '') : ''
}

/** stateTone colours a container state; never the only sign, the text is always there. */
export function stateTone(state: string, health?: string): 'ok' | 'warn' | 'error' | 'muted' {
  health = liveHealth(state, health)
  if (health === 'unhealthy' || state === 'dead' || state === 'restarting') {
    return 'error'
  }
  if (state === 'running') {
    return health === 'starting' ? 'warn' : 'ok'
  }
  return state === 'paused' ? 'warn' : 'muted'
}

/**
 * extraHost splits an entry of extra_hosts into name and address, as netview.ParseExtraHost on
 * the server: "name=address" or "name:address", brackets around an IPv6 address dropped.
 */
export function extraHost(entry: string): { name: string; address: string } {
  const i = entry.includes('=') ? entry.indexOf('=') : entry.indexOf(':')
  if (i < 0) {
    return { name: entry, address: '' }
  }
  const address = entry.slice(i + 1).trim()
  return { name: entry.slice(0, i).trim(), address: address.startsWith('[') && address.endsWith(']') ? address.slice(1, -1) : address }
}
