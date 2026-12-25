// The settings of watching after a deploy (B2.2, D-187): how long the hosts watch the services
// they started, and patterns of their own for lines that are a warning or an error, besides the
// usual ones. The key watch of /_rosdock.yml, under /api/settings/watch.
import { get, put } from './api'

export interface WatchSettings {
  /** null where the file does not set it: then the hosts watch default_seconds. 0 is off. */
  seconds: number | null
  warn: string[]
  error: string[]
}

export interface WatchSettingsPage {
  watch: WatchSettings
  default_seconds: number
  max_seconds: number
  max_patterns: number
  max_pattern: number
  problem?: { path: string; message: string }
}

export const getWatchSettings = () => get<WatchSettingsPage>('/api/settings/watch')
export const putWatchSettings = (w: WatchSettings) => put<void>('/api/settings/watch', w)

/** The form: watching on or off, the seconds as typed ('' for the usual time), one pattern a line. */
export interface WatchForm {
  on: boolean
  /** Typed as text, but a field of type number: Vue gives a number once something is typed. */
  seconds: string
  warn: string
  error: string
}

export function formOf(w: WatchSettings): WatchForm {
  return {
    on: w.seconds !== 0,
    seconds: w.seconds ? String(w.seconds) : '',
    warn: w.warn.join('\n'),
    error: w.error.join('\n'),
  }
}

/** patterns are the lines of a field, without spaces around them and without empty lines. */
export const patterns = (text: string) => text.split('\n').map((l) => l.trim()).filter((l) => l !== '')

/** settingsOf turns the form into what is saved; the error names what is wrong, '' if nothing. */
export function settingsOf(f: WatchForm, max: number): { settings: WatchSettings; error: '' | 'seconds' } {
  const settings: WatchSettings = { seconds: null, warn: patterns(f.warn), error: patterns(f.error) }
  if (!f.on) {
    return { settings: { ...settings, seconds: 0 }, error: '' }
  }
  const s = String(f.seconds).trim()
  if (s === '') {
    return { settings, error: '' }
  }
  const n = Number(s)
  if (!/^\d+$/.test(s) || n < 1 || n > max) {
    return { settings, error: 'seconds' }
  }
  return { settings: { ...settings, seconds: n }, error: '' }
}

/** same says whether two settings save the same. */
export const same = (a: WatchSettings, b: WatchSettings) =>
  a.seconds === b.seconds && a.warn.join('\n') === b.warn.join('\n') && a.error.join('\n') === b.error.join('\n')
