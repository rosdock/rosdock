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
