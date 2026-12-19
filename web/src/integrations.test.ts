import { describe, expect, it } from 'vitest'
import { weekdays } from './integrations'

describe('weekdays', () => {
  it('writes the days of Sablier in the language of the page', () => {
    expect(weekdays('Fri, SATURDAY,,sun', 'de')).toBe('Freitag, Samstag, Sonntag')
    expect(weekdays('mon', 'en')).toBe('Monday')
    expect(weekdays('', 'en')).toBe('')
  })
})
