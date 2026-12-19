// The stacks of a host (prompt 6.3, 6.4, D-150): what runs, which files lie in its folder and
// whether they are the same as in rosdock's repository, from GET /api/hosts/{agent}/stacks and
// GET /api/stacks/{agent}/{stack}.
import { get, post } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'

export type StackState = 'not-in-repo' | 'in-sync' | 'changed-on-host' | 'not-deployed' | 'unknown'
export type FileState = 'same' | 'differs' | 'missing' | 'only-host' | 'unknown'
export type FileKind = 'compose' | 'dockerfile' | 'config' | 'other' | 'secret'

export interface StackFile {
  path: string
  /** Missing: only in the repository. */
  kind?: FileKind
  size: number
  state: FileState
  /** rosdock can take it over. */
  readable?: boolean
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

export interface StacksPage {
  agent: string
  scan: ScanInfo
  stacks: Stack[]
  /** Containers started without Compose. */
  no_compose?: string[]
}

export interface StackPage {
  agent: string
  scan: ScanInfo
  stack: Stack
}

const enc = encodeURIComponent
export const getStacks = (host: string) => get<StacksPage>(`/api/hosts/${enc(host)}/stacks`)
export const getStack = (host: string, stack: string) => get<StackPage>(`/api/stacks/${enc(host)}/${enc(stack)}`)
export const scanStacks = (host: string) => post<void>(`/api/hosts/${enc(host)}/stacks/scan`)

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
  const volume = `volumes:\n  - ${dir}:${dir}:ro`
  return dir === defaultDir ? volume : `environment:\n  ROSDOCK_DOCKER_STACKS_DIR: ${dir}\n${volume}`
}
