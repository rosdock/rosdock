import { describe, expect, it } from 'vitest'
import { detectLanguage, languageName, languages, messages } from './i18n'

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
