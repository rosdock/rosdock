// The endpoints of stage A4.2 (architecture 7.2): graph and IP plan of a host, the settings
// ip_plan and graph, network colours, machines, sites, the overview and the search.
import { del, get, put } from './api'
import type { HostInfo, ListQuery, Page, Port } from './hosts'
import type { Exposure, Internet, RouteLevels, RouteState } from './routes'
import type { ThresholdLevels } from './thresholds'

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

/** The filter value for hosts and machines without a site or machine. */
export const NONE = '-'

// --- graph (D-101) ---------------------------------------------------------

export interface PurposeInfo {
  name: string
  label: string
  cidr: string
  pattern: string
  hub?: string
  color: string
  text_color: string
}

export type NetworkKind = 'stack' | 'host' | 'system'
export type ColorSource = 'agent' | 'global' | 'label' | 'purpose' | 'auto'

export interface GraphNetwork {
  id: string
  name: string
  project?: string
  driver: string
  internal?: boolean
  subnets: string[]
  /** A purpose of ip_plan, or stack, host or system (D-67). */
  purpose: string
  service?: string
  hub?: string
  color: string
  color_source: ColorSource
  text_color: string
  members: string[]
  /** Names that lead somewhere in this network: aliases and extra_hosts (D-124). */
  names?: NetName[]
}

export interface NetName {
  name: string
  /** The container it leads to; absent if no container has the address. */
  container?: string
  source: 'alias' | 'extra_hosts'
  /** For extra_hosts: the container whose entry it is, and the address it names. */
  from?: string
  address?: string
  /** The address of the target is fixed in the Compose file. */
  fixed?: boolean
  /** When the target is a reverse proxy: the state of the route with this host name. */
  protection?: RouteState
}

export interface GraphEndpoint {
  network: string
  ipv4?: string
  ipv6?: string
}

export interface GraphContainer {
  id: string
  name: string
  project?: string
  service?: string
  image: string
  state: string
  health?: string
  role?: 'entry' | 'hub' | 'egress'
  shares?: string
  network_mode?: string
  networks: GraphEndpoint[]
  ports: Port[]
  /** How the container reaches the internet (D-66, D-74): the globe. */
  outbound: Outbound
  /** How far it is reached from outside the host; absent: from the host only. */
  reach?: Reach
  /** Stopped, Sablier starts it on demand (D-70). */
  sleeping?: boolean
}

export interface EgressVia {
  proxy: string
  network: string
  online: boolean
}

export interface Outbound {
  /** direct, proxy (only through an egress proxy or the host's proxy), none */
  mode: 'direct' | 'proxy' | 'none'
  via?: EgressVia[]
  /** Reaches an egress proxy but can go around it. */
  bypass?: boolean
  /** Names of set proxy variables, never their values. */
  proxy_vars?: string[]
}

export interface Reach {
  exposure: Exclude<Exposure, 'local'>
  /** The weakest route at that exposure; open for a published port; absent for a proxy. */
  state?: RouteState
  /** A published port, past every reverse proxy. */
  direct?: boolean
  routes?: number
  /** A recognised reverse proxy (D-73). */
  proxy?: boolean
  /** A line from the internet cloud. */
  cloud?: boolean
}

export interface GraphInternet extends Internet {
  /** Draw the internet cloud: something is reached from the internet. */
  cloud: boolean
}

export interface GraphSettings {
  collapse_networks_at: number
  lines_max_members: number
}

export interface GraphPage {
  host: string
  collected?: string
  settings: GraphSettings
  palette: string[]
  purposes: PurposeInfo[]
  networks: GraphNetwork[]
  containers: GraphContainer[]
  internet: GraphInternet
}

// --- IP plan (D-95, D-96) --------------------------------------------------

export interface IPPlanCell {
  purpose: string
  network: string
  subnet: string
  /** "" if the name does not follow the pattern of the purpose. */
  service?: string
}

export interface IPPlanRow {
  /** The service number: /24 steps from the start of the purpose ranges, from 1 (D-95). */
  number: number
  service: string
  cells: IPPlanCell[]
}

export interface GridNet {
  name: string
  subnet: string
  project?: string
}

export interface StackGrid {
  cidr: string
  /** /24 blocks in the range. */
  cells: number
  /** A cell names at most 8 networks; more counts the others. */
  used: { index: number; networks: GridNet[]; more?: number }[]
  reserved: number[]
  next_free?: string
}

export interface Legacy {
  network: string
  done: string[]
  open: string[]
  percent: number
}

export interface IPPlanPage {
  host: string
  purposes: PurposeInfo[]
  rows: IPPlanRow[]
  max_number: number
  next_number: number
  service_numbers: Record<string, number[]>
  stack?: StackGrid
  legacy?: Legacy
  forbidden_cidrs: string[]
  networks: string[]
  /** The Traefik proxies of the host: a hub among them needs traefik.docker.network (D-95). */
  traefik: string[]
  /** All reverse proxies of the host: at one that is a hub the planner offers an alias (D-124). */
  proxies?: string[]
}

export interface PurposeSettings {
  name: string
  cidr: string
  pattern: string
  hub: string
  label: string
  color: string
}

export interface IPPlanSettings {
  forbidden_cidrs: string[] | null
  legacy_network: string
  stack_cidr: string
  stack_reserved_cidrs: string[] | null
  purposes: PurposeSettings[]
}

export interface ViewSettings {
  ip_plan: IPPlanSettings
  graph: GraphSettings
  palette: string[]
  problem?: { path: string; message: string }
}

// --- sites and machines (D-98, D-99) --------------------------------------

