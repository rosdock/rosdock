// A new stack and a stack restored from the archive (B2.4, D-189): the rules for its name and for
// the values of its .env, as the server checks them, so that the page can say what is wrong
// before it sends. A new stack starts on a page of its own: its name and where its files come
// from; the files then wait in the editor, only in this page, until saving creates the stack.
import { ApiError, get, post } from './api'
import type { FileContent, SaveFileInput, SaveResult, StackFiles } from './editor'

/** What creating or restoring a stack answers: as saving, and the names of the variables that
 *  its Compose files read without a default and that no value sets yet. Nothing was saved then. */
export interface CreateResult extends SaveResult {
  missing: string[]
}

/** The most values one request may carry, as the server allows. */
export const MAX_VALUES = 100
/** The longest value the .env takes. */
export const MAX_VALUE = 4096

/** stackNameWhy says why a name cannot be one of a stack, '' if it can: the rules of a Compose
 *  project, as the server checks them (a-z, 0-9, `_` and `-`, starting with a-z or 0-9, at most
 *  63 characters, not `rosdock`). */
export function stackNameWhy(name: string): '' | 'empty' | 'long' | 'start' | 'chars' | 'reserved' {
  if (name === '') {
    return 'empty'
  }
  if (name.length > 63) {
    return 'long'
  }
  if (!/^[a-z0-9]/.test(name)) {
    return 'start'
  }
  if (!/^[a-z0-9_-]+$/.test(name)) {
    return 'chars'
  }
  return name === 'rosdock' ? 'reserved' : ''
}

/** restoreName is the name offered for an entry of the archive: without the date that removing
 *  appended when the archive had the name already (`shop-2026-12-25`, `shop-2026-12-25-2`). */
export function restoreName(entry: string): string {
  const m = /^(.+?)-\d{4}-\d{2}-\d{2}(-\d+)?$/.exec(entry)
  return m && stackNameWhy(m[1]!) === '' ? m[1]! : entry
}

/** valueWhy says why a value cannot go into the .env as it is, '' if it can (D-163): printable
 *  ASCII without spaces, quotes, `` ` ``, `$`, `\` and `#`, not empty, at most 4096 bytes. */
