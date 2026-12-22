// Image updates (stage A4.4, D-129): what the server learned from the registries about the
// images of the containers. The states and the error codes of a check come from the server
// (internal/server/imageupd); their words come from the language files (updates.states,
// updates.checkErrors), as in docs/updates.md.
import { get, post, put } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'
import type { HostAccess, ListQuery, Page } from './hosts'

/** The update state of a container, in the order of how much it needs an action. */
export const STATES = ['update', 'moved', 'newer', 'error', 'ok', 'pending', 'local', 'pinned', 'skip', 'nocheck', 'off', 'unknown', 'none'] as const
export type UpdateState = (typeof STATES)[number]

/** The states that ask for something to be done: a new image, a pulled one, a higher tag. */
export const ACTION_STATES: readonly string[] = ['update', 'moved', 'newer']

/** The error codes of a check (imageupd.Err*). */
export const CHECK_ERRORS = [
  'not_allowed',
  'unauthorized',
  'not_found',
  'rate_limited',
  'status',
  'unreachable',
  'refused',
  'auth_refused',
  'no_digest',
  'bad_response',
  'no_platform',
  'no_created',
  'pattern',
  'unknown_label',
] as const

/** UpdateStatus is imageupd.Status: the state of one container. */
export interface UpdateStatus {
  state: string
  ref?: string
  newer?: string
  /** When the update or the higher tag appeared. */
  since?: string
  checked?: string
  error?: string
  /** The base of a self-built image, from the label rosdock.update.base or the Dockerfile. */
  base?: string
  /** Where the base comes from: "label" or "dockerfile", then with the file in the repo (D-130). */
  base_from?: string
  base_file?: string
  /** Why the Dockerfile names no base. */
  base_why?: string
  base_created?: string
  created?: string
  /** Also pulled, besides the state of a base. */
  moved?: boolean
  /** Label rosdock.update ("off", "digest"). */
  mode?: string
  /** Label rosdock.update.tags. */
  pattern?: string
  bad_base?: boolean
  /** For skip: the registry that is not allowed. */
  registry?: string
  local_build?: boolean
  digests?: string[]
  image_id?: string
  registry_digest?: string
  /** Link to the changelog (D-77, D-139). */
  changelog?: string
}

export interface UpdateSettings {
  check_interval_hours: number
  request_pause_seconds: number
  stale_after_days: number
  /** "" = the platform of the host. */
  platform: string
  /** Time of day "HH:MM" in the server's time zone at which the checks start (D-166); "" = none. */
  check_at: string
}

/** slotHours: hours that rounds at a fixed time of day can keep (D-166), as the server checks. */
export function slotHours(h: number): boolean {
  return h > 0 && (24 % h === 0 || h % 24 === 0)
}

export interface UpdateMeta {
  enabled: boolean
  running: boolean
  done: number
  total: number
  queue: number
  started?: string
  finished?: string
  next?: string
  /** When the last manual check was started. */
  manual_at?: string
  /** What started the running or the last round (D-143). */
  trigger?: 'manual' | 'schedule'
  /** The references waiting for a check asked by hand, next first. */
  asked?: string[]
  settings: UpdateSettings
}

export interface UpdateCounts {
  update: number
  newer: number
  moved: number
  /** Containers whose image had no update for a long time (stale_after_days). */
  stale?: number
}

export interface UpdateContainer {
  host: string
  site?: string
  id: string
  name: string
  /** The image as the container names it. */
  image: string
  project?: string
  service?: string
  /** The state of the container itself (running, exited ...). */
  state: string
  update: UpdateStatus
  /** Up to date, but its newest version is older than stale_after_days. */
  stale?: boolean
  /** Updates its image in its stack; only with an update or a pulled image (D-141, D-142). */
  command?: string
  /** The containers the command recreates: all of the stack that use the image. */
  command_for?: string[]
  /** Where a command of one's own comes from; none for the fixed Compose command. */
  command_from?: CommandFrom
  /** The command without ssh, when command starts with it (D-145). */
  command_there?: string
}

/** rule: from the settings of rosdock; host: from the page of the host; label: from rosdock.update.command on the container. */
export type CommandFrom = 'rule' | 'host' | 'label'

export interface UpdateGroup {
  /** The image checked; for a self-built image its base. */
  image: string
  base: boolean
  /** The state of its containers that needs the most action. */
  state: string
  newer?: string
  checked?: string
  error?: string
  /** One per stack with an update. */
  commands?: ImageCommand[]
  containers: UpdateContainer[]
}

