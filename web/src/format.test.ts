import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { ApiError } from './api'
import { auditText, errorText, formatUnit, type AuditEntry } from './format'
import de from './locales/de.json'
import en from './locales/en.json'

function tr(locale: 'en' | 'de') {
  const i18n = createI18n({ legacy: false, locale, fallbackLocale: 'en', messages: { en, de } })
  const g = i18n.global
  return { t: (k: string, p?: Record<string, unknown>) => g.t(k, p ?? {}), te: (k: string) => g.te(k) }
}

const entry = (code: string, params: Record<string, string>): AuditEntry => ({
  id: '1', time: '2026-12-12T08:00:00.000Z', level: 'warn', code, params, actor: 'rosdock-user', result: 'rejected',
})

describe('format', () => {
  it('uses the plural forms of the language for units', () => {
    expect(formatUnit(1, 'second', 'en')).toBe('1 second')
    expect(formatUnit(30, 'second', 'en')).toBe('30 seconds')
    expect(formatUnit(1, 'minute', 'de')).toBe('1 Minute')
    expect(formatUnit(15, 'minute', 'de')).toBe('15 Minuten')
  })

  it('translates errors with parameters', () => {
    const { t, te } = tr('en')
    expect(errorText(new ApiError(429, 'auth.rate_limited', { seconds: '1' }), t, te, 'en')).toBe('Too many attempts. Try again in 1 second.')
    expect(errorText(new ApiError(401, 'auth.login.invalid'), t, te, 'en')).toBe('Wrong password or one-time code.')
    expect(errorText(new ApiError(400, 'no.such.code'), t, te, 'en')).toBe('Something went wrong (code no.such.code).')
    expect(errorText(new Error('x'), t, te, 'en')).toBe('Something went wrong (code ui).')
  })

  it('translates audit entries, also the codes inside them', () => {
    const de1 = tr('de')
    expect(auditText(entry('auth.login.failed', { ip: '192.0.2.1', factor: 'totp_reused' }), de1.t, de1.te, 'de'))
      .toBe('Anmeldung von 192.0.2.1 fehlgeschlagen: Einmalcode schon benutzt')
    expect(auditText(entry('auth.locked', { ip: '192.0.2.1', minutes: '15' }), de1.t, de1.te, 'de'))
      .toBe('Adresse 192.0.2.1 für 15 Minuten gesperrt, nach zu vielen Fehlversuchen')
    const en1 = tr('en')
    expect(auditText(entry('auth.sessions.revoked', { count: '1200', reason: 'credentials_changed' }), en1.t, en1.te, 'en'))
      .toBe('Sessions ended, because the sign-in settings changed: 1,200')
    expect(auditText(entry('agent.unknown', {}), en1.t, en1.te, 'en')).toBe('Event agent.unknown')
  })

  it('shows parameters as text, never as markup', () => {
    const { t, te } = tr('en')
    expect(auditText(entry('auth.login.succeeded', { ip: '<img src=x onerror=alert(1)>' }), t, te, 'en'))
      .toBe('Signed in from <img src=x onerror=alert(1)>')
  })
})
