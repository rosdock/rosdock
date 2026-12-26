// Deploying a stack from the repository onto its host (B2.1, architecture 7.2): the preview
// says what the files at the commit would get on the host (D-176) and which services stay
// stopped (D-179); the deploy queues a job, whose status and log the job page follows.
import { get, post } from './api'
import type { IconName } from './components/AppIcon.vue'
import type { Tone } from './components/ui/UiBadge.vue'
import type { RemoveChoice, RemoveData } from './remove'

/** Whether a host takes a deploy (D-184): '' for a host rosdock does not know yet. */
export type DeployState = '' | 'ready' | 'read_only' | 'no_dir' | 'too_old' | 'unknown'

export type AccessKind = 'privileged' | 'capability' | 'device' | 'namespace' | 'security_off' | 'bind' | 'volumes_from' | 'volume'

/** One access to the host that a service has. */
export interface Access {
  service: string
  kind: AccessKind
  detail?: string
}

export interface Preview {
  commit: string
  /** The commit last deployed on the host; missing if rosdock never deployed the stack there. */
  last_commit?: string
  /** What Compose said of the files: the deploy would fail with it. */
  error?: string
  access: Access[]
  /** The part of access that is new over the last deploy: it needs a reconfirmation. */
  gained: Access[]
  /** Services someone stopped: they stay stopped unless start_stopped. */
  stopped: string[]
  running: string[]
  /** Services with a container on the host that the files no longer have (D-189); empty when
   *  the agent does not tell. */
  orphans?: string[]
}

/** A file changed on the host that the deploy may overwrite (O-17). */
export interface Overwrite {
  path: string
  sha256: string
}

export interface DeployInput {
  commit: string
  allowed: Access[]
  start_stopped: boolean
  /** Removes the containers of the services in Preview.orphans (`up --remove-orphans`). */
  remove_orphans?: boolean
  overwrite: Overwrite[]
}

/** What watching after the deploy saw (D-187). */
export type WatchVerdict = 'clean' | 'warnings' | 'errors'
export type WatchProblem = '' | 'restarted' | 'exited' | 'unhealthy' | 'starting' | 'gone'

export interface WatchService {
  service: string
  restarts?: number
  exit_code?: number
  health?: '' | 'healthy' | 'unhealthy' | 'starting'
  problem?: WatchProblem
}

/** A line of the log of a service that looked like a warning or an error, blacked out. */
export interface WatchLine {
  service: string
  at?: string
  level: 'warn' | 'error'
  text: string
}

export interface WatchResult {
  result: WatchVerdict
  /** How long the host watched; less than asked when cut. */
  seconds: number
  /** A new deploy of the stack ended the watching early. */
  cut?: boolean
  /** The host could not see everything; never clean then. */
  incomplete?: boolean
  warnings?: number
  errors?: number
  services?: WatchService[]
  lines?: WatchLine[]
}

/** The most lines of the log a result holds (protocol.MaxWatchLines). */
export const MAX_WATCH_LINES = 20

export const watchLook: Record<WatchVerdict, { tone: Tone, icon?: IconName }> = {
  clean: { tone: 'ok' },
  warnings: { tone: 'warn' },
  errors: { tone: 'error' },
}

/** What the host reported at the end of a deploy. */
export interface DeployData {
  watch?: WatchResult
  conflicts?: Overwrite[]
  access?: Access[]
  error?: string
  written?: number
  removed?: number
  kept?: string[]
  restarted?: string[]
  stopped?: string[]
}

export type JobStatus =
  | 'queued'
  | 'ready'
  | 'offered'
  | 'acked'
  | 'succeeded'
  | 'failed'
  | 'rejected'
  | 'interrupted'
  | 'expired'
  | 'cancelled'

export interface Job {
  id: string
  class: string
  kind: string
  agent: string
  stack?: string
  commit?: string
  actor: string
  status: JobStatus
  code?: string
  params?: Record<string, string>
  created: string
  expires: string
  finished?: string
  confirmed?: { allowed: Access[]; gained: Access[]; overwrite: string[]; start_stopped: boolean; remove_orphans?: boolean }
  data?: DeployData
  /** Of a remove (stack.remove, D-189): what the person chose, and what the host reported. */
  remove?: RemoveChoice
  removed?: RemoveData
  /** The deploy only watches its services now (D-187). */
  watching?: boolean
  log?: boolean
  log_seq?: number
}

export interface LogEntry {
  seq: number
  at: string
  stream: string
  text: string
}

export interface LogPage {
  entries: LogEntry[]
  next: number
  more?: boolean
  done?: boolean
}

