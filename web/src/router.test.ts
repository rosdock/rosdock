import { describe, expect, it } from 'vitest'
import { safeNext } from './router'

describe('safeNext', () => {
  it('accepts only paths of this site after the login', () => {
    expect(safeNext('/settings')).toBe('/settings')
    expect(safeNext('/audit?level=warn')).toBe('/audit?level=warn')
    for (const bad of ['//evil.example', 'https://evil.example', '/\\evil.example', 'javascript:alert(1)', '', undefined, ['/a'],
      '/\t/evil.example', '/\n/evil.example', '/\r/evil.example', '/a\u0000b']) {
      expect(safeNext(bad)).toBe('/')
    }
  })
})
