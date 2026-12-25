// The stacks of a host (prompt 6.3, 6.4, D-150): what runs, which files lie in its folder and
// whether they are the same as in rosdock's repository, from GET /api/hosts/{agent}/stacks and
// GET /api/stacks/{agent}/{stack}.
import { get, post } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'
import type { DeployState } from './deploy'

export type StackState = 'not-in-repo' | 'in-sync' | 'changed-on-host' | 'not-deployed' | 'unknown'
export type FileState = 'same' | 'differs' | 'missing' | 'only-host' | 'unknown' | 'ignored'
export type FileKind = 'compose' | 'dockerfile' | 'config' | 'other' | 'secret'

export interface StackFile {
  path: string
  /** Missing: only in the repository. */
  kind?: FileKind
  size: number
  state: FileState
  /** rosdock can take it over. */
  readable?: boolean
  /** Its name has a meaning of its own in the repository (such as .sops.yaml): it stays on the host. */
  reserved?: boolean
  /** The same once the passwords are filled in that rosdock moved into the .env (D-163); on the
   *  host they still stand in the file. */
  moved?: boolean
  /** A file of the kind secret that is a Compose file too: the host says so, or compose_files
   *  names it (D-169). */
  compose?: boolean
}

export interface Stack {
  name: string
  state: StackState
  dir?: string
  /** Its folder is not in the stacks directory, so its files are out of reach. */
  outside?: boolean
  /** The name Compose uses, if it is another one. */
  project?: string
  containers: number
  running: number
  files?: StackFile[]
  truncated?: boolean
  /** The host cannot tell which files hold secrets, so it reads only Compose files and Dockerfiles. */
  unclear?: boolean
  /** The other stack that is the reason for unclear, if known. */
  cause?: string
  /** compose_files of its _rosdock.yml in the repository (D-169); missing without it. */
  compose_files?: string[]
}

export interface ScanInfo {
  /** The stacks directory, as the host named it; missing before the first answer. */
  stacks_dir?: string
  at?: string
  running?: boolean
  /** Why the files are not known or not fresh. */
  code?: string
  skipped?: string[]
  truncated?: boolean
}

/** What taking over does with .env files now (D-161): encrypt them, leave them out because
 *  encryption is not set up yet, take them readable (ROSDOCK_SECRETS_REPO_MODE=plaintext), or
 *  leave them out because it is off. */
export type EnvMode = 'encrypt' | 'no-key' | 'plaintext' | 'off'

export interface StacksPage {
  agent: string
  scan: ScanInfo
  env_mode: EnvMode
  /** Whether the host takes a deploy (D-184). */
  deploy?: DeployState
  stacks: Stack[]
  /** Containers started without Compose. */
  no_compose?: string[]
}

export interface StackPage {
  agent: string
  scan: ScanInfo
  env_mode: EnvMode
  deploy?: DeployState
  stack: Stack
}

/** A plaintext secret that gitleaks found: where, never the value. */
export interface Leak {
  path: string
  line: number
  rule: string
  /** The value on the line can go into the .env of the stack as ${name} (D-163). */
  movable?: boolean
  /** The name proposed for it. */
  name?: string
  /** The file is no Compose file: rosdock, not Compose, fills ${name} in when it deploys (D-165). */
  on_deploy?: boolean
}

/** In place of a rule: gitleaks could not check the file. */
export const UNCHECKED = 'rosdock-unchecked'

/** In place of a rule, after the last place of a file: it has more than the answer names. */
export const MORE = 'rosdock-more'

/** The answer of a takeover. With leaks it took nothing over: those files need a decision. */
export interface AdoptResult {
  commit?: string
  adopted: string[]
  left_out: { path: string; why: 'no-key' | 'off' }[]
  leaks: Leak[]
  /** .env files taken over readable. */
  plain: string[]
  ignored: string[]
  /** Files taken over although gitleaks found something, with a reason. */
  hidden: string[]
  /** Passwords moved into the .env of the stack. */
  moved: MovedSecret[]
  /** Why no password can go into the .env now; missing when it can. */
  move_why?: Exclude<EnvMode, 'encrypt'>
  /** compose_files as the takeover wrote it into _rosdock.yml (D-169); empty when it did not. */
  compose_files: string[]
}

/** A password that went from a Compose file into the encrypted .env of its stack. */
export interface MovedSecret {
  path: string
  name: string
}

/** The value on line goes into the .env as name. */
export interface MoveChoice {
  line: number
  name: string
}

export interface AdoptInput {
  paths: string[]
  ignore: string[]
  reasons: Record<string, string>
  /** path → the values of a Compose file to move into the .env (D-163). */
  secrets?: Record<string, MoveChoice[]>
  /** Files named like YAML that are Compose files too, such as one used only with
   *  docker compose -f: they go into compose_files (D-169). */
  compose_files?: string[]
}

/** The form of a name in the .env, as rosdock takes it: letters, digits and _, not first a digit. */
export const SECRET_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/

