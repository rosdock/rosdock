// The routes of a host (prompt 6.15, stage A4.3.1): its reverse proxies and the ways in
// through them, from GET /api/hosts/{agent}/routes. Lists and the graph show a state always
// with colour, symbol and word (6.15, prompt 9).
import { get, put } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'
import type { DNSResult } from './dnscheck'

export type Exposure = 'internet' | 'lan' | 'vpn' | 'local'
export type RouteState = 'protected' | 'app-login' | 'public' | 'custom' | 'open' | 'redirect' | 'catch-all'
export type ProtectionKind = 'login' | 'basic' | 'ip-allowlist' | 'mtls' | 'app-login' | 'public' | 'custom'

export interface Protection {
  kind: ProtectionKind
  /** The login service or auth_providers entry; for custom what was not evaluated. */
  provider?: string
  /** For public: rosdock.auth.reason. */
  reason?: string
  /** For an IP filter (D-139): its ranges, how far they let requests come from, or why not. */
  ranges?: string
  limit?: Exposure
  note?: 'ip-strategy' | 'tunnel' | 'docker-networks' | 'docker-unknown' | 'invalid-range'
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
  /** How far the entry point reaches when an IP filter narrows exposure (D-139). */
  listener_exposure?: Exposure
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
  /** The dnsweaver of the host that makes a DNS record for the host names (D-149). */
  dns?: string
  /** Entry points the Traefik router names that the proxy does not have, as written (D-190). */
  missing_entrypoints?: string[]
  /** Entry points of the proxy spelled like one of missing_entrypoints in another case. */
  missing_like?: string[]
}

/** A container Sablier looks after, from its labels and the middlewares in front (D-148). */
export interface Sleeper {
  container: string
  groups?: string[]
  /** When Sablier keeps it running, as written. */
  running_hours?: string
  running_days?: string
  /** Labels Sablier cannot read and ignores. */
  invalid?: string[]
  /** The routes that start it; session is how long it stays after a request. */
  wakes?: { proxy: string; hosts?: string[]; paths?: string[]; session?: string }[]
}

export interface DNSRecord {
  container: string
  name: string
  /** Missing: the default of dnsweaver, as is a missing target. */
  type?: string
  target?: string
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
  /** The settings behind it, by level (D-117). */
  levels: RouteLevels
  proxies: Proxy[]
  routes: Route[]
  sablier?: string[]
  sleepers?: Sleeper[]
  /** container: the running dnsweaver of the host; records: those of its own labels. */
  dns?: { container?: string; records?: DNSRecord[] }
  /** The results of the DNS check (D-162); null while it is off for the host. */
  dns_check?: DNSResult[] | null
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

/**
 * linkOf makes a link from an address of an HTTP route (D-139): https, a plain host name
 * (no wildcard, no pattern) and a plain path. Anything else gets no link, rather than one
 * that leads somewhere else. A health check or a redirect is no page to open.
 */
export function linkOf(r: Pick<Route, 'proto' | 'kind' | 'health_only'>, addr: string): string | undefined {
  if (r.proto !== 'http' || r.kind !== 'service' || r.health_only) {
    return undefined
  }
  const m = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+)(\/[A-Za-z0-9._~\-/]*)?$/i.exec(addr)
  if (!m || addr.length > 512) {
    return undefined
  }
  return `https://${m[1]?.toLowerCase()}${m[5] ?? ''}`
}

/**
 * routeOff: Traefik turns the router off, as it has none of the entry points the router names
 * (D-190). With some of them it uses the route on the others only.
 */
export function routeOff(r: Pick<Route, 'listeners' | 'missing_entrypoints'>): boolean {
  const missing = r.missing_entrypoints ?? []
  return missing.length > 0 && (r.listeners ?? []).every((l) => missing.includes(l))
}

/** targetText names where a route leads: "whoami:80", an address, or "–". */
export function targetText(r: Pick<Route, 'target'>): string {
  const tg = r.target
  if (tg.container) {
    return tg.port ? `${tg.container}:${tg.port}` : tg.container
  }
  return tg.address || '–'
}

// The route settings of one level (D-117): the keys internet, vpn_cidrs, proxies and
// auth_providers of /_rosdock.yml, of a site in it, or of the file of a host.

export type Inbound = Internet['inbound']
export type Outbound = Internet['outbound']
export type SettingsLevel = 'global' | 'site' | 'agent'

export const INBOUNDS: Inbound[] = ['public', 'forwarded', 'none']
export const OUTBOUNDS: Outbound[] = ['direct', 'proxy', 'none']
export const EXPOSURES: Exposure[] = ['internet', 'lan', 'vpn', 'local']
/** Kinds of proxies; none says that a container recognised by its image is no proxy. */
export const PROXY_KINDS = ['traefik', 'caddy', 'nginx-proxy', 'swag', 'cloudflared', 'npm', 'none'] as const
export const AUTH_KINDS = ['login', 'basic', 'ip-allowlist', 'mtls', 'custom'] as const

export interface ProxySettings {
  kind: string
  entrypoints: Record<string, Exposure> | null
}

export interface AuthProviderSettings {
  kind: string
  match: { traefik_middlewares: string[] | null; forward_auth_urls: string[] | null; images: string[] | null }
}

export interface RouteLevel {
  /** An empty direction is not set at this level. */
  internet: { inbound: Inbound | ''; outbound: Outbound | '' }
  vpn_cidrs: string[]
  proxies: Record<string, ProxySettings>
  auth_providers: Record<string, AuthProviderSettings>
}

