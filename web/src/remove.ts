// Removing a stack and the archive (B2.4, D-189): the preview names what goes from the host, the
// remove is a queued job behind a reconfirmation and the typed name of the stack, and the
// archive lists the stacks moved out of the way, reads their files like the editor and deletes
// an entry for good.
import { get, post, put } from './api'
import type { FileContent, SaveInput, SaveResult, StackFiles } from './editor'
import type { DeployState } from './deploy'
import type { CreateResult } from './newstack'

/** A volume that `down --volumes` would delete. */
export interface RemoveVolume {
  name: string
  driver: string
  /** Its size; below zero when Docker did not say. */
  size_bytes: number
}

export interface RemovePreview {
  /** The name Compose uses for the stack. */
  project: string
  containers: string[]
  /** The volumes Compose made for the project: those that go when the person chooses them. */
  volumes: RemoveVolume[]
  /** The repository has the folder of the stack, so it can be archived. */
  in_repo: boolean
  /** The host takes deleting the volumes: a container or a deploy ties the project to the stack. */
  volumes_sure: boolean
  deploy: DeployState
}

export interface RemoveInput {
  /** The name of the stack, typed by the person. */
  confirm: string
  archive: boolean
  volumes: boolean
}

/** What the person chose for a remove, as the job keeps it. */
export interface RemoveChoice {
  archive: boolean
  volumes: boolean
}

/** What the host reported at the end of a remove. */
export interface RemoveData {
  project?: string
  /** The files rosdock deleted. */
  removed?: number
  /** Files it left, as they changed on the host since it wrote them. */
  kept?: string[]
  /** The folder of the stack is gone: nothing else was in it. */
  folder?: boolean
}

export interface ArchiveEntry {
  host: string
  name: string
  /** When the entry was archived. */
  archived: string
  actor: string
  commit: string
  /** The volumes of the stack were deleted with it. */
  without_volumes?: boolean
  /** The last change of the entry in the archive, after it was archived. */
  changed?: string
  files: number
}

export interface ArchiveList {
  commit?: string
  items: ArchiveEntry[]
  /** More entries than the server lists. */
  truncated?: boolean
}

const enc = encodeURIComponent
const entry = (host: string, name: string) => `/api/archive/${enc(host)}/${enc(name)}`

export const previewRemove = (host: string, stack: string) => get<RemovePreview>(`/api/stacks/${enc(host)}/${enc(stack)}/remove/preview`)

/** removeStack queues the remove; the route asks for the password again if it was entered a
 *  while ago. */
export const removeStack = (host: string, stack: string, input: RemoveInput) =>
  post<{ job: string }>(`/api/confirm/stacks/${enc(host)}/${enc(stack)}/remove`, input)

export const getArchive = () => get<ArchiveList>('/api/archive')
export const getArchiveFiles = (host: string, name: string) => get<StackFiles>(`${entry(host, name)}/files`)

/** getArchiveFile reads one file of an entry; each part of its path is encoded on its own. */
export const getArchiveFile = (host: string, name: string, path: string) =>
  get<FileContent>(`${entry(host, name)}/files/${path.split('/').map(enc).join('/')}`)

/** saveArchived saves files of an entry in one commit, with the checks of the editor except the
 *  check of a host; a finding of gitleaks cannot be saved with a reason here. */
export const saveArchived = (host: string, name: string, input: SaveInput) => put<SaveResult>(`${entry(host, name)}/files`, input)

/** restoreArchived writes back a file that an edit in the archive deleted. */
export const restoreArchived = (host: string, name: string, path: string) =>
  post<SaveResult>(`${entry(host, name)}/files/restore`, { path })

/** What restoring an entry sends: the host and name of the stack it becomes, and values for
 *  the variables its .env does not set. */
export interface UnarchiveInput {
  host: string
  stack: string
  values?: Record<string, string>
}

/** unarchive brings an entry back as a stack in one commit, after the check of the host; an
 *  answer with missing names saved nothing. */
export const unarchive = (host: string, name: string, input: UnarchiveInput) => post<CreateResult>(`${entry(host, name)}/unarchive`, input)

export const deleteArchived = (host: string, name: string, confirm: string) => post<null>(`/api/confirm/archive/${enc(host)}/${enc(name)}/delete`, { confirm })

/** The archive page of an entry. */
export const archivePath = (host: string, name: string) => `/archive/${enc(host)}/${enc(name)}`

/** The editor of an entry. */
export const archiveFilesPath = (host: string, name: string) => `${archivePath(host, name)}/files`