/** Updates one image in one stack: all containers of the stack that use it (D-142). */
export interface ImageCommand {
  host: string
  project?: string
  containers: string[]
  command: string
  command_from?: CommandFrom
  /** The command without ssh, when command starts with it (D-145). */
  command_there?: string
  /** The stack has a command of its own and is only updated as a whole. */
  stack?: boolean
}

/** The containers of one Compose stack on one host; project "" are those outside a stack. */
export interface UpdateStack {
  host: string
  site?: string
  project?: string
  state: string
  command?: string
  command_from?: CommandFrom
  /** The command without ssh, when command starts with it (D-145). */
  command_there?: string
  containers: UpdateContainer[]
}

export interface UpdatesPage {
  /** How a person gets to the hosts that have it set (D-145). */
  access: Record<string, HostAccess>
  meta: UpdateMeta
  counts: UpdateCounts
  groups: UpdateGroup[]
  stacks: UpdateStack[]
}

export interface AllImageRow {
  host: string
  id: string
  name: string
  tags?: string[]
  created?: string
  /** -1 if the build date is unknown. */
  age_days: number
  stale: boolean
  size_bytes: number
  used_by: string[]
  orphaned: boolean
  state?: string
  /** The reference checked for its containers, to check it by hand. */
  ref?: string
  /** ref waits for a check asked by hand. */
  checking?: boolean
  /** When ref was last checked. */
  checked?: string
}

export interface KnownRegistry {
  registry: string
  api?: string
  token?: string[]
  redirect?: string[]
}

/** A link to the changelog of every image whose name matches the pattern (D-139). */
export interface ChangelogRule {
  image: string
  url: string
}

/**
 * An update command of one's own (D-141) for a stack, a container or the containers of an
 * image; exactly one of the three is set. Without host it applies on every host.
 */
export interface CommandRule {
  host?: string
  stack?: string
  container?: string
  image?: string
  command: string
}

export interface UpdateSettingsPage {
  updates: UpdateSettings
  defaults: UpdateSettings
  registries: string[]
  /** false: the list of the old version applies, there is no key registries yet. */
  registries_set: boolean
  known: KnownRegistry[]
  changelogs: ChangelogRule[]
  update_commands: CommandRule[]
  problem?: { path: string; message: string }
}

export const getUpdates = () => get<UpdatesPage>('/api/updates')
export const checkNow = () => post<void>('/api/updates/check')
/** Checks these references next (a stack or an image by hand); queued 0: all were just checked. */
export const checkRefs = (refs: string[]) => post<{ queued: number }>('/api/updates/check/refs', { refs })

export function listAllImages(q: ListQuery = {}): Promise<Page<AllImageRow>> {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(q)) {
    if (v !== undefined && v !== '') {
      p.set(k, String(v))
    }
  }
  const s = p.toString()
  return get<Page<AllImageRow>>(`/api/images${s ? `?${s}` : ''}`)
}

export const getUpdateSettings = () => get<UpdateSettingsPage>('/api/settings/updates')
export const putUpdateSettings = (s: UpdateSettings) => put<void>('/api/settings/updates', s)
export const putRegistries = (registries: string[]) => put<void>('/api/settings/registries', { registries })
export const putChangelogs = (changelogs: ChangelogRule[]) => put<void>('/api/settings/changelogs', { changelogs })
export const putUpdateCommands = (rules: CommandRule[]) => put<void>('/api/settings/update-commands', { update_commands: rules })

/** Limits of the settings, as rosdockyml checks them. */
export const LIMITS = {
  interval: { min: 0, max: 720 },
  pause: { min: 1, max: 300 },
  /** 0 switches "no update for a long time" off. */
  stale: { min: 0, max: 3650 },
  registries: 64,
  changelogs: 128,
  commands: 128,
  command: 1024,
} as const

/** The platforms the base of a self-built image may be read for; "" is the host's own. */
export const PLATFORMS = ['', 'linux/amd64', 'linux/arm64', 'linux/arm/v7', 'linux/arm/v6', 'linux/386', 'linux/ppc64le', 'linux/s390x', 'linux/riscv64']

/** rank orders states: the one that needs the most action first. */
export function rank(state: string): number {
  const i = (STATES as readonly string[]).indexOf(state)
  return i < 0 ? STATES.length : i
}