export interface RouteLevels {
  global: RouteLevel
  site?: string
  site_level?: RouteLevel
  agent?: RouteLevel
}

export interface RouteSettingsPage extends RouteLevels {
  problem?: { path: string; message: string }
}

export const getRouteSettings = () => get<RouteSettingsPage>('/api/settings/routes')

/** putRouteSettings writes a level: name is the site or the host, empty for all hosts. */
export function putRouteSettings(level: SettingsLevel, name: string, l: RouteLevel) {
  switch (level) {
    case 'site':
      return put<void>(`/api/sites/${enc(name)}/route-settings`, l)
    case 'agent':
      return put<void>(`/api/hosts/${enc(name)}/route-settings`, l)
    default:
      return put<void>('/api/settings/routes', l)
  }
}

/** Where a value comes from that a level does not set itself. */
export interface Inherited<V> {
  value: V
  /** global, site, or default: rosdock assumes it. */
  from: 'global' | 'site' | 'default'
}

/** The levels above a level, the nearest first. */
function above(levels: RouteLevels, level: SettingsLevel): { l: RouteLevel; from: 'global' | 'site' }[] {
  const out: { l: RouteLevel; from: 'global' | 'site' }[] = []
  if (level === 'agent' && levels.site_level) {
    out.push({ l: levels.site_level, from: 'site' })
  }
  if (level !== 'global') {
    out.push({ l: levels.global, from: 'global' })
  }
  return out
}

/** inheritedInternet says what a level gets when it does not set a direction (D-66). */
export function inheritedInternet(levels: RouteLevels, level: SettingsLevel): { inbound: Inherited<Inbound>; outbound: Inherited<Outbound> } {
  const up = above(levels, level)
  const inb = up.find((u) => u.l.internet.inbound)
  const outb = up.find((u) => u.l.internet.outbound)
  return {
    inbound: inb ? { value: inb.l.internet.inbound as Inbound, from: inb.from } : { value: 'public', from: 'default' },
    outbound: outb ? { value: outb.l.internet.outbound as Outbound, from: outb.from } : { value: 'direct', from: 'default' },
  }
}

/** inheritedVPN are the ranges of the levels above; they apply together with a level's own. */
export function inheritedVPN(levels: RouteLevels, level: SettingsLevel): string[] {
  return [...new Set(above(levels, level).flatMap((u) => u.l.vpn_cidrs))]
}

/** inheritedAuth are the login services of all hosts that a host has unless it replaces them. */
export function inheritedAuth(levels: RouteLevels, level: SettingsLevel): string[] {
  return level === 'agent' ? Object.keys(levels.global.auth_providers).sort() : []
}

export interface ProxyRow {
  container: string
  kind: string
  entrypoints: { name: string; exposure: Exposure }[]
}

export interface AuthRow {
  name: string
  kind: string
  middlewares: string
  urls: string
  images: string
}

/** RouteForm is a level as the form edits it: lists one per line, maps as rows. */
export interface RouteForm {
  inbound: Inbound | ''
  outbound: Outbound | ''
  vpn: string
  proxies: ProxyRow[]
  auth: AuthRow[]
}

const lines = (list: string[] | null | undefined) => (list ?? []).join('\n')
const split = (text: string) =>
  text
    .split(/[\s,]+/)
    .map((v) => v.trim())
    .filter(Boolean)

export function formOf(l: RouteLevel): RouteForm {
  return {
    inbound: l.internet.inbound,
    outbound: l.internet.outbound,
    vpn: lines(l.vpn_cidrs),
    proxies: Object.keys(l.proxies)
      .sort()
      .map((container) => {
        const p = l.proxies[container] as ProxySettings
        return {
          container,
          kind: p.kind,
          entrypoints: Object.keys(p.entrypoints ?? {})
            .sort()
            .map((name) => ({ name, exposure: (p.entrypoints ?? {})[name] as Exposure })),
        }
      }),
    auth: Object.keys(l.auth_providers)
      .sort()
      .map((name) => {
        const a = l.auth_providers[name] as AuthProviderSettings
        return { name, kind: a.kind, middlewares: lines(a.match.traefik_middlewares), urls: lines(a.match.forward_auth_urls), images: lines(a.match.images) }
      }),
  }
}

/** twice names the first container, entry point or login service the form holds twice. */
export function twice(f: RouteForm): string {
  const seen = (names: string[]) => names.find((n, i) => n !== '' && names.indexOf(n) !== i) ?? ''
  for (const p of f.proxies) {
    const e = seen(p.entrypoints.map((e) => e.name.trim()))
    if (e) {
      return `${p.container.trim()}: ${e}`
    }
  }
  return seen(f.proxies.map((p) => p.container.trim())) || seen(f.auth.map((a) => a.name.trim()))
}

export function levelOf(f: RouteForm): RouteLevel {
  const proxies: Record<string, ProxySettings> = {}
  for (const p of f.proxies) {
    const eps: Record<string, Exposure> = {}
    for (const e of p.entrypoints) {
      if (e.name.trim()) {
        eps[e.name.trim()] = e.exposure
      }
    }
    proxies[p.container.trim()] = { kind: p.kind, entrypoints: Object.keys(eps).length ? eps : null }
  }
  const auth: Record<string, AuthProviderSettings> = {}
  for (const a of f.auth) {
    auth[a.name.trim()] = { kind: a.kind, match: { traefik_middlewares: split(a.middlewares), forward_auth_urls: split(a.urls), images: split(a.images) } }
  }
  return { internet: { inbound: f.inbound, outbound: f.outbound }, vpn_cidrs: split(f.vpn), proxies, auth_providers: auth }
}