/** Names that the shell running Compose sets: there the environment wins over the .env. */
const SHELL_NAMES = new Set(['PATH', 'HOME', 'USER', 'LOGNAME', 'HOSTNAME', 'SHELL', 'PWD', 'OLDPWD'])

/** validSecretName: a name that can stand in ${NAME} and in the .env, as the server checks it: not
 *  one that sops, Compose, Docker or the shell read themselves. */
export function validSecretName(n: string): boolean {
  const l = n.toLowerCase()
  return SECRET_NAME.test(n) && !['sops_', 'compose_', 'docker_'].some((p) => l.startsWith(p)) &&
    !l.endsWith('unencrypted') && !SHELL_NAMES.has(n.toUpperCase())
}

const enc = encodeURIComponent
export const getStacks = (host: string) => get<StacksPage>(`/api/hosts/${enc(host)}/stacks`)

/** cleanDir writes an absolute folder as Go's path.Clean does; '' if it is not absolute. */
export function cleanDir(dir: string): string {
  if (!dir.startsWith('/')) {
    return ''
  }
  const out: string[] = []
  for (const part of dir.split('/')) {
    if (part === '..') {
      out.pop()
    } else if (part !== '' && part !== '.') {
      out.push(part)
    }
  }
  return '/' + out.join('/')
}

/** stackOf names the stack of a container as the server joins them: by the folder Compose ran
 *  in, and by the name of the project only without one. The name of the project may be another
 *  one than that of the stack (a name: in the Compose file). */
export function stackOf(stacks: Stack[], labels: Record<string, string> | undefined): string {
  const project = labels?.['com.docker.compose.project'] ?? ''
  if (!project) {
    return ''
  }
  const dir = cleanDir(labels?.['com.docker.compose.project.working_dir'] ?? '')
  const s = dir ? stacks.find((x) => x.dir === dir) : stacks.find((x) => x.name === project && !x.dir)
  return s?.name ?? ''
}
export const getStack = (host: string, stack: string) => get<StackPage>(`/api/stacks/${enc(host)}/${enc(stack)}`)
export const scanStacks = (host: string) => post<void>(`/api/hosts/${enc(host)}/stacks/scan`)
export const adoptStack = (host: string, stack: string, input: AdoptInput) =>
  post<AdoptResult>(`/api/stacks/${enc(host)}/${enc(stack)}/adopt`, input)

/** Whether the value on a line of a Compose file or a YAML configuration file in the repository
 *  can go into the .env of its stack, and a name for it (D-163, D-165); why says why not: a reason of stacks.adopt.secretWhy or of
 *  errors.stacks.secret. */
export interface MoveOffer {
  movable: boolean
  name?: string
  /** As Leak.on_deploy. */
  on_deploy?: boolean
  why?: string
}

/** The place of a password that can go into the .env: a file in the folder of its stack. */
export interface SecretPlace {
  host: string
  stack: string
  path: string
  line: number
}

export const moveOffer = (p: SecretPlace) =>
  get<MoveOffer>(`/api/stacks/${enc(p.host)}/${enc(p.stack)}/secret?path=${enc(p.path)}&line=${p.line}`)

export const moveSecret = (p: SecretPlace, name: string) =>
  post<{ commit: string }>(`/api/stacks/${enc(p.host)}/${enc(p.stack)}/secret`, { path: p.path, line: p.line, name })

/** secretPlace: where the password of a finding repo.secret stands, if it may go into the .env:
 *  in a YAML file in the folder of a stack of a host, a Compose file or a configuration file that
 *  a service binds (D-165). The server checks the rest. */
export function secretPlace(f: { agent: string; code: string; object: string; params: Record<string, string> }): SecretPlace | undefined {
  const parts = f.object.split('/')
  const line = Number(f.params.line)
  if (f.code !== 'repo.secret' || !f.agent || parts.length < 2 || parts.some((x) => !x || x === '.' || x === '..') || !Number.isInteger(line) || line < 1) {
    return undefined
  }
  const path = parts.slice(1).join('/')
  if (!/\.ya?ml$/i.test(path) || isEnv(path)) {
    return undefined
  }
  return { host: f.agent, stack: parts[0]!, path, line }
}

/** isYAML: a file named like YAML. */
export const isYAML = (path: string) => /\.ya?ml$/i.test(path)

/** unsureCompose: a file named like YAML and like a password that rosdock does not read, so it
 *  cannot tell whether it is a Compose file (D-169). Only for a file on the host. */
export const unsureCompose = (f: StackFile) => f.kind === 'secret' && !f.compose && isYAML(f.path) && f.state !== 'ignored'

/** addComposeFiles names files of a stack as Compose files in its compose_files (D-169). */
export const addComposeFiles = (host: string, stack: string, add: string[]) =>
  post<void>(`/api/stacks/${enc(host)}/${enc(stack)}/compose-files`, { add })