export const needsAction = (state?: string) => state !== undefined && ACTION_STATES.includes(state)

const looks: Record<string, { tone: Tone; icon: IconName }> = {
  update: { tone: 'warn', icon: 'refresh' },
  moved: { tone: 'warn', icon: 'refresh' },
  newer: { tone: 'info', icon: 'arrowRight' },
  error: { tone: 'warn', icon: 'warn' },
  ok: { tone: 'ok', icon: 'ok' },
  pending: { tone: 'quiet', icon: 'clock' },
}

/** stateLook is the colour and the symbol of a state; a state the UI does not know is quiet. */
export function stateLook(state: string): { tone: Tone; icon: IconName } {
  return looks[state] ?? { tone: 'quiet', icon: 'minus' }
}

type T = (key: string, values?: Record<string, unknown>) => string
type TE = (key: string) => boolean

/**
 * stateLabel is the short word of a state: "Update available", "Upgrade to 1.27". A
 * self-built image with a newer base says "rebuild"; an unknown state shows itself.
 */
export function stateLabel(s: Pick<UpdateStatus, 'state' | 'newer' | 'base'>, t: T, te: TE): string {
  if (s.state === 'newer') {
    return s.newer ? t('updates.states.newer.label', { tag: s.newer }) : t('updates.states.newer.labelShort')
  }
  if (s.state === 'update' && s.base) {
    return t('updates.states.update.labelBase')
  }
  const key = `updates.states.${s.state}.label`
  return te(key) ? t(key) : s.state
}

/** stateText explains a state in one or two sentences, for the detail of a container. */
export function stateText(s: UpdateStatus, t: T, te: TE): string {
  const why = `updates.baseWhy.${s.base_why}`
  if (s.state === 'local' && s.base_why && te(why)) {
    return t(why)
  }
  const key = `updates.states.${s.state}.text`
  if (!te(key)) {
    return ''
  }
  return t(key, { registry: s.registry ?? '', tag: s.newer ?? '', base: s.base ?? '', pattern: s.pattern ?? '' })
}

/** checkErrorText is what went wrong in a check; a code the UI does not know shows itself. */
export function checkErrorText(code: string, t: T, te: TE): string {
  const key = `updates.checkErrors.${code}`
  return te(key) ? t(key) : t('updates.checkErrors.other', { code })
}

/** shortRef leaves out what everybody knows: docker.io/library/nginx:1 is nginx:1. */
export function shortRef(ref: string): string {
  return ref.replace(/^docker\.io\/(library\/)?/, '')
}

/** sameList says whether two lists of registries hold the same names, in any order. */
export function sameList(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) {
    return false
  }
  const s = new Set(a)
  return b.every((x) => s.has(x))
}

/**
 * validRegistry checks a name as the server does (imageupd.ValidRegistry): lowercase letters,
 * digits and hyphens in at least two parts with dots, perhaps a port, at most 253 characters.
 * The server checks again; this only spares a round trip.
 */
export function validRegistry(name: string): boolean {
  const m = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+(:([0-9]{1,5}))?$/.exec(name)
  if (!m || name.length > 253) {
    return false
  }
  const port = m[5] === undefined ? 1 : Number(m[5])
  return port > 0 && port < 65536
}

/**
 * validPattern checks a pattern of image names as the server does (imageupd.ValidPattern):
 * lowercase letters, digits, ". _ - / :" and the wildcards * and ?, at most 128 characters.
 */
export function validPattern(p: string): boolean {
  return p.length > 0 && p.length <= 128 && /^[a-z0-9._\-/:*?]+$/.test(p)
}

/** The targets of an update command of one's own, in the order of the form. */
export const COMMAND_TARGETS = ['stack', 'container', 'image'] as const
export type CommandTarget = (typeof COMMAND_TARGETS)[number]

/** targetOf is the kind and the name a rule applies to. */
export function targetOf(r: CommandRule): { kind: CommandTarget; name: string } {
  for (const kind of COMMAND_TARGETS) {
    const name = r[kind]
    if (name) {
      return { kind, name }
    }
  }
  return { kind: 'stack', name: '' }
}