export function valueWhy(v: string): '' | 'empty' | 'long' | 'chars' {
  if (v === '') {
    return 'empty'
  }
  if (v.length > MAX_VALUE) {
    return 'long'
  }
  return /^[\x21-\x7e]+$/.test(v) && !/[$"'`\\#]/.test(v) ? '' : 'chars'
}

const enc = encodeURIComponent

/** Where a new stack is taken: "repo" (the repository has a stack of the name on the host),
 *  "host" (the host has a folder of the name with a Compose file) or "" (free). */
export type Taken = '' | 'repo' | 'host'

export const stackTaken = async (host: string, stack: string) =>
  (await get<{ taken: Taken }>(`/api/stacks/${enc(host)}/${enc(stack)}/taken`)).taken

/** Where the files of a new stack came from, for the audit log. */
export type Source = 'empty' | 'template' | 'copy'

export interface CreateInput {
  files: SaveFileInput[]
  /** The values of the .env, for the variables the Compose files read and for the names that a
   *  copy takes along from its source (D-165). */
  values?: Record<string, string>
  /** Save a file although the check for passwords found something in it: path → reason. */
  reasons?: Record<string, string>
  source: Source
  /** The stack a copy was made of: its files may read values rosdock moved into its .env. */
  from?: { host: string; stack: string }
}

export const createStack = (host: string, stack: string, input: CreateInput) =>
  post<CreateResult>(`/api/stacks/${enc(host)}/${enc(stack)}/create`, input)

/** A folder of _templates/ in the repository. */
export interface Template {
  name: string
  files: number
}

export interface TemplateList {
  items: Template[]
  truncated?: boolean
}

export const getTemplates = () => get<TemplateList>('/api/templates')
export const getTemplateFiles = (name: string) => get<StackFiles>(`/api/templates/${enc(name)}/files`)
export const getTemplateFile = (name: string, path: string) =>
  get<FileContent>(`/api/templates/${enc(name)}/files/${path.split('/').map(enc).join('/')}`)

/** The file a new stack without a template starts with: one service, to be changed. */
export const SCAFFOLD = {
  path: 'compose.yaml',
  content: `services:
  app:
    image: nginx:1.29   # the image and its version
    restart: unless-stopped
`,
}

/** A file of a new stack before it is saved. */
export interface DraftFile {
  path: string
  content: string
}

/** A new stack while its files wait in the editor: only in this page, never stored. */
export interface Draft {
  host: string
  stack: string
  source: Source
  /** The template or the stack (host/stack) the files came from. */
  from?: string
  files: DraftFile[]
  /** Files of the template or stack that were not taken: passwords, the .env and what the
   *  editor does not open. */
  skipped: string[]
  /** The template or the stack had more files than the server lists. */
  truncated?: boolean
  /** The names of values asked for and the values given, kept when the stack gets another
   *  name in the editor. */
  needed?: string[]
  values?: Record<string, string>
  /** What planning the networks changed and warned of, and the commands for the hubs. */
  nets?: PlanAnswer
}

let draft: Draft | null = null

export function putDraft(d: Draft) {
  draft = d
}

/** draftOf is the files waiting for the new stack, if they are for it. */
export const draftOf = (host: string, stack: string): Draft | null => (draft && draft.host === host && draft.stack === stack ? draft : null)

export function dropDraft() {
  draft = null
}

/** readFiles reads the files of a list the editor can open, one after another, and names the
 *  others. A file the server refuses to show after all is skipped too. */
export async function readFiles(list: StackFiles, read: (path: string) => Promise<FileContent>): Promise<{ files: DraftFile[]; skipped: string[] }> {
  const files: DraftFile[] = []
  const skipped: string[] = []
  for (const f of list.files) {
    if (!f.editable) {
      skipped.push(f.path)
      continue
    }
    try {
      files.push({ path: f.path, content: (await read(f.path)).content })
    } catch (e) {
      if (e instanceof ApiError && e.code === 'editor.refused') {
        skipped.push(f.path)
        continue
      }
      throw e
    }
  }
  return { files, skipped }
}

/** A change or a warning of planning the networks of a new stack (D-95), with the path of its
 *  file among its params. */
export interface PlanNote {
  code: string
  params?: Record<string, string>
}

export interface PlanInput {
  files: { path: string; content: string }[]
  /** The service that joins the networks; "" only gives taken subnets of a copy free ones. */
  service: string
  purposes: string[]
  stack_net: boolean
  /** A way in through Traefik to the service (D-189). */
  proxy?: PlanProxy
}

/** The way in through Traefik: the address and the port of the service, and the login service of
 *  the proxy, or public on purpose with a reason. */
export interface PlanProxy {
  proxy: string
  address: string
  port: number
  login: string
  public: boolean
  reason: string
}

/** A login service and the middleware through which most of its routes use it. */
export interface ProxyLogin {
  provider: string
  middleware: string
  routes: number
}

/** What a new route through a Traefik proxy takes from the routes it has. */
export interface TraefikDefaults {
  proxy: string
  routes: number
  entrypoints: string[]
  tls: boolean
  cert_resolver?: string
  /** The login service of most routes first. */
  logins: ProxyLogin[]
}

/** The Traefik proxies of the host and the kinds of its other proxies, for which a new stack
 *  writes no labels. */
export interface ProxyDefaults {
  traefik: TraefikDefaults[]
  others: string[]
}

export const getProxyDefaults = (host: string) => get<ProxyDefaults>(`/api/hosts/${enc(host)}/proxy-defaults`)

/** MAX_REASON bounds the reason of a public route, as the route lists show it. */
export const MAX_REASON = 200

/** addressWhy says why an address is no DNS name for a route, '' if it is one: lower case, at most
 *  253 characters, at least two parts of 1 to 63 letters, digits, - and _. */
export function addressWhy(v: string): '' | 'empty' | 'name' {
  if (v === '') {
    return 'empty'
  }
  const parts = v.split('.')
  return v.length <= 253 && parts.length >= 2 && parts.every((p) => /^[a-z0-9_-]{1,63}$/.test(p)) ? '' : 'name'
}

/** reasonWhy says why a reason for a public route does not fit, '' if it does: one line, not
 *  empty, at most 200 characters. */
export function reasonWhy(v: string): '' | 'empty' | 'long' | 'line' {
  const r = v.trim()
  if (r === '') {
    return 'empty'
  }
  if ([...r].length > MAX_REASON) {
    return 'long'
  }
  return /[\u0000-\u001f\u007f-\u009f]/.test(r) ? 'line' : ''
}

/** The files that changed, what changed in them, the warnings, and the commands that connect
 *  the hubs to the new networks once the stack runs. */
export interface PlanAnswer {
  files: { path: string; content: string }[]
  changes: PlanNote[]
  warnings: PlanNote[]
  connect: string[]
}

/** planNetworks plans the networks into the Compose files; nothing is saved. */
export const planNetworks = (host: string, stack: string, input: PlanInput) =>
  post<PlanAnswer>(`/api/stacks/${enc(host)}/${enc(stack)}/plan`, input)

/** The names of a Compose file, in the order Compose looks for them. */
const COMPOSE_NAMES = ['compose.yaml', 'compose.yml', 'docker-compose.yaml', 'docker-compose.yml']

/** mainCompose is the Compose file of the files: the first of the names Compose looks for. */
export function mainCompose<T extends { path: string }>(files: T[]): T | undefined {
  for (const n of COMPOSE_NAMES) {
    const f = files.find((x) => x.path === n)
    if (f) {
      return f
    }
  }
  return undefined
}

/**
 * composeServices names the services of a Compose file in their order: the keys one step in
 * under services: at the start of a line. Enough to offer a choice; the server checks the name.
 */
export function composeServices(text: string): string[] {
  const out: string[] = []
  let inside = false
  let indent = ''
  for (const line of text.split('\n')) {
    if (/^\S/.test(line)) {
      inside = /^services:\s*(#.*)?$/.test(line)
      indent = ''
      continue
    }
    if (!inside || /^\s*(#.*)?$/.test(line)) {
      continue
    }
    const m = /^(\s+)(["']?)([A-Za-z0-9][A-Za-z0-9._-]*)\2:(\s|$)/.exec(line)
    const at = /^\s+/.exec(line)?.[0] ?? ''
    if (!indent) {
      indent = at
    }
    if (m && m[1] === indent && !out.includes(m[3]!)) {
      out.push(m[3]!)
    }
  }
  return out
}

/** The commands for the hubs of a stack just created, kept for its page, which takes them once. */
let connect: { host: string; stack: string; commands: string[] } | null = null

export function putConnect(host: string, stack: string, commands: string[]) {
  connect = commands.length ? { host, stack, commands } : null
}

export function takeConnect(host: string, stack: string): string[] {
  const c = connect && connect.host === host && connect.stack === stack ? connect.commands : []
  connect = null
  return c
}
