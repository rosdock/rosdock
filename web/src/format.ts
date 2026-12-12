// Times and numbers for people (prompt 8, 8.1): stored and sent in UTC, shown in the time
// zone of the browser with the UTC time in the tooltip. Units go through Intl, which knows
// the plural forms of each language; counts go to the ICU messages as numbers.
import { ApiError } from './api'

type Translate = (key: string, params?: Record<string, unknown>) => string
type Exists = (key: string) => boolean

/** formatTime shows a time in timeZone, or in the browser's zone without one (prompt 8.1). */
export function formatTime(iso: string, locale: string, timeZone?: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) {
    return iso
  }
  try {
    return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium', timeZone }).format(d)
  } catch {
    return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium' }).format(d)
  }
}

export function formatUTC(iso: string, locale: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) {
    return iso
  }
  return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium', timeZone: 'UTC' }).format(d)
}

export function formatUnit(value: number, unit: 'second' | 'minute' | 'day', locale: string): string {
  return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(value)
}

export function formatNumber(value: number, locale: string): string {
  return new Intl.NumberFormat(locale).format(value)
}

/** errorText translates an error of the API, with its parameters. */
export function errorText(err: unknown, t: Translate, te: Exists, locale: string): string {
  if (!(err instanceof ApiError)) {
    return t('errors.unknown', { code: 'ui' })
  }
  const key = `errors.${err.code}`
  if (!te(key)) {
    return t('errors.unknown', { code: err.code })
  }
  const params: Record<string, unknown> = { ...err.params }
  const seconds = Number(err.params.seconds)
  if (Number.isFinite(seconds)) {
    params.wait = formatUnit(seconds, 'second', locale)
  }
  return t(key, params)
}

export interface AuditEntry {
  id: string
  time: string
  level: 'info' | 'warn' | 'error'
  code: string
  params: Record<string, string>
  agent?: string
  stack?: string
  container?: string
  actor: string
  reason?: string
  result: 'ok' | 'rejected' | 'failed'
  commit?: string
  digests?: string
  job?: string
}

/**
 * auditText translates an audit entry (prompt 6.14): the code is the message, the
 * parameters fill it. Values that are themselves codes (factor, reason) are translated too;
 * numbers with a unit go through Intl.
 */
export function auditText(e: AuditEntry, t: Translate, te: Exists, locale: string): string {
  const key = `events.${e.code}`
  if (!te(key)) {
    return t('events.unknown', { code: e.code })
  }
  const p: Record<string, unknown> = { ...e.params }
  if (e.params.factor !== undefined) {
    const f = `factors.${e.params.factor}`
    p.factor = te(f) ? t(f) : e.params.factor
  }
  if (e.params.reason !== undefined) {
    const r = `reasons.${e.params.reason}`
    p.reason = te(r) ? t(r) : e.params.reason
  }
  if (e.params.minutes !== undefined) {
    p.minutes = formatUnit(Number(e.params.minutes), 'minute', locale)
  }
  if (e.params.days !== undefined) {
    p.days = formatUnit(Number(e.params.days), 'day', locale)
  }
  // Counts stay numbers: the message picks the plural form and formats them (ICU, i18n.ts).
  for (const k of ['count', 'attempts']) {
    if (e.params[k] !== undefined) {
      p[k] = Number(e.params[k])
    }
  }
  return t(key, p)
}