/** validTarget checks the name of a target as the server does (imageupd.CheckCommandRules). */
export function validTarget(kind: CommandTarget, name: string): boolean {
  switch (kind) {
    case 'stack':
      return /^[a-z0-9][a-z0-9_-]{0,127}$/.test(name)
    case 'container':
      return /^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$/.test(name)
    default:
      return validPattern(name)
  }
}

/** validHost checks a host name as the server does (names.Agent), roughly: a-z, 0-9, - and dots. */
export function validHost(h: string): boolean {
  return h.length <= 253 && /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$/.test(h)
}

/** validCommand: one line of at most 1024 characters, no control characters, nothing hidden (***). */
export function validCommand(c: string): boolean {
  return c.trim().length > 0 && c.length <= LIMITS.command && !c.includes('***') && !/[\u0000-\u001f\u007f-\u009f]/.test(c)
}

/** validLink checks a link as the server does (imageupd.ValidLink): http or https with a host, no user data. */
export function validLink(s: string): boolean {
  if (s.length === 0 || s.length > 512 || /\s/.test(s)) {
    return false
  }
  try {
    const u = new URL(s)
    return (u.protocol === 'https:' || u.protocol === 'http:') && u.host !== '' && u.username === '' && u.password === ''
  } catch {
    return false
  }
}

/** The filters of the update page: what needs an action (the default), one kind of it, all. */
export const SHOWS = ['', 'update', 'newer', 'stale', 'all'] as const
export type Show = (typeof SHOWS)[number]

/**
 * shown says whether a container belongs to a filter: "" what needs an action, "update" a new
 * or pulled image, "newer" a higher tag, "stale" no update for a long time, "all" everything.
 * "update" and "newer" count as the numbers of the page do: one state per container.
 */
export function shown(c: Pick<UpdateContainer, 'update' | 'stale'>, show: string): boolean {
  switch (show) {
    case 'all':
      return true
    case 'update':
      return c.update.state === 'update' || c.update.state === 'moved'
    case 'newer':
      return c.update.state === 'newer'
    case 'stale':
      return Boolean(c.stale)
    default:
      return needsAction(c.update.state)
  }
}

/**
 * The stacks of the filter: on one host only its stacks; unless all are shown, only the
 * stacks and containers of the filter, with the number of those left out.
 */
export function filterStacks(stacks: readonly UpdateStack[], host: string, show: string): { stack: UpdateStack; hidden: number }[] {
  const out: { stack: UpdateStack; hidden: number }[] = []
  for (const st of stacks) {
    if (host && st.host !== host) {
      continue
    }
    if (show === 'all') {
      out.push({ stack: st, hidden: 0 })
      continue
    }
    const containers = st.containers.filter((c) => shown(c, show))
    if (containers.length) {
      out.push({ stack: { ...st, containers }, hidden: st.containers.length - containers.length })
    }
  }
  return out
}

/** The containers of an image by stack, in their order, each with its commands (D-142). */
export interface StackPart {
  host: string
  project?: string
  containers: UpdateContainer[]
  commands: ImageCommand[]
}

/**
 * stackParts cuts the containers of an image group into its stacks. A command belongs to the
 * part only when one of its containers is shown.
 */
export function stackParts(g: Pick<UpdateGroup, 'containers' | 'commands'>): StackPart[] {
  const parts = new Map<string, StackPart>()
  for (const c of g.containers) {
    const key = `${c.host}/${c.project ?? ''}`
    const part = parts.get(key) ?? { host: c.host, project: c.project, containers: [], commands: [] }
    part.containers.push(c)
    parts.set(key, part)
  }
  for (const part of parts.values()) {
    part.commands = (g.commands ?? []).filter(
      (c) => c.host === part.host && (c.project ?? '') === (part.project ?? '') && part.containers.some((x) => c.containers.includes(x.name)),
    )
  }
  return [...parts.values()]
}

/** checkedOf is when the references of the containers were checked: the oldest of the checks. */
export function checkedOf(containers: readonly Pick<UpdateContainer, 'update'>[]): string | undefined {
  const times = containers.map((c) => c.update.checked).filter((x): x is string => Boolean(x))
  return times.sort((a, b) => Date.parse(a) - Date.parse(b))[0]
}

/** refsOf are the references checked for the containers (the base of a self-built image), once each. */
export function refsOf(containers: readonly Pick<UpdateContainer, 'update'>[]): string[] {
  return [...new Set(containers.map((c) => c.update.base || c.update.ref || '').filter(Boolean))]
}
