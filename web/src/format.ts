// Times and numbers for people (prompt 8, 8.1): stored and sent in UTC, shown in the time
// zone of the browser with the UTC time in the tooltip. Units go through Intl, which knows
// the plural forms of each language; counts go to the ICU messages as numbers.
import { ApiError } from './api'
import type { Zone } from './timezone'

type Translate = (key: string, params?: Record<string, unknown>) => string
type Exists = (key: string) => boolean

/**
 * dateLocale is the language of dates: English as in Britain, day before month and 24 hours,
 * as rosdock is mostly read in Europe (19 Dec 2026, 18:39:59 instead of Dec 19, 2026, 6:39:59 PM).
 */
export const dateLocale = (locale: string) => (locale === 'en' ? 'en-GB' : locale)

/** formatTime shows a time in timeZone, or in the browser's zone without one (prompt 8.1). */
export function formatTime(iso: string, locale: string, timeZone?: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) {
    return iso
  }
  try {
    return new Intl.DateTimeFormat(dateLocale(locale), { dateStyle: 'medium', timeStyle: 'medium', timeZone }).format(d)
  } catch {
    return new Intl.DateTimeFormat(dateLocale(locale), { dateStyle: 'medium', timeStyle: 'medium' }).format(d)
  }
}

/** formatTimeParts gives date and clock time apart, for two lines in a narrow column. */
export function formatTimeParts(iso: string, locale: string, timeZone?: string): [string, string] {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) {
    return [iso, '']
  }
  const part = (o: Intl.DateTimeFormatOptions) => {
    try {
      return new Intl.DateTimeFormat(dateLocale(locale), { ...o, timeZone }).format(d)
    } catch {
      return new Intl.DateTimeFormat(dateLocale(locale), o).format(d)
    }
  }
  return [part({ dateStyle: 'medium' }), part({ timeStyle: 'medium' })]
}

export function formatUTC(iso: string, locale: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) {
    return iso
  }
  return new Intl.DateTimeFormat(dateLocale(locale), { dateStyle: 'medium', timeStyle: 'medium', timeZone: 'UTC' }).format(d)
}

/**
 * formatRelative says how far a time lies from now, as "3 minutes ago" or "in 2 hours", when
 * it is less than `hours` away; else undefined, and the page shows the date. Below a minute it
 * is `justNow`. `short` gives "3 min ago" for narrow columns.
 */
export function formatRelative(iso: string, now: number, locale: string, hours: number, justNow: string, short = false): string | undefined {
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) {
    return undefined
  }
  const diff = then - now
  // Down, so that 59 seconds are still just now.
  const minutes = Math.floor(Math.abs(diff) / 60_000)
  if (minutes >= hours * 60) {
    return undefined
  }
  if (minutes < 1) {
    return justNow
  }
  const rel = new Intl.RelativeTimeFormat(dateLocale(locale), { numeric: 'always', style: short ? 'short' : 'long' })
  const sign = diff < 0 ? -1 : 1
  return minutes < 60 ? rel.format(sign * minutes, 'minute') : rel.format(sign * Math.round(minutes / 60), 'hour')
}

export function formatUnit(value: number, unit: 'second' | 'minute' | 'day', locale: string): string {
  return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(value)
}

/** formatAgo says how long ago a time was, in minutes, hours or days: "5 minutes ago". */
export function formatAgo(iso: string, now: number, locale: string): string {
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) {
    return iso
  }
  const minutes = Math.max(0, Math.round((now - then) / 60_000))
  const rel = new Intl.RelativeTimeFormat(locale, { numeric: 'always' })
  if (minutes < 60) {
    return rel.format(-minutes, 'minute')
  }
  const hours = Math.round(minutes / 60)
  return hours < 48 ? rel.format(-hours, 'hour') : rel.format(-Math.round(hours / 24), 'day')
}

export function formatNumber(value: number, locale: string): string {
  return new Intl.NumberFormat(locale).format(value)
}

/** errorText translates an error of the API, with its parameters. */
export function errorText(err: unknown, t: Translate, te: Exists, locale: string): string {
  if (!(err instanceof ApiError)) {
    // A fault in the page itself: its details belong in the console of the browser.
    console.error(err)
    return t('errors.page')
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

/** Who or what started an action: a person, a script with a token, rosdock itself (D-143). */
export type Trigger = 'person' | 'api' | 'auto'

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
  trigger: Trigger
  /** Why rosdock did it by itself: the last part of a key under audit.causes. */
  cause?: string
  reason?: string
  result: 'ok' | 'rejected' | 'failed'
  commit?: string
  digests?: string
  job?: string
}

/** A time as the server writes it into a parameter (expires, until, since): ISO 8601 in UTC. */
const isoTime = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/

/**
 * auditText translates an audit entry (prompt 6.14): the code is the message, the
 * parameters fill it. Values that are themselves codes (factor, reason) are translated too;
 * numbers with a unit go through Intl; times are shown like the time of the entry, in zone
 * as resolveZone gives it: its label is empty when the zone is the browser's (prompt 8.1).
 */
export function auditText(e: AuditEntry, t: Translate, te: Exists, locale: string, zone: Zone = { label: '' }): string {
  const key = `events.${e.code}`
  if (!te(key)) {
    return t('events.unknown', { code: e.code })
  }
  const p: Record<string, unknown> = { ...e.params }
  for (const [k, v] of Object.entries(e.params)) {
    if (isoTime.test(v)) {
      p[k] = formatTime(v, locale, zone.timeZone) + (zone.label ? ` ${zone.label}` : '')
    }
  }
  // An agent that never signed in has no key: said in words instead of an empty value. The
  // messages use only the parameters of the server (web/locales_test.go).
  if (e.params.key_id === '') {
    p.key_id = t('audit.noKey')
  }
  // Entries from before the time of day of the update checks (D-166) have none.
  if (e.code === 'settings.updates.changed' && e.params.at === undefined) {
    p.at = 'none'
  }
  // Entries written before the counts of moved passwords (D-163) and Compose files (D-169) came
  // moved and named none.
  if (e.code === 'stack.adopted') {
    p.moved ??= '0'
    p.compose_files ??= '0'
  }
  // Deploys queued before the choice of leftover containers (D-189) removed none.
  if (e.code === 'stack.deploy') {
    p.remove_orphans ??= 'false'
  }
  // Stacks created before a copy named its source took no moved names along (D-165).
  if (e.code === 'stack.created') {
    p.from ??= 'none'
    p.moved ??= '0'
  }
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
