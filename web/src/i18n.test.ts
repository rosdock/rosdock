import { describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { detectLanguage, languageName, languages, messageCompiler, messages } from './i18n'

describe('detectLanguage', () => {
  it('prefers the stored choice, then the browser, then the server default', () => {
    expect(languages).toEqual(['de', 'en'])
    expect(detectLanguage('de', ['en-US'], 'en')).toBe('de')
    expect(detectLanguage(null, ['fr-FR', 'de-AT', 'en'], 'en')).toBe('de')
    expect(detectLanguage(null, ['fr', 'it'], 'de')).toBe('de')
    expect(detectLanguage('xx', ['fr'], 'yy')).toBe('en')
    expect(detectLanguage(null, [], '')).toBe('en')
  })

  it('names each language in itself', () => {
    expect(languageName('de')).toBe('Deutsch')
    expect(languageName('en')).toBe('English')
  })

  it('loads every locale file', () => {
    expect(Object.keys(messages).sort()).toEqual(['de', 'en'])
  })
})

describe('messageCompiler', () => {
  const t = (msg: string, values: Record<string, unknown> = {}, locale = 'en') =>
    createI18n({ legacy: false, messageCompiler, locale, messages: { [locale]: { m: msg } } }).global.t('m', values)

  it('reads ICU MessageFormat with the plural rules of the language', () => {
    const msg = '{n, plural, one {# host} other {# hosts}}'
    expect(t(msg, { n: 1 })).toBe('1 host')
    expect(t(msg, { n: 1000 })).toBe('1,000 hosts')
    expect(t('{n, plural, one {# Host} other {# Hosts}}', { n: 1000 }, 'de')).toBe('1.000 Hosts')
    expect(t('{n, plural, =0 {none} other {#}}', { n: 0 })).toBe('none')
  })

  it('keeps tags and values as text', () => {
    expect(t('<b>{x}</b>', { x: '<i>' })).toBe('<b><i></b>')
  })

  it('shows the key instead of failing on a broken message or a missing value', () => {
    const err = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    expect(t('{n, plural, one {x}}')).toBe('m')
    expect(t('{x}')).toBe('m')
    expect(err).toHaveBeenCalledTimes(2)
    err.mockRestore()
  })
})
