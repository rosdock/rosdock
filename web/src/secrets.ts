// The encryption of the .env files in the repository (prompt 6.8, D-152), as the browser API
// delivers it. The private key never comes here (M-API-05): only public keys and states.
import { del, get, post } from './api'

export type EncryptionState = 'off' | 'none' | 'key_missing' | 'classic' | 'unconfirmed' | 'ready'

export const FILE_STATES = ['encrypted', 'plain', 'partly', 'outdated', 'unreadable', 'foreign', 'invalid'] as const
export type FileState = (typeof FILE_STATES)[number]

export interface Recipient {
  key: string
  id: string
  name: string
  own: boolean
  refused: boolean
  added?: string
  added_by?: string
}

export interface SecretFile {
  path: string
  state: FileState
  /** Everybody who can read the repository can read a value or a comment of it. */
  readable?: boolean
}

/** What an action on the keys could not do: files that whoever could open them before still can. */
export interface KeyResult {
  skipped: string[]
}

export interface Review {
  added: Recipient[]
  removed: Recipient[]
  problem?: 'foreign' | 'invalid'
}

export interface Encryption {
  mode: 'encrypted' | 'off' | 'plaintext'
  state: EncryptionState
  key_source?: 'file' | 'variable'
  classic: boolean
  recipients: Recipient[]
  review?: Review
  files: SecretFile[]
  /** Settings files of sops besides .sops.yaml at the top, which rosdock does not check. */
  stray_configs: string[]
}

/** The commands of the user, as the example Compose file names the container. */
export const SHOW_KEY = 'docker exec rosdock-server rosdock-server age-key show'
export const NEW_KEY = 'docker exec rosdock-server rosdock-server age-key new'

export const getEncryption = () => get<Encryption>('/api/secrets')
export const createKey = () => post<void>('/api/confirm/secrets/key')
export const confirmKey = (shown: string[]) => post<KeyResult>('/api/confirm/secrets/key-backed-up', { shown })
export const addRecipient = (name: string, key: string) => post<KeyResult>('/api/confirm/secrets/recipients', { name, key })
export const removeRecipient = (id: string) => del<KeyResult>(`/api/confirm/secrets/recipients/${encodeURIComponent(id)}`)
export const decideRecipients = (accept: boolean, shown: string[]) => post<KeyResult>('/api/confirm/secrets/recipients/review', { accept, shown })
export const encryptFiles = (paths: string[]) => post<void>('/api/secrets/encrypt', { paths })

/** A short form of a key id, to compare by eye. */
export const shortID = (id: string) => (id.match(/.{1,4}/g) ?? []).slice(0, 4).join(' ')

/** What the button of a file can repair: rosdock has to be able to read the file. */
export const canEncrypt = (f: SecretFile) => f.state === 'plain' || f.state === 'partly' || f.state === 'outdated'

/** A private key pasted into the field of the name would land in a commit and the log. */
export const isPrivateKey = (raw: string) => /AGE-SECRET-KEY-/i.test(raw)

/** checkPublicKey names what is wrong with a key typed in, as a key of the texts; '' if nothing. */
export function checkPublicKey(raw: string): '' | 'private' | 'classic' | 'invalid' {
  const v = raw.trim()
  if (isPrivateKey(v)) {
    return 'private'
  }
  if (/^age1pq1[a-z0-9]{1000,3000}$/.test(v)) {
    return ''
  }
  return /^age1[a-z0-9]{50,70}$/.test(v) || v.startsWith('ssh-') ? 'classic' : 'invalid'
}
