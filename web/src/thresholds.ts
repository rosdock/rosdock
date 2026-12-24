// The thresholds of the metrics by level (D-174, step 6b): what a form shows and writes. The
// checks are those of the server (rosdockyml), so that a fault shows at its field before saving.
import { get, put } from './api'
import type { SettingsLevel } from './routes'

/** The thresholds in the order of the server (rosdockyml.ThresholdNames). */
export const THRESHOLD_NAMES = [
  'container_memory_percent_of_limit',
  'containers_memory_percent_of_host',
  'host_cpu_percent',
  'docker_disk_bytes',
  'docker_disk_growth_per_day_bytes',
] as const
export type ThresholdName = (typeof THRESHOLD_NAMES)[number]

const PERCENT: readonly string[] = ['container_memory_percent_of_limit', 'containers_memory_percent_of_host', 'host_cpu_percent']
export const isPercent = (name: ThresholdName) => PERCENT.includes(name)

/** The minutes without any level (rosdockyml.DefaultThresholdMinutes) and the most. */
export const DEFAULT_MINUTES = 5
export const MAX_MINUTES = 1440

export interface LimitSettings {
  /** "" where the level is not set. */
  warning: string
  error: string
}

export interface MetricsSettings {
  /** 0 where the level does not set it. */
  threshold_minutes: number
  /** A name without an entry takes the one above; an entry without warning and error is off. */
  thresholds: Partial<Record<ThresholdName, LimitSettings>>
}

export interface ThresholdLevels {
  global: MetricsSettings
  site?: string
  site_level?: MetricsSettings
  agent?: MetricsSettings
}

export interface ThresholdSettingsPage extends ThresholdLevels {
  problem?: { path: string; message: string }
}

const enc = encodeURIComponent

export const getThresholdSettings = () => get<ThresholdSettingsPage>('/api/settings/thresholds')
export const getHostThresholds = (host: string) => get<ThresholdSettingsPage>(`/api/hosts/${enc(host)}/thresholds`)

/** putThresholds writes a level: name is the site or the host, empty for all hosts. */
export function putThresholds(level: SettingsLevel, name: string, m: MetricsSettings) {
  switch (level) {
    case 'site':
      return put<void>(`/api/sites/${enc(name)}/thresholds`, m)
    case 'agent':
      return put<void>(`/api/hosts/${enc(name)}/thresholds`, m)
    default:
      return put<void>('/api/settings/thresholds', m)
  }
}

/** Where a level takes a value from that it does not set itself. */
export type From = 'global' | 'site' | 'default'

/** ownOf returns the settings of the level of a form; empty where it has none yet. */
export function ownOf(levels: ThresholdLevels, level: SettingsLevel): MetricsSettings {
  const empty: MetricsSettings = { threshold_minutes: 0, thresholds: {} }
  switch (level) {
    case 'site':
      return levels.site_level ?? empty
    case 'agent':
      return levels.agent ?? empty
    default:
      return levels.global
  }
}

/** The levels above a level, the nearest first. */
function above(levels: ThresholdLevels, level: SettingsLevel): { m: MetricsSettings; from: 'global' | 'site' }[] {
  const out: { m: MetricsSettings; from: 'global' | 'site' }[] = []
  if (level === 'agent' && levels.site_level) {
    out.push({ m: levels.site_level, from: 'site' })
  }
  if (level !== 'global') {
    out.push({ m: levels.global, from: 'global' })
  }
  return out
}

/** inheritedMinutes are the minutes a level gets when it does not set them. */
export function inheritedMinutes(levels: ThresholdLevels, level: SettingsLevel): { value: number; from: From } {
  const u = above(levels, level).find((u) => u.m.threshold_minutes > 0)
  return u ? { value: u.m.threshold_minutes, from: u.from } : { value: DEFAULT_MINUTES, from: 'default' }
}

/** inheritedLimit is the threshold a level gets when it has no entry; null without any. */
export function inheritedLimit(levels: ThresholdLevels, level: SettingsLevel, name: ThresholdName): { value: LimitSettings | null; from: From } {
  const u = above(levels, level).find((u) => u.m.thresholds[name])
  if (!u) {
    return { value: null, from: 'default' }
  }
  const l = u.m.thresholds[name] as LimitSettings
  return { value: l.warning || l.error ? l : null, from: u.from }
}

/** How a level holds a threshold: as above, its own limits, or off. */
export type Mode = 'inherit' | 'own' | 'off'