/** Parts of a name after .env. that make it no environment file: templates, copies and other
 *  formats. The same list as protocol.EnvFile in Go. */
const notEnvVariant = new Set([
  'example', 'sample', 'template', 'dist', 'pub', 'crt', 'cer',
  'old', 'bak', 'backup', 'orig', 'save', 'swp', 'tmp',
  'yaml', 'yml', 'json', 'toml', 'ini', 'conf', 'cfg', 'xml', 'sh', 'bash', 'ps1', 'bat', 'cmd',
  'js', 'mjs', 'cjs', 'ts', 'py', 'php', 'rb', 'go', 'lua', 'md', 'gpg', 'asc', 'age', 'enc', 'sops',
  'properties', 'txt', 'log', 'lock', 'pid',
])

/** isEnv: an environment file, which goes into the repository only encrypted (D-155, D-161,
 *  D-165): .env, db.env, also a variant such as .env.production; not .env.example or .env.bak. */
export function isEnv(path: string): boolean {
  const base = (path.split('/').pop() ?? '').toLowerCase()
  if (base.endsWith('.env')) {
    return true
  }
  const at = base.indexOf('.env.')
  const variant = at < 0 ? '' : base.slice(at + 5)
  return /^[a-z0-9_-]+(\.[a-z0-9_-]+)*$/.test(variant) && !variant.split('.').some((part) => notEnvVariant.has(part))
}

/** canTake: the file can go into the repository: a readable one, or a .env while rosdock may
 *  take it (encrypted, or readable on purpose). Other files with passwords wait (D-151). */
export function canTake(f: StackFile, mode: EnvMode): boolean {
  if (f.readable) {
    return true
  }
  return !f.reserved && f.kind === 'secret' && isEnv(f.path) && (mode === 'encrypt' || mode === 'plaintext')
}

/** suggested: the file is chosen at first (prompt 6.4): Compose files, Dockerfiles, single
 *  mounted files and .env files rosdock may take; other small files are offered only. */
export function suggested(f: StackFile, mode: EnvMode): boolean {
  if (!canTake(f, mode)) {
    return false
  }
  return f.kind === 'compose' || f.kind === 'dockerfile' || f.kind === 'config' || f.kind === 'secret'
}

/** offered: the files of the host that a takeover lists, without those already ignored. */
export const offered = (s: Stack) => (s.files ?? []).filter((f) => f.kind && f.state !== 'ignored')

/** canAdopt: the stack is in the stacks folder and its files are known. */
export const canAdopt = (s: Stack, scan: ScanInfo) => !s.outside && !!s.dir && !!scan.at && !scan.code && offered(s).length > 0

/** The proposal for a takeover without questions, as "Take over all stacks" uses it. */
export function proposal(s: Stack, mode: EnvMode): AdoptInput {
  return { paths: offered(s).filter((f) => suggested(f, mode)).map((f) => f.path), ignore: [], reasons: {} }
}

interface Look {
  tone: Tone
  icon?: IconName
}
export const stackLook: Record<StackState, Look> = {
  'in-sync': { tone: 'ok' },
  'changed-on-host': { tone: 'warn' },
  'not-in-repo': { tone: 'info' },
  'not-deployed': { tone: 'info', icon: 'git' },
  unknown: { tone: 'quiet', icon: 'help' },
}
export const fileLook: Record<FileState, Look> = {
  same: { tone: 'ok' },
  differs: { tone: 'warn' },
  missing: { tone: 'warn', icon: 'rejected' },
  'only-host': { tone: 'info' },
  unknown: { tone: 'quiet', icon: 'help' },
  ignored: { tone: 'quiet', icon: 'eyeOff' },
}

/** The folder that rosdock looks into unless it is told another one. */
export const defaultDir = '/opt/docker'

// Folders that hold more than stacks (keys, programs): rosdock never proposes to mount them.
const systemDirs = new Set(['/', '/root', '/home', '/etc', '/opt', '/srv', '/mnt', '/media', '/usr', '/var', '/var/lib', '/tmp'])

/** The folder in which at least two stacks of the host lie beside each other, as a proposal
 *  for the stacks directory; '' without one. */
export function likelyDir(stacks: Stack[]): string {
  const count = new Map<string, number>()
  for (const s of stacks) {
    const dir = s.dir?.replace(/\/[^/]+\/?$/, '') || '/'
    if (s.dir && !systemDirs.has(dir) && !/[\s:"'#$]/.test(dir)) {
      count.set(dir, (count.get(dir) ?? 0) + 1)
    }
  }
  const [best] = [...count].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  return best && best[1] > 1 ? best[0] : ''
}

/** The lines for the compose.yaml of rosdock on the host that let it read the stacks. */
export function mountLines(dir: string): string {
  const volume = `volumes:\n  - ${dir}:${dir}`
  return dir === defaultDir ? volume : `environment:\n  ROSDOCK_DOCKER_STACKS_DIR: ${dir}\n${volume}`
}
