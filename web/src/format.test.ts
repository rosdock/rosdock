import { describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { ApiError } from './api'
import { auditText, errorText, formatAgo, formatRelative, formatTime, formatUnit, type AuditEntry } from './format'
import { messageCompiler } from './i18n'
import de from './locales/de.json'
import en from './locales/en.json'

function tr(locale: 'en' | 'de') {
  const i18n = createI18n({ legacy: false, messageCompiler, locale, fallbackLocale: 'en', messages: { en, de } })
  const g = i18n.global
  return { t: (k: string, p?: Record<string, unknown>) => g.t(k, p ?? {}), te: (k: string) => g.te(k) }
}

const entry = (code: string, params: Record<string, string>): AuditEntry => ({
  id: '1', time: '2026-12-12T08:00:00.000Z', level: 'warn', code, params, actor: 'rosdock-user', trigger: 'person', result: 'rejected',
})

describe('format', () => {
  it('uses the plural forms of the language for units', () => {
    expect(formatUnit(1, 'second', 'en')).toBe('1 second')
    expect(formatUnit(30, 'second', 'en')).toBe('30 seconds')
    expect(formatUnit(1, 'minute', 'de')).toBe('1 Minute')
    expect(formatUnit(15, 'minute', 'de')).toBe('15 Minuten')
  })

  it('says how long ago a time was, never in the future', () => {
    const now = Date.parse('2026-12-19T12:00:00Z')
    expect(formatAgo('2026-12-19T11:55:00Z', now, 'en')).toBe('5 minutes ago')
    expect(formatAgo('2026-12-19T11:59:00Z', now, 'de')).toBe('vor 1 Minute')
    expect(formatAgo('2026-12-19T12:03:00Z', now, 'en')).toBe('0 minutes ago')
    expect(formatAgo('2026-12-19T09:00:00Z', now, 'de')).toBe('vor 3 Stunden')
    expect(formatAgo('2026-12-16T12:00:00Z', now, 'de')).toBe('vor 3 Tagen')
    expect(formatAgo('never', now, 'en')).toBe('never')
  })

  it('says ago or in for a time less than the limit away, else leaves it to the date', () => {
    const now = Date.parse('2026-12-19T12:00:00Z')
    const rel = (iso: string, locale: string, hours = 24, short = false) => formatRelative(iso, now, locale, hours, 'just now', short)
    expect(rel('2026-12-19T11:59:40Z', 'en')).toBe('just now')
    expect(rel('2026-12-19T11:59:05Z', 'en')).toBe('just now')
    expect(rel('2026-12-19T11:57:00Z', 'en')).toBe('3 minutes ago')
    expect(rel('2026-12-19T11:57:00Z', 'de')).toBe('vor 3 Minuten')
    expect(rel('2026-12-19T11:57:00Z', 'de', 24, true)).toBe('vor 3 Min.')
    expect(rel('2026-12-19T14:00:00Z', 'en')).toBe('in 2 hours')
    expect(rel('2026-12-18T13:00:00Z', 'de')).toBe('vor 23 Stunden')
    expect(rel('2026-12-18T12:00:00Z', 'de')).toBeUndefined()
    expect(rel('2026-12-19T10:00:00Z', 'de', 1)).toBeUndefined()
    expect(rel('never', 'en')).toBeUndefined()
  })

  it('writes English dates as in Britain: day first, 24 hours', () => {
    expect(formatTime('2026-12-19T18:39:59Z', 'en', 'UTC')).toBe('19 Dec 2026, 18:39:59')
    expect(formatTime('2026-12-19T18:39:59Z', 'de', 'UTC')).toBe('19.12.2026, 18:39:59')
  })

  it('translates errors with parameters', () => {
    const { t, te } = tr('en')
    expect(errorText(new ApiError(429, 'auth.rate_limited', { seconds: '1' }), t, te, 'en')).toBe('Too many attempts. Try again in 1 second.')
    expect(errorText(new ApiError(401, 'auth.login.invalid'), t, te, 'en')).toBe('Wrong password or one-time code.')
    expect(errorText(new ApiError(400, 'no.such.code'), t, te, 'en')).toBe('Something went wrong (code no.such.code).')
    // A fault of the page itself: a plain sentence, the details in the console.
    const log = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    expect(errorText(new Error('x'), t, te, 'en')).toBe(en.errors.page)
    expect(log).toHaveBeenCalledOnce()
    log.mockRestore()
  })

  it('translates audit entries, also the codes inside them', () => {
    const de1 = tr('de')
    expect(auditText(entry('auth.login.failed', { ip: '192.0.2.1', factor: 'totp_reused' }), de1.t, de1.te, 'de'))
      .toBe('Anmeldung von 192.0.2.1 fehlgeschlagen: Einmalcode schon benutzt')
    expect(auditText(entry('auth.locked', { ip: '192.0.2.1', minutes: '15' }), de1.t, de1.te, 'de'))
      .toBe('Adresse 192.0.2.1 für 15 Minuten gesperrt, nach zu vielen Fehlversuchen')
    const en1 = tr('en')
    expect(auditText(entry('auth.sessions.revoked', { count: '1200', reason: 'credentials_changed' }), en1.t, en1.te, 'en'))
      .toBe('1,200 sessions ended, because the sign-in settings changed')
    expect(auditText(entry('agent.unknown', {}), en1.t, en1.te, 'en')).toBe('Event agent.unknown')
    // D-166: the time of day of the update checks, and entries from before it without one.
    const upd = { interval: '24', pause: '10', stale: '180', platform: 'host' }
    expect(auditText(entry('settings.updates.changed', { ...upd, at: '03:00' }), de1.t, de1.te, 'de'))
      .toContain('alle 24 Stunden ab 03:00 Uhr, 10 Sekunden')
    expect(auditText(entry('settings.updates.changed', upd), en1.t, en1.te, 'en')).toContain('every 24 hours, 10 seconds')
    // A takeover written before the count of moved passwords came moved none.
    const adopted = { stack: 'app', files: '2', left_out: '0', ignored: '0', hidden: '0', plain: '0' }
    expect(auditText(entry('stack.adopted', adopted), en1.t, en1.te, 'en')).toBe('Stack app taken over into the repo: 2 files.')
    expect(auditText(entry('stack.adopted', { ...adopted, moved: '1' }), de1.t, de1.te, 'de'))
      .toBe('Stack app ins Repo übernommen: 2 Dateien, ein Passwort in die .env verschoben.')
    // A copy names its stack and how many files took their moved names along; one created
    // before that names neither.
    const created = { stack: 'shop', source: 'copy', files: '2', values: '1', hidden: '0', left: 'false', paths: 'compose.yaml, config.yml' }
    expect(auditText(entry('stack.created', created), en1.t, en1.te, 'en'))
      .toBe('Stack shop created as a copy: compose.yaml, config.yml; one value in the .env.')
    expect(auditText(entry('stack.created', { ...created, from: 'nas/shop', moved: '1' }), de1.t, de1.te, 'de'))
      .toBe('Stack shop angelegt als Kopie von nas/shop: compose.yaml, config.yml; ein Wert in der .env; die in die .env verschobenen Namen einer Datei mitgenommen.')
  })

  it('shows times inside an entry like the time of the entry, and says when there is no key', () => {
    const de1 = tr('de')
    const muted = entry('agent.muted', { until: '2026-12-14T13:48:00.000Z' })
    expect(auditText(muted, de1.t, de1.te, 'de', { timeZone: 'Europe/Berlin', label: '' })).toBe('Agent stummgeschaltet bis 14.12.2026, 14:48:00.')
    expect(auditText(muted, de1.t, de1.te, 'de', { timeZone: 'UTC', label: 'UTC' })).toBe('Agent stummgeschaltet bis 14.12.2026, 13:48:00 UTC.')
    const en1 = tr('en')
    expect(auditText(entry('agent.revoked', { key_id: '', reason: 'manual' }), en1.t, en1.te, 'en')).toBe('Agent revoked. Key: none, the agent never signed in')
    expect(auditText(entry('agent.revoked', { key_id: 'k1', reason: 'replace' }), en1.t, en1.te, 'en')).toBe('Agent key revoked to replace the agent. Key: k1')
  })

  it('chooses the plural form of the language (ICU)', () => {
    const en1 = tr('en')
    const de1 = tr('de')
    expect(auditText(entry('auth.sessions.revoked', { count: '1', reason: 'credentials_changed' }), en1.t, en1.te, 'en'))
      .toBe('1 session ended, because the sign-in settings changed')
    expect(auditText(entry('audit.cleaned', { count: '1', days: '90' }), de1.t, de1.te, 'de'))
      .toBe('1 Eintrag älter als 90 Tage entfernt')
    expect(auditText(entry('audit.cleaned', { count: '2500', days: '1' }), de1.t, de1.te, 'de'))
      .toBe('2.500 Einträge älter als 1 Tag entfernt')
    expect(auditText(entry('auth.rate_limited', { attempts: '1' }), de1.t, de1.te, 'de'))
      .toBe('Zu viele Anmeldeversuche von vielen Adressen; 1 Versuch abgelehnt')
    expect(en1.t('nav.errors', { count: 3 })).toBe('3 errors in the last 24 hours')
  })

  it('shows parameters as text, never as markup', () => {
    const { t, te } = tr('en')
    expect(auditText(entry('auth.login.succeeded', { ip: '<img src=x onerror=alert(1)>' }), t, te, 'en'))
      .toBe('Signed in from <img src=x onerror=alert(1)>')
  })
})
