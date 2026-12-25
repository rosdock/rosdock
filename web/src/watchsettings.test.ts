import { describe, expect, it } from 'vitest'
import { formOf, patterns, same, settingsOf } from './watchsettings'

describe('watch settings', () => {
  it('shows the file in the form and back', () => {
    const w = { seconds: 300, warn: ['slow query'], error: ['level=error', 'panic'] }
    const f = formOf(w)
    expect(f).toEqual({ on: true, seconds: '300', warn: 'slow query', error: 'level=error\npanic' })
    expect(settingsOf(f, 1800)).toEqual({ settings: w, error: '' })
  })
  it('keeps the usual time without seconds, and 0 for off', () => {
    expect(formOf({ seconds: null, warn: [], error: [] })).toEqual({ on: true, seconds: '', warn: '', error: '' })
    expect(formOf({ seconds: 0, warn: [], error: [] }).on).toBe(false)
    expect(settingsOf({ on: true, seconds: ' ', warn: '', error: '' }, 1800).settings.seconds).toBeNull()
    expect(settingsOf({ on: false, seconds: '300', warn: 'x', error: '' }, 1800).settings).toEqual({ seconds: 0, warn: ['x'], error: [] })
  })
  it('refuses seconds out of range or not a whole number', () => {
    for (const s of ['0', '1801', '2.5', '-3', 'ten']) {
      expect(settingsOf({ on: true, seconds: s, warn: '', error: '' }, 1800).error).toBe('seconds')
    }
    expect(settingsOf({ on: true, seconds: '1800', warn: '', error: '' }, 1800).error).toBe('')
    // The field gives a number once something is typed.
    expect(settingsOf({ on: true, seconds: 2000 as unknown as string, warn: '', error: '' }, 1800).error).toBe('seconds')
    expect(settingsOf({ on: true, seconds: 300 as unknown as string, warn: '', error: '' }, 1800).settings.seconds).toBe(300)
  })
  it('takes one pattern a line, without empty lines', () => {
    expect(patterns('  a \n\n b\r\n')).toEqual(['a', 'b'])
    expect(same({ seconds: null, warn: ['a'], error: [] }, { seconds: null, warn: ['a'], error: [] })).toBe(true)
    expect(same({ seconds: null, warn: ['a'], error: [] }, { seconds: 120, warn: ['a'], error: [] })).toBe(false)
  })
})
