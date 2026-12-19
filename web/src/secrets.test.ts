import { expect, it } from 'vitest'
import { canEncrypt, checkPublicKey, FILE_STATES, isPrivateKey, shortID } from './secrets'
import en from './locales/en.json'

it('tells a private key, an old one and a damaged one apart', () => {
  const good = `age1pq1${'q'.repeat(1952)}`
  expect(checkPublicKey(`  ${good}\n`)).toBe('')
  // A private key pasted by mistake never leaves the browser.
  expect(checkPublicKey('AGE-SECRET-KEY-PQ-1EXAMPLE')).toBe('private')
  expect(checkPublicKey(`${good}\nage-secret-key-1example`)).toBe('private')
  expect(checkPublicKey(`age1${'q'.repeat(58)}`)).toBe('classic')
  expect(checkPublicKey('ssh-ed25519 AAAA')).toBe('classic')
  expect(checkPublicKey(good.slice(0, 900))).toBe('invalid')
  expect(checkPublicKey(`${good} ${good}`)).toBe('invalid')
})

it('shortens an id and knows which files it can encrypt', () => {
  expect(shortID('0123456789abcdef0123')).toBe('0123 4567 89ab cdef')
  expect(shortID('')).toBe('')
  expect(FILE_STATES.filter((state) => canEncrypt({ path: 'x/.env', state }))).toEqual(['plain', 'partly', 'outdated'])
  expect(Object.keys(en.encryption.files.states).sort()).toEqual([...FILE_STATES].sort())
})

it('sees a private key typed as a name', () => {
  expect(isPrivateKey('Laptop')).toBe(false)
  expect(isPrivateKey('my age-secret-key-pq-1ABC')).toBe(true)
})