export interface Note {
  code: string
  params: Record<string, string>
}

export interface SiteCard {
  name: string
  hosts: number
  unreachable: number
  docker_missing: number
  muted: number
  /** Agents created but never connected: no problem, they wait to be set up (D-110). */
  waiting: number
  containers: number
  running: number
  machines: number
  /** Findings with level error of its hosts, not hidden (D-94, D-122). */
  errors?: number
  /** Containers with a new image under their tag or a pulled one, and with a higher tag (D-129). */
  updates?: number
  upgrades?: number
}

export interface Overview {
  sites: SiteCard[]
  without_site?: SiteCard
  machines: number
  notes: Note[]
}

export type GuestKind = 'vm' | 'lxc' | 'bare-metal'

export interface GuestRow {
  name: string
  kind?: GuestKind
  vmid?: number
  host: boolean
  entered?: string
  reach?: HostInfo['reach']
  muted?: boolean
  own?: boolean
  since?: string
}

export interface MachineRow {
  name: string
  site?: string
  guests: GuestRow[]
  hosts: number
  unreachable: number
}

export interface Guest {
  name: string
  kind?: GuestKind | ''
  vmid?: number
}

export interface MachineSettings {
  site?: string
  guests: Guest[]
}

export interface MachinePage extends MachineRow {
  settings: MachineSettings
  notes: Note[]
}

/** The page of a site; machines is the list here, not the count of the card. */
export interface SitePage extends Omit<SiteCard, 'machines'> {
  timezone?: string
  machines: MachineRow[]
  notes: Note[]
  /** The route settings of a named site (D-117). */
  routes?: RouteLevels
  /** The thresholds of the metrics of a named site (D-174, step 6b). */
  thresholds?: ThresholdLevels
}

export interface HostMachine {
  name: string
  kind?: GuestKind | ''
  vmid?: number
}

// --- search (D-100) --------------------------------------------------------

export type HitKind = 'host' | 'site' | 'machine' | 'guest' | 'stack' | 'container' | 'network' | 'address' | 'task'

export interface Hit {
  kind: HitKind
  name: string
  host?: string
  machine?: string
  detail?: string
}

export interface SearchGroup {
  kind: HitKind
  hits: Hit[]
  total: number
}

/** The search needs at least this many characters (D-100). */
export const SEARCH_MIN = 2

// --- calls -----------------------------------------------------------------

const hostBase = (host: string) => `/api/hosts/${enc(host)}`

export const getGraph = (host: string) => get<GraphPage>(`${hostBase(host)}/graph`)
export const getIPPlan = (host: string) => get<IPPlanPage>(`${hostBase(host)}/ip-plan`)
export const getViewSettings = () => get<ViewSettings>('/api/settings/ip-plan')
export const putIPPlan = (s: IPPlanSettings) => put<{ near_protection: string[] }>('/api/settings/ip-plan', s)
export const putGraph = (g: GraphSettings) => put<void>('/api/settings/graph', g)

/** setNetworkColor sets the colour of a network for one host or, with host "", for all; color "" goes back to automatic (D-97). */
export const setNetworkColor = (network: string, color: string, host: string) =>
  put<{ near_protection: boolean }>('/api/networks/colors', { network, color, host })

export const getOverview = () => get<Overview>('/api/overview')
export const listSites = () => get<Page<SiteCard>>('/api/sites')
export const getSite = (site: string) => get<SitePage>(`/api/sites/${enc(site || NONE)}`)
export const listMachines = (q: ListQuery = {}) => get<Page<MachineRow>>(`/api/machines${query(q)}`)
export const getMachine = (name: string) => get<MachinePage>(`/api/machines/${enc(name)}`)
export const putMachine = (name: string, m: MachineSettings) => put<void>(`/api/machines/${enc(name)}`, m)
export const deleteMachine = (name: string) => del<void>(`/api/machines/${enc(name)}`)
export const putHostMachine = (host: string, m: HostMachine) => put<void>(`${hostBase(host)}/machine`, m)
export const deleteHostMachine = (host: string) => del<void>(`${hostBase(host)}/machine`)
export const putHostSite = (host: string, site: string) => put<void>(`${hostBase(host)}/site`, { site })
export const deleteHostSite = (host: string) => del<void>(`${hostBase(host)}/site`)
export const search = (q: string) => get<{ groups: SearchGroup[] }>(`/api/search${query({ q })}`)

/** The rule of site and machine names (D-98). */
export const SITE_NAME = /^[a-z0-9][a-z0-9_.-]{0,62}$/

/** A Proxmox VMID as the server takes it: 100 to 999 999 999 (rosdockyml.MinVMID, MaxVMID). */
export const VMID = /^[1-9]\d{2,8}$/

/**
 * noteTone: a machine written twice and contradicting sites are errors, the other notes
 * warnings; the same levels as their findings (findings.Settings on the server, D-94).
 */
export const noteTone = (n: Note): 'error' | 'warn' => (n.code === 'machine.duplicate' || n.code === 'site.conflict' ? 'error' : 'warn')

/** noteText translates a note about contradicting settings (D-94). */
export function noteText(n: Note, t: (key: string, values?: Record<string, unknown>) => string, te: (key: string) => boolean): string {
  const key = `notes.${n.code}`
  return te(key) ? t(key, n.params) : t('notes.unknown', { code: n.code })
}

/** problems of a site card: unreachable agents and hosts without Docker; muted ones are none (D-99). */
export function problems(c: Pick<SiteCard, 'unreachable' | 'docker_missing'>): number {
  return c.unreachable + c.docker_missing
}
