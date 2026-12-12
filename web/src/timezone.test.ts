import { describe, expect, it } from 'vitest'
import { formatTime } from './format'
import { offsetZone, resolveZone } from './timezone'

// Prompt 8.1: times in the zone of the browser, the server or the host; the zone beside the
// time when it is not the browser's.
describe('resolveZone', () => {
  const berlin = 'Europe/Berlin'

  it('shows the browser zone without a label', () => {
    expect(resolveZone('browser', 'UTC', { timezone: 'Asia/Tokyo' }, berlin)).toEqual({ timeZone: undefined, label: '' })
  })

  it('shows the server zone with its name, unless the browser has it too', () => {
    expect(resolveZone('server', 'UTC', undefined, berlin)).toEqual({ timeZone: 'UTC', label: 'UTC' })
    expect(resolveZone('server', berlin, undefined, berlin)).toEqual({ timeZone: berlin, label: '' })
    expect(resolveZone('server', 'Not/AZone', undefined, berlin)).toEqual({ timeZone: 'UTC', label: 'UTC' })
    expect(resolveZone('server', 'UTC', undefined, 'Etc/UTC').label).toBe('')
  })

  it('shows a host in its zone from _rosdock.yml, else in its UTC offset', () => {
    expect(resolveZone('host', 'UTC', { timezone: 'America/New_York', offset: '+01:00' }, berlin)).toEqual({
      timeZone: 'America/New_York', label: 'America/New_York',
    })
    const z = resolveZone('host', 'UTC', { offset: '+05:00' }, berlin)
    expect(z.label).toBe('UTC+05:00')
    expect(z.timeZone).toBeDefined()
    expect(resolveZone('host', 'UTC', { offset: '+00:00' }, berlin)).toEqual({ timeZone: 'UTC', label: 'UTC+00:00' })
  })

  it('shows a time without a host in the server zone', () => {
    expect(resolveZone('host', 'Asia/Tokyo', undefined, berlin)).toEqual({ timeZone: 'Asia/Tokyo', label: 'Asia/Tokyo' })
  })
})

describe('offsetZone', () => {
  it('maps offsets to zones Intl knows', () => {
    expect(offsetZone('+00:00')).toBe('UTC')
    expect(offsetZone('-00:00')).toBe('UTC')
    const z = offsetZone('+05:00')
    expect(z === '+05:00' || z === 'Etc/GMT-5').toBe(true)
    expect(offsetZone('Z')).toBeUndefined()
    expect(offsetZone('+5')).toBeUndefined()
  })

  it('gives the hour of the offset', () => {
    const z = offsetZone('-03:00')!
    expect(formatTime('2026-12-12T12:00:00Z', 'en-GB', z)).toContain('09:00:00')
  })
})
