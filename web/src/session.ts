// The login of this browser (prompt 5.2, architecture 7.2).
import { reactive } from 'vue'
import { ApiError, get, post, setHooks } from './api'

export interface SessionInfo {
  actor: string
  mode: 'password' | 'proxy'
  csrf: string
  reconfirmed_until?: string
  /** What the reconfirmation asks for, in mode password; mode proxy has none (D-111). */
  confirm: { password: boolean; totp: boolean }
  /** Mode proxy: sign-out address of the login proxy; without it no sign-out button (D-111). */
  logout_url?: string
  version: string
  commit: string
  debug: boolean
  /** Time zones of the UI (prompt 8.1): the default mode and the zone of the server. */
  timezone?: { mode: string; server: string }
}

export const session = reactive<{ info: SessionInfo | null }>({ info: null })

setHooks({ csrf: () => session.info?.csrf ?? '' })

/**
 * loadSession asks the server who is logged in. In mode proxy this starts the session. It
 * returns null without a session and throws for other errors, for example a refused proxy.
 */
export async function loadSession(): Promise<SessionInfo | null> {
  try {
    session.info = await get<SessionInfo>('/api/auth/session')
  } catch (e) {
    session.info = null
    if (!(e instanceof ApiError && e.status === 401)) {
      throw e
    }
  }
  return session.info
}

export async function login(password: string, totp: string): Promise<void> {
  session.info = await post<SessionInfo>('/api/auth/login', { password, totp })
}

export async function logout(): Promise<void> {
  try {
    await post<void>('/api/auth/logout')
  } finally {
    session.info = null
  }
}

export interface ReconfirmInput {
  password?: string
  totp?: string
}

export async function reconfirm(input: ReconfirmInput): Promise<void> {
  session.info = await post<SessionInfo>('/api/confirm/session', input)
}
