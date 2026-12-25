// The editor of a stack (B2.3, prompt 6.5, D-188): the files of the stack in the repository,
// saving several in one commit after the check of the host (D-183), restoring a deleted file, and
// the history and the changes of a commit, read only. The server never sends the content of a
// file with secrets; those have a page of their own.
import { get, post, put } from './api'

/** Why a file cannot be opened or saved in the editor. */
export type EditWhy = 'secret' | 'reserved' | 'link' | 'submodule' | 'too_large' | 'binary' | 'name'

/** A file of the stack in the repository, without its content. */
export interface EditorFile {
  path: string
  /** The Git object of the content: saving names it as the state the file was edited from.
   *  Missing for a file with secrets. */
  oid?: string
  size: number
  executable?: boolean
  /** A file of rosdock (_rosdock.yml, .rosdockignore), which never goes to the host. */
  settings?: boolean
  editable: boolean
  /** Why it is not editable, as far as name, kind and size tell; that the content is text and not
   *  encrypted shows only when it is opened. */
  why?: EditWhy
}

/** A file the stack had and that a commit deleted: it can be restored. */
export interface DeletedFile {
  path: string
  /** The commit that deleted it. */
  commit: string
  at: string
}

export interface StackFiles {
  /** The commit the list was read at: the base of saving. */
  commit: string
  files: EditorFile[]
  deleted: DeletedFile[]
  /** True when the folder held more files than the server lists. */
  truncated?: boolean
}

export interface FileContent {
  path: string
  commit: string
  oid: string
  executable?: boolean
  content: string
  /** At an older commit: the values of the secret files the stack has now are shown as ***. */
  masked?: boolean
}

export type ChangeStatus = 'A' | 'M' | 'D' | 'T'

/** One commit that changed the stack, with the files it changed (paths relative to the stack). */
export interface HistoryEntry {
  commit: string
  parent?: string
  author: string
  at: string
  subject: string
  /** Rosdock-Action of the commit, such as edit-stack or adopt-stack. */
  action?: string
  trigger?: string
  changes: { status: ChangeStatus; path: string }[]
}

export interface StackHistory {
  items: HistoryEntry[]
  total: number
}

/** One file a commit changed: the text before and after, where the editor may show it. */
export interface FileChange {
  path: string
  status: ChangeStatus
  old_oid?: string
  new_oid?: string
  old: string | null
  new: string | null
  why?: EditWhy
  /** The values of the secret files the stack has now are shown as *** in old and new. */
  masked?: boolean
}

export interface CommitChanges {
  commit: string
  parent?: string
  author: string
  at: string
  subject: string
  action?: string
  trigger?: string
  files: FileChange[]
}

export interface SaveFileInput {
  path: string
  /** The oid the file was read with; '' for a new file. */
  oid: string
  content: string
  delete?: boolean
}

export interface SaveInput {
  /** The commit the files were read at. */
  base: string
  files: SaveFileInput[]
  /** Save a file although the check for passwords found something in it: path → reason. */
  reasons?: Record<string, string>
}

/** A file that changed in the repository since it was read; oid is what it is now, missing if it
 *  is gone. */
export interface Conflict {
  path: string
  oid?: string
}

/** A finding of the check for passwords: where, never the value. */
export interface Leak {
  path: string
  line: number
  rule: string
}

/** What saving did. Without commit nothing was saved: conflicts, leaks, error or error_hidden say why, or
 *  unchanged that nothing differed from the repository. */
export interface SaveResult {
  commit?: string
  saved: string[]
  deleted: string[]
  conflicts: Conflict[]
  leaks: Leak[]
  /** What Docker Compose said of the new state on the host. */
  error?: string
  /** Compose found an error, and its text is withheld as it held a part of a secret value. */
  error_hidden?: boolean
  unchanged?: boolean
  /** Files saved with a finding and a reason. */
  hidden: string[]
}

const enc = encodeURIComponent
const stackBase = (host: string, stack: string) => `/api/stacks/${enc(host)}/${enc(stack)}`

/** filePath is the address of one file: each part of its path encoded on its own. */
export const filePath = (host: string, stack: string, path: string) => `${stackBase(host, stack)}/files/${path.split('/').map(enc).join('/')}`

export const getStackFiles = (host: string, stack: string) => get<StackFiles>(`${stackBase(host, stack)}/files`)

/** getFile reads a file at commit, or at the head of the repository without one. */
export const getFile = (host: string, stack: string, path: string, commit = '') =>
  get<FileContent>(commit ? `${filePath(host, stack, path)}?commit=${enc(commit)}` : filePath(host, stack, path))

export const saveFiles = (host: string, stack: string, input: SaveInput) => put<SaveResult>(`${stackBase(host, stack)}/files`, input)

export const restoreFile = (host: string, stack: string, path: string, reasons?: Record<string, string>) =>
  post<SaveResult>(`${stackBase(host, stack)}/files/restore`, reasons ? { path, reasons } : { path })

export const getHistory = (host: string, stack: string, offset = 0, limit = 50) =>
  get<StackHistory>(`${stackBase(host, stack)}/history?offset=${offset}&limit=${limit}`)

export const getCommit = (host: string, stack: string, commit: string) => get<CommitChanges>(`${stackBase(host, stack)}/commits/${enc(commit)}`)

/** An open file as the editor holds it: what was read and what is typed now. */
export interface OpenFile {
  path: string
  /** '' for a new file. */
  oid: string
  /** The text as read; '' for a new file. */
  read: string
  text: string
  deleted?: boolean
}

/** saveInput lists the files that differ from what was read, the text exactly as typed. */
export function saveInput(base: string, open: OpenFile[], reasons: Record<string, string> = {}): SaveInput {
  const files: SaveFileInput[] = []
  for (const f of open) {
    if (f.deleted) {
      if (f.oid) files.push({ path: f.path, oid: f.oid, content: '', delete: true })
    } else if (!f.oid || f.text !== f.read) {
      files.push({ path: f.path, oid: f.oid, content: f.text })
    }
  }
  const used = Object.fromEntries(Object.entries(reasons).filter(([p, r]) => r.trim() !== '' && files.some((f) => f.path === p)))
  return Object.keys(used).length > 0 ? { base, files, reasons: used } : { base, files }
}

/** saved says whether saving made a commit. */
export const saved = (r: SaveResult) => !!r.commit
