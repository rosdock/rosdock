import { describe, expect, it } from 'vitest'
import { segments, type History } from './history'

const day = (h: number) => new Date(Date.UTC(2026, 11, 12, h)).toISOString()
const ms = (h: number) => Date.UTC(2026, 11, 12, h)
const hist = (over: Partial<History>): History => ({ from: day(0), to: day(10), entries: [], unknown: [], ...over })

// D-78: segments of the time bar.
describe('segments', () => {
  it('without entries shows the current state over the whole window', () => {
    expect(segments(hist({}), true)).toEqual([{ kind: 'running', from: ms(0), to: ms(10) }])
    expect(segments(hist({}), false)).toEqual([{ kind: 'stopped', from: ms(0), to: ms(10) }])
  })

  it('follows starts and stops; before the first entry the opposite of it', () => {
    const h = hist({
      entries: [
        { kind: 'stop', time: day(2), exit_code: 1, container_id: 'a' },
        { kind: 'start', time: day(3), container_id: 'a' },
        { kind: 'gone', time: day(8), container_id: 'a' },
      ],
    })
    expect(segments(h, false)).toEqual([
      { kind: 'running', from: ms(0), to: ms(2) },
      { kind: 'stopped', from: ms(2), to: ms(3) },
      { kind: 'running', from: ms(3), to: ms(8) },
      { kind: 'stopped', from: ms(8), to: ms(10) },
    ])
  })

  it('shows the times the host was not reachable as unknown, also an open one', () => {
    const h = hist({
      entries: [{ kind: 'start', time: day(1), container_id: 'a' }],
      unknown: [{ from: day(4), to: day(5) }, { from: day(9) }],
    })
    expect(segments(h, true)).toEqual([
      { kind: 'stopped', from: ms(0), to: ms(1) },
      { kind: 'running', from: ms(1), to: ms(4) },
      { kind: 'unknown', from: ms(4), to: ms(5) },
      { kind: 'running', from: ms(5), to: ms(9) },
      { kind: 'unknown', from: ms(9), to: ms(10) },
    ])
  })

  // D-174: the changes of health of a running container.
  it('shows when a running container was unhealthy', () => {
    const h = hist({
      entries: [
        { kind: 'unhealthy', time: day(2), container_id: 'a' },
        { kind: 'healthy', time: day(4), container_id: 'a' },
        { kind: 'unhealthy', time: day(6), container_id: 'a' },
        { kind: 'stop', time: day(7), exit_code: 1, container_id: 'a' },
        { kind: 'start', time: day(8), container_id: 'a' },
      ],
    })
    expect(segments(h, true)).toEqual([
      { kind: 'running', from: ms(0), to: ms(2) },
      { kind: 'unhealthy', from: ms(2), to: ms(4) },
      { kind: 'running', from: ms(4), to: ms(6) },
      { kind: 'unhealthy', from: ms(6), to: ms(7) },
      { kind: 'stopped', from: ms(7), to: ms(8) },
      { kind: 'running', from: ms(8), to: ms(10) },
    ])
  })

  it('takes healthy again as the first entry to mean unhealthy before', () => {
    const h = hist({ entries: [{ kind: 'healthy', time: day(3), container_id: 'a' }] })
    expect(segments(h, true)).toEqual([
      { kind: 'unhealthy', from: ms(0), to: ms(3) },
      { kind: 'running', from: ms(3), to: ms(10) },
    ])
  })

  it('cuts gaps that start before the window', () => {
    const h = hist({ unknown: [{ from: new Date(Date.UTC(2026, 11, 11)).toISOString(), to: day(2) }] })
    expect(segments(h, true)).toEqual([
      { kind: 'unknown', from: ms(0), to: ms(2) },
      { kind: 'running', from: ms(2), to: ms(10) },
    ])
  })
})
