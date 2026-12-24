import { describe, expect, it } from 'vitest'
import {
  faultsOf,
  formOf,
  hasFaults,
  inheritedLimit,
  inheritedMinutes,
  parseBytes,
  parseShare,
  settingsOf,
  type ThresholdLevels,
} from './thresholds'

// D-174, step 6b: the form of the thresholds checks like the server and says what a level
// takes from above.
describe('thresholds', () => {
  it('reads shares and sizes like the server', () => {
    expect(parseShare('85')).toBe(85)
    expect(parseShare(' 85,5 ')).toBe(85.5)
    expect(parseShare('1e-300')).toBe(1e-300)
    for (const bad of ['', '0', '100', '-5', 'high', '85 %', 'NaN']) {
      expect(parseShare(bad), bad).toBeNull()
    }
    expect(parseBytes('200GB')).toBe(200e9)
    expect(parseBytes('1.5 TiB')).toBe(1.5 * 2 ** 40)
    expect(parseBytes('1048576TiB')).toBe(2 ** 60)
    for (const bad of ['200', '200 GBs', '1 gb', '0B', '1048577TiB', '200GB\nx']) {
      expect(parseBytes(bad), bad).toBeNull()
    }
  })

  it('takes the nearest level above, an entry without limits as off', () => {
    const levels: ThresholdLevels = {
      global: { threshold_minutes: 10, thresholds: { host_cpu_percent: { warning: '85', error: '95' }, docker_disk_bytes: { warning: '200GB', error: '' } } },
      site: 'home',
      site_level: { threshold_minutes: 0, thresholds: { docker_disk_bytes: { warning: '', error: '' } } },
      agent: { threshold_minutes: 0, thresholds: {} },
    }
    expect(inheritedMinutes(levels, 'agent')).toEqual({ value: 10, from: 'global' })
    expect(inheritedMinutes(levels, 'global')).toEqual({ value: 5, from: 'default' })
    expect(inheritedLimit(levels, 'agent', 'host_cpu_percent')).toEqual({ value: { warning: '85', error: '95' }, from: 'global' })
    expect(inheritedLimit(levels, 'agent', 'docker_disk_bytes')).toEqual({ value: null, from: 'site' })
    expect(inheritedLimit(levels, 'site', 'docker_disk_bytes')).toEqual({ value: { warning: '200GB', error: '' }, from: 'global' })
    expect(inheritedLimit(levels, 'agent', 'docker_disk_growth_per_day_bytes')).toEqual({ value: null, from: 'default' })
  })

  it('turns a level into the form and back', () => {
    const m = { threshold_minutes: 3, thresholds: { host_cpu_percent: { warning: '85', error: '' }, docker_disk_bytes: { warning: '', error: '' } } }
    const f = formOf(m)
    expect(f.minutes).toBe('3')
    expect(f.minutesMode).toBe('own')
    expect(f.rows.map((r) => r.mode)).toEqual(['inherit', 'inherit', 'own', 'off', 'inherit'])
    expect(settingsOf(f)).toEqual(m)
    f.minutesMode = 'inherit'
    expect(settingsOf(f).threshold_minutes).toBe(0)
    // An empty field with minutes of its own is a fault, not the minutes from above.
    f.minutesMode = 'own'
    f.minutes = ' '
    expect(faultsOf(f).minutes).toBe('minutes')
  })

  it('finds the faults the server would refuse', () => {
    const f = formOf({ threshold_minutes: 0, thresholds: {} })
    expect(hasFaults(faultsOf(f))).toBe(false)
    const [, , cpu, disk, growth] = f.rows
    Object.assign(cpu!, { mode: 'own', warning: '90', error: '80' })
    Object.assign(disk!, { mode: 'own', warning: '200', error: '' })
    Object.assign(growth!, { mode: 'own', warning: '', error: '' })
    f.minutesMode = 'own'
    f.minutes = '1441'
    expect(faultsOf(f)).toEqual({
      minutes: 'minutes',
      rows: { host_cpu_percent: { error: 'order' }, docker_disk_bytes: { warning: 'bytes' }, docker_disk_growth_per_day_bytes: { warning: 'empty' } },
    })
    // A level turned off or taken from above has no fault, whatever its fields still hold.
    Object.assign(cpu!, { mode: 'off' })
    Object.assign(disk!, { mode: 'inherit' })
    Object.assign(growth!, { mode: 'own', warning: '20GB' })
    f.minutes = '1440'
    expect(hasFaults(faultsOf(f))).toBe(false)
  })
})
