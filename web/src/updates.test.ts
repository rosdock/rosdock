import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { messageCompiler } from './i18n'
import de from './locales/de.json'
import en from './locales/en.json'
import { CHECK_ERRORS, checkErrorText, needsAction, rank, sameList, shortRef, stateLabel, stateLook, STATES, stateText, validRegistry } from './updates'

// D-129: the states and codes of the server have words in every language; the order of the
// states is that of the server (api.stateOrder) and of the old version.

const i18n = createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } })
const t = (k: string, v?: Record<string, unknown>) => i18n.global.t(k, v ?? {})
const te = (k: string) => i18n.global.te(k)

describe('update states', () => {
  it('orders the states by how much they need an action', () => {
    expect(STATES.slice(0, 4)).toEqual(['update', 'moved', 'newer', 'error'])
    expect(rank('update')).toBeLessThan(rank('ok'))
    expect(rank('something-new')).toBe(STATES.length)
  })

  it('counts update, moved (pulled) and newer (upgrade) as needing an action', () => {
    expect(['update', 'moved', 'newer'].every(needsAction)).toBe(true)
    expect(needsAction('ok')).toBe(false)
    expect(needsAction(undefined)).toBe(false)
  })

  it.each(['en', 'de'] as const)('has a label and an explanation for every state in %s', (lang) => {
    i18n.global.locale.value = lang
    for (const s of STATES) {
      expect(te(`updates.states.${s}.label`), s).toBe(true)
      expect(stateText({ state: s }, t, te), s).not.toBe('')
    }
    for (const c of CHECK_ERRORS) {
      expect(te(`updates.checkErrors.${c}`), c).toBe(true)
    }
    i18n.global.locale.value = 'en'
  })

  it('names the higher tag and a base to rebuild', () => {
    expect(stateLabel({ state: 'newer', newer: '1.27' }, t, te)).toBe('Upgrade to 1.27')
    expect(stateLabel({ state: 'newer' }, t, te)).toBe('Upgrade available')
    expect(stateLabel({ state: 'update', base: 'python:3.13' }, t, te)).toBe('Base image newer – rebuild')
    expect(stateLabel({ state: 'update' }, t, te)).toBe('Update available')
    expect(stateLabel({ state: 'future' }, t, te)).toBe('future')
  })

  it('shows an unknown error code', () => {
    expect(checkErrorText('not_found', t, te)).toContain('does not know')
    expect(checkErrorText('new_code', t, te)).toBe('Unknown error (new_code).')
  })

  it('never gives a state colour alone', () => {
    for (const s of [...STATES, 'future']) {
      expect(stateLook(s).icon).toBeTruthy()
    }
    expect(stateLook('update').tone).toBe('warn')
    expect(stateLook('future').tone).toBe('quiet')
  })
})

describe('registries', () => {
  it.each([
    ['ghcr.io', true],
    ['registry.example.com:5000', true],
    ['localhost', false],
    ['localhost:5000', false],
    ['Registry.example.com', false],
    ['registry.example.com:0', false],
    ['registry.example.com:70000', false],
    ['https://ghcr.io', false],
    ['-x.example.com', false],
    ['', false],
  ])('%s is valid: %s', (name, want) => {
    expect(validRegistry(name)).toBe(want)
  })

  it('compares lists in any order', () => {
    expect(sameList(['a.io', 'b.io'], ['b.io', 'a.io'])).toBe(true)
    expect(sameList(['a.io'], ['a.io', 'b.io'])).toBe(false)
  })

  it('leaves out docker.io and library', () => {
    expect(shortRef('docker.io/library/nginx:1')).toBe('nginx:1')
    expect(shortRef('docker.io/linuxserver/sonarr:4')).toBe('linuxserver/sonarr:4')
    expect(shortRef('ghcr.io/x/y:1')).toBe('ghcr.io/x/y:1')
  })
})
