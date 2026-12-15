// The routes of a host (prompt 6.15, stage A4.3.1): its reverse proxies and the ways in
// through them, from GET /api/hosts/{agent}/routes. Lists and the graph show a state always
// with colour, symbol and word (6.15, prompt 9).
import { get } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'

export type Exposure = 'internet' | 'lan' | 'vpn' | 'local'
export type RouteState = 'protected' | 'app-login' | 'public' | 'custom' | 'open' | 'redirect' | 'catch-all'
export type ProtectionKind = 'login' | 'basic' | 'ip-allowlist' | 'mtls' | 'app-login' | 'public' | 'custom'

export interface Protection {
  kind: ProtectionKind
  /** The login service or auth_providers entry; for custom what was not evaluated. */
  provider?: string
  /** For public: rosdock.auth.reason. */
  reason?: string
}

export interface RouteTarget {
  container?: string
  port?: number
  /** As written, when it is no container of the host. */
  address?: string
  state?: string
}

export interface Route {
  proxy: string
  proxy_kind: string
  name?: string
  proto: string
  /** Empty: every host name. */
  hosts?: string[]
  /** Empty: every path. */
  paths?: string[]
  rule?: string
  listeners?: string[]
  target: RouteTarget
  exposure: Exposure
  protection?: Protection[]
  state: RouteState
  kind: 'service' | 'redirect' | 'catch-all'
  source: 'label' | 'file'
  file?: string
  health_only?: boolean
  /** The target is stopped and Sablier starts it on demand: no problem (D-70). */
  sleeping?: boolean
  /** The image is a known application with its own login (D-121). */
  app_login_known?: boolean
}

export interface Listener {
  name: string
  port?: number
  exposure: Exposure
  from_settings?: boolean
}

export interface FileStatus {
  mount: string
  path?: string
  read: boolean
  /** file.missing, file.outside, file.unsupported, file.invalid, file.too_many */
  note?: string
}

export interface Proxy {
  container: string
  kind: string
  from_settings?: boolean
  listeners?: Listener[]
  exposure: Exposure | ''
  /** proxy.npm, proxy.tunnel_remote, proxy.no_config */
  not_evaluated?: string
  files?: FileStatus[]
}

export interface RouteCounts {
  open: number
  app_login: number
  public: number
  protected: number
  custom: number
}

export interface Internet {
  inbound: 'public' | 'forwarded' | 'none'
  outbound: 'direct' | 'proxy' | 'none'
  /** inbound is written at a level of the host (D-119). */
  inbound_set: boolean
}

export interface RoutesPage {
  host: string
  collected?: string
  internet: Internet
  proxies: Proxy[]
  routes: Route[]
  sablier?: string[]
  counts: RouteCounts
}

const enc = encodeURIComponent

/** getRoutes reads the routes of a host; with container only those to and through it. */
export const getRoutes = (host: string, container?: string) =>
  get<RoutesPage>(`/api/hosts/${enc(host)}/routes${container ? `?container=${enc(container)}` : ''}`)

/** The colour and symbol of each state (6.15). */
export const stateLook: Record<RouteState, { tone: Tone; icon: IconName }> = {
  protected: { tone: 'ok', icon: 'lock' },
  'app-login': { tone: 'warn', icon: 'lockApp' },
  public: { tone: 'quiet', icon: 'globe' },
  custom: { tone: 'quiet', icon: 'help' },
  open: { tone: 'error', icon: 'unlock' },
  redirect: { tone: 'quiet', icon: 'arrowRight' },
  'catch-all': { tone: 'quiet', icon: 'arrowRight' },
}

/** Names of the login services rosdock recognises, as their makers write them. */
const providerNames: Record<string, string> = {
  authentik: 'Authentik',
  authelia: 'Authelia',
  'oauth2-proxy': 'oauth2-proxy',
  tinyauth: 'Tinyauth',
  'traefik-forward-auth': 'traefik-forward-auth',
  vouch: 'Vouch Proxy',
  'cloudflare-access': 'Cloudflare Access',
  ldap: 'LDAP',
}

export const providerName = (p: string) => providerNames[p] ?? p

type T = (key: string, values?: Record<string, unknown>) => string

/** protectionText names one protection: "Login: Authentik", "Basic Auth", "public: webhook", … */
export function protectionText(p: Protection, t: T): string {
  switch (p.kind) {
    case 'login':
      return p.provider ? t('routes.prot.loginBy', { provider: providerName(p.provider) }) : t('routes.prot.login')
    case 'public':
      return p.reason ? t('routes.prot.publicWhy', { reason: p.reason }) : t('routes.prot.public')
    default:
      return t(`routes.prot.${p.kind}`)
  }
}

/** The protections that give a route its state: for a protected route the protecting ones. */
export function deciding(r: Pick<Route, 'state' | 'protection'>): Protection[] {
  const ps = r.protection ?? []
  switch (r.state) {
    case 'protected':
      return ps.filter((p) => p.kind === 'login' || p.kind === 'basic' || p.kind === 'ip-allowlist' || p.kind === 'mtls')
    case 'app-login':
      return ps.filter((p) => p.kind === 'app-login')
    case 'public':
      return ps.filter((p) => p.kind === 'public')
    case 'custom':
      return ps.filter((p) => p.kind === 'custom')
    default:
      return []
  }
}

/** stateText is the word of a route's state, with what protects it: "Login: Authentik · IP filter". */
export function stateText(r: Pick<Route, 'state' | 'protection'>, t: T): string {
  const ps = deciding(r)
  if (r.state === 'custom' || ps.length === 0) {
    return t(`routes.state.${r.state}`)
  }
  return [...new Set(ps.map((p) => protectionText(p, t)))].join(' · ')
}

/** address is host and path of a route as one text: "a.example.org/api", "*" for every host. */
export function address(r: Pick<Route, 'hosts' | 'paths'>): string[] {
  const hosts = r.hosts?.length ? r.hosts : ['*']
  const paths = r.paths?.length ? r.paths : ['']
  const out: string[] = []
  for (const h of hosts) {
    for (const p of paths) {
      out.push(p && p !== '/' ? `${h}${p.startsWith('/') ? '' : '/'}${p}` : h)
    }
  }
  return out
}

/** targetText names where a route leads: "whoami:80", an address, or "–". */
export function targetText(r: Pick<Route, 'target'>): string {
  const tg = r.target
  if (tg.container) {
    return tg.port ? `${tg.container}:${tg.port}` : tg.container
  }
  return tg.address || '–'
}