export interface LimitRow {
  name: ThresholdName
  mode: Mode
  warning: string
  error: string
}

export interface ThresholdForm {
  /** Whether the level takes the minutes from above or sets its own in minutes. */
  minutesMode: 'inherit' | 'own'
  minutes: string
  rows: LimitRow[]
}

export function formOf(m: MetricsSettings): ThresholdForm {
  return {
    minutesMode: m.threshold_minutes > 0 ? 'own' : 'inherit',
    minutes: m.threshold_minutes > 0 ? String(m.threshold_minutes) : '',
    rows: THRESHOLD_NAMES.map((name) => {
      const l = m.thresholds[name]
      if (!l) {
        return { name, mode: 'inherit', warning: '', error: '' }
      }
      return { name, mode: l.warning || l.error ? 'own' : 'off', warning: l.warning, error: l.error }
    }),
  }
}

/** settingsOf is what the form saves; it is checked first with faultsOf. */
export function settingsOf(f: ThresholdForm): MetricsSettings {
  const thresholds: Partial<Record<ThresholdName, LimitSettings>> = {}
  for (const r of f.rows) {
    if (r.mode === 'own') {
      thresholds[r.name] = { warning: r.warning.trim(), error: r.error.trim() }
    } else if (r.mode === 'off') {
      thresholds[r.name] = { warning: '', error: '' }
    }
  }
  return { threshold_minutes: f.minutesMode === 'own' ? Number(f.minutes.trim()) : 0, thresholds }
}

/** The sizes of the server (rosdockyml.BytesPattern), with their factors. */
const BYTES = /^([0-9]{1,15}(?:\.[0-9]{1,6})?) ?(B|[kK]B|MB|GB|TB|KiB|MiB|GiB|TiB)$/
const UNITS: Record<string, number> = { B: 1, kB: 1e3, KB: 1e3, MB: 1e6, GB: 1e9, TB: 1e12, KiB: 2 ** 10, MiB: 2 ** 20, GiB: 2 ** 30, TiB: 2 ** 40 }

/** parseBytes reads a size as the server does; null when the server would refuse it. */
export function parseBytes(s: string): number | null {
  const m = BYTES.exec(s.trim())
  if (!m) {
    return null
  }
  const v = Number(m[1]) * (UNITS[m[2] as string] as number)
  return v >= 1 && v <= 2 ** 60 ? v : null
}

/** parseShare reads a share as the server does, a comma as the point; null when it is not one. */
export function parseShare(s: string): number | null {
  const t = s.trim().replace(',', '.')
  if (!/^([0-9]+\.?[0-9]*|\.[0-9]+)([eE][-+]?[0-9]+)?$/.test(t)) {
    return null
  }
  const v = Number(t)
  return v > 0 && v < 100 ? v : null
}

/** A fault of a field: the key of its text under thresholdSettings.faults. */
export type Fault = 'percent' | 'bytes' | 'order' | 'empty' | 'minutes'

export interface Faults {
  minutes?: Fault
  rows: Partial<Record<ThresholdName, { warning?: Fault; error?: Fault }>>
}

/** faultsOf checks the form like the server; none when it may be saved. */
export function faultsOf(f: ThresholdForm): Faults {
  const out: Faults = { rows: {} }
  const min = f.minutes.trim()
  // Minutes of its own must be there: an empty field would quietly take the ones from above.
  if (f.minutesMode === 'own' && !(/^[0-9]+$/.test(min) && Number(min) >= 1 && Number(min) <= MAX_MINUTES)) {
    out.minutes = 'minutes'
  }
  for (const r of f.rows) {
    if (r.mode !== 'own') {
      continue
    }
    const read = (s: string) => (isPercent(r.name) ? parseShare(s) : parseBytes(s))
    const bad: Fault = isPercent(r.name) ? 'percent' : 'bytes'
    const w = r.warning.trim()
    const e = r.error.trim()
    const row: { warning?: Fault; error?: Fault } = {}
    if (!w && !e) {
      row.warning = 'empty'
    }
    const wv = w ? read(w) : null
    const ev = e ? read(e) : null
    if (w && wv === null) {
      row.warning = bad
    }
    if (e && ev === null) {
      row.error = bad
    }
    if (wv !== null && ev !== null && wv >= ev) {
      row.error = 'order'
    }
    if (row.warning || row.error) {
      out.rows[r.name] = row
    }
  }
  return out
}

export const hasFaults = (f: Faults) => !!f.minutes || Object.keys(f.rows).length > 0