/** The event of the topic jobs: a job changed its status or got a part of its log. */
export interface JobEvent {
  id: string
  agent: string
  stack?: string
  status: JobStatus
  seq: number
  watching?: boolean
}

const enc = encodeURIComponent
const base = (host: string, stack: string) => `/api/stacks/${enc(host)}/${enc(stack)}/deploy`

/** lastDeploy returns the newest deploy of the stack that watches now or succeeded, with what
 *  watching saw (D-187); 404 (job.not_found) without one. */
export const lastDeploy = (host: string, stack: string) => get<Job | null>(`/api/stacks/${enc(host)}/${enc(stack)}/last-deploy`)

/** previewDeploy checks the stack at commit on its host; '' means the commit rosdock took over last. */
export const previewDeploy = (host: string, stack: string, commit = '') => post<Preview>(`${base(host, stack)}/preview`, { commit })

/** deploy queues the deploy; one that gains access goes through the route that asks for the
 *  password again (D-176). */
export const deploy = (host: string, stack: string, input: DeployInput, confirmed = false) =>
  post<{ job: string }>(confirmed ? `/api/confirm/stacks/${enc(host)}/${enc(stack)}/deploy` : base(host, stack), input)

/** One line of a comparison: ' ' in both, '-' only on the host, '+' only in the repository. */
export interface DiffLine {
  op: ' ' | '-' | '+'
  text: string
  /** Its number on the host and in the repository; missing where it is not there. */
  old?: number
  new?: number
  /** The last line, without a line break at its end. */
  no_eol?: boolean
  /** Left out, as it may hold a password. */
  hidden?: boolean
}

/** The most lines of a difference the server sends (textdiff.MaxLines). */
export const MAX_DIFF_LINES = 5000

export interface TextDiff {
  hunks: { lines: DiffLine[] }[]
  /** Too many changes to match lines: the changed part is shown as removed and added whole. */
  replaced?: boolean
  /** More lines than the server sends (MAX_DIFF_LINES): the rest is left out. */
  cut?: boolean
}

/** A file changed on the host against what a deploy would write over it (O-17). */
export interface Comparison {
  path: string
  /** The commit a deploy takes now. */
  commit: string
  /** Of the file on the host as read now: the deploy names it to overwrite what was shown. */
  sha256: string
  diff: TextDiff
}

/** compareFile lets the host read the file and compares it with the repository. */
export const compareFile = (host: string, stack: string, path: string) =>
  post<Comparison>(`/api/stacks/${enc(host)}/${enc(stack)}/compare`, { path })

export const getJob = (id: string) => get<Job>(`/api/jobs/${enc(id)}`)
export const getJobLog = (id: string, after: number) => get<LogPage>(`/api/jobs/${enc(id)}/log?after=${after}`)

/** The job is over: nothing changes in it any more. */
export const ended = (s: JobStatus) => ['succeeded', 'failed', 'rejected', 'interrupted', 'expired', 'cancelled'].includes(s)

/** A host whose state forbids a deploy: the button is not offered, the page says why. */
export const blocked = (s: DeployState | undefined): s is 'read_only' | 'no_dir' | 'too_old' =>
  s === 'read_only' || s === 'no_dir' || s === 'too_old'

interface Look {
  tone: Tone
  icon?: IconName
}
export const jobLook: Record<JobStatus, Look> = {
  queued: { tone: 'quiet', icon: 'clock' },
  ready: { tone: 'quiet', icon: 'clock' },
  offered: { tone: 'info', icon: 'clock' },
  acked: { tone: 'info', icon: 'refresh' },
  succeeded: { tone: 'ok' },
  failed: { tone: 'error' },
  rejected: { tone: 'error', icon: 'rejected' },
  interrupted: { tone: 'warn' },
  expired: { tone: 'warn', icon: 'clock' },
  cancelled: { tone: 'quiet', icon: 'stop' },
}

/** holdsDir says whether the folder path is dir or lies above it, so that a bind of it reaches dir. */
export function holdsDir(path: string, dir: string): boolean {
  const p = path.replace(/\/+$/, '')
  const d = dir.replace(/\/+$/, '')
  return p === '' || p === d || d.startsWith(`${p}/`)
}

/** dockerSocket says whether a bind source is the socket of the Docker daemon: whoever has it
 *  controls the host. */
export const dockerSocket = (path?: string) => /^\/(var\/)?run\/docker\.sock$/.test(path ?? '')

/** sameAccess says whether a and b name the same access. */
export const sameAccess = (a: Access, b: Access) => a.service === b.service && a.kind === b.kind && (a.detail ?? '') === (b.detail ?? '')
