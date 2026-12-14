import { describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { debounce, formatBytes, muted, splitURLs, tone, type Agent } from './agents'

const base: Agent = { name: 'a', reach: 'connected', created: '2026-12-12T00:00:00.000Z', created_by: 'x' }
const now = Date.parse('2026-12-12T12:00:00Z')

describe('tone', () => {
  it('shows the states of 6.23', () => {
    expect(tone({ ...base, reach: 'connected' }, now)).toBe('ok')
    expect(tone({ ...base, reach: 'unreachable' }, now)).toBe('error')
    expect(tone({ ...base, reach: 'delayed' }, now)).toBe('warn')
    expect(tone({ ...base, reach: 'docker_missing' }, now)).toBe('warn')
    expect(tone({ ...base, reach: 'never' }, now)).toBe('muted')
    expect(tone({ ...base, reach: 'revoked' }, now)).toBe('muted')
  })
  it('turns a muted agent grey instead of red, until the mute ends', () => {
    const m = { ...base, reach: 'unreachable' as const, muted: { until: '2026-12-12T13:00:00Z' } }
    expect(muted(m, now)).toBe(true)
    expect(tone(m, now)).toBe('muted')
    expect(tone(m, Date.parse('2026-12-12T13:00:01Z'))).toBe('error')
  })
})

describe('splitURLs', () => {
  it('takes lines and commas', () => {
    expect(splitURLs(' https://a.example.org\nhttps://b.example.org, https://192.168.88.1 \n\n')).toEqual([
      'https://a.example.org', 'https://b.example.org', 'https://192.168.88.1',
    ])
    expect(splitURLs('')).toEqual([])
  })
})

describe('formatBytes', () => {
  it('uses binary steps and the language', () => {
    expect(formatBytes(8 * 1024 ** 3, 'en')).toBe('8 GB')
    expect(formatBytes(1536, 'de')).toBe('1,5 kB')
    expect(formatBytes(12, 'en')).toBe('12 byte')
  })
})

describe('debounce', () => {
  it('calls once after a burst, and no more once its component is gone', () => {
    vi.useFakeTimers()
    try {
      const fn = vi.fn()
      const scope = effectScope()
      const later = scope.run(() => debounce(fn, 400))!
      later()
      later()
      vi.advanceTimersByTime(399)
      expect(fn).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(fn).toHaveBeenCalledTimes(1)
      // A live event just before the page goes away (CI of PR #26)
      later()
      scope.stop()
      vi.advanceTimersByTime(1000)
      expect(fn).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('works outside a component', () => {
    vi.useFakeTimers()
    try {
      const fn = vi.fn()
      const later = debounce(fn, 10)
      later()
      vi.advanceTimersByTime(10)
      expect(fn).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })
})
