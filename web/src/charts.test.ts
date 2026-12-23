import { describe, expect, it } from 'vitest'
import {
  HOUR,
  MAX_RANGE,
  alone,
  axisMax,
  axisSplits,
  bounds,
  bucketStates,
  custom,
  formatAxis,
  formatMoment,
  gaps,
  maxOf,
  stepOf,
  formatTick,
  formatValue,
  fromLocalInput,
  hexAlpha,
  niceStep,
  preset,
  segments,
  shift,
  tableRows,
  timeTicks,
  toLocalInput,
  zoneOffset,
  withGaps,
  type StateCounts,
} from './charts'

const t = (key: string, p?: Record<string, unknown>) => (p ? `${key}:${JSON.stringify(p)}` : key)

const counts = (c: Partial<StateCounts>): StateCounts => ({
  running: 0,
  unhealthy: 0,
  restarting: 0,
  paused: 0,
  sleeping: 0,
  stopped: 0,
  failed: 0,
  ...c,
})

describe('withGaps', () => {
  it('puts a gap where a time is missing and never bridges it', () => {
    const r = withGaps([0, 60, 120, 300, 360], [{ key: 'a', label: 'A', values: [1, 2, 3, 4, 5], max: [1, 2, 3, 4, 5] }], 60)
    expect(r.x).toEqual([0, 60, 120, 180, 300, 360])
    expect(r.series[0]?.values).toEqual([1, 2, 3, null, 4, 5])
    expect(r.series[0]?.max).toEqual([1, 2, 3, null, 4, 5])
  })

  it('takes a little jitter as no gap', () => {
    const r = withGaps([0, 61, 125], [{ key: 'a', label: 'A', values: [1, 2, 3] }], 60)
    expect(r.x).toEqual([0, 61, 125])
    expect(r.series[0]?.max).toBeUndefined()
  })
})

describe('alone', () => {
  it('finds values with no neighbour, which a line would not show', () => {
    expect(alone([1, null, 2, null, 3, 4])).toEqual([0, 2])
    expect(alone([null, 1])).toEqual([1])
  })
})

describe('axis', () => {
  it('starts at 0 and ends on a round step', () => {
    expect(axisMax([3.2, 7.9], 'count')).toBe(8)
    expect(axisMax([], 'bytes')).toBe(1)
    expect(axisMax([12], 'percent')).toBe(15)
    expect(axisMax([60], 'percent')).toBe(100)
    expect(axisMax([140], 'percent')).toBe(150)
  })

  it('steps bytes in the binary unit of the largest value', () => {
    const gib = 1024 ** 3
    expect(niceStep(3 * gib, 'bytes')).toBe(gib)
    expect(niceStep(700 * 1024 ** 2, 'bytes')).toBe(200 * 1024 ** 2)
    expect(axisSplits(4 * gib, 'bytes')).toEqual([0, gib, 2 * gib, 3 * gib, 4 * gib])
  })

  it('gives the top its line of the grid when it crosses into the next unit', () => {
    const mib = 1024 ** 2
    const top = axisMax([1023 * mib], 'bytes')
    const splits = axisSplits(top, 'bytes')
    expect(splits.at(-1)).toBe(top)
    expect(top).toBe(1024 * mib)
  })

  it('has no half processes', () => {
    expect(niceStep(3, 'count')).toBe(1)
    expect(axisSplits(3, 'count')).toEqual([0, 1, 2, 3])
  })
})

it('formatAxis writes all steps in the unit of the top', () => {
  const gib = 1024 ** 3
  expect(formatAxis([0, gib / 2, gib, 1.5 * gib], 1.5 * gib, 'bytes', 'en', t)).toEqual(['0 GB', '0.5 GB', '1 GB', '1.5 GB'])
  expect(formatAxis([0, 512], 1023, 'bytesPerSecond', 'en', t)).toEqual(['ui.chart.perSecond:{"value":"0 byte"}', 'ui.chart.perSecond:{"value":"512 byte"}'])
  expect(formatAxis([0, 50], 100, 'percent', 'en', t)).toEqual(['0%', '50%'])
})

describe('formatValue', () => {
  it('writes each unit', () => {
    expect(formatValue(42.4, 'percent', 'de', t)).toBe('42\u00a0%')
    expect(formatValue(1.25, 'percent', 'en', t)).toBe('1.3%')
    expect(formatValue(1536, 'bytes', 'en', t)).toBe('1.5 kB')
    expect(formatValue(2048, 'bytesPerSecond', 'en', t)).toBe('ui.chart.perSecond:{"value":"2 kB"}')
    expect(formatValue(0.255, 'cpus', 'en', t)).toBe('ui.chart.cpus:{"count":0.255,"value":"0.26"}')
    expect(formatValue(12, 'count', 'en', t)).toBe('12')
  })

  it('says when nothing was measured', () => {
    expect(formatValue(null, 'bytes', 'en', t)).toBe('ui.chart.none')
    expect(formatValue(Number.NaN, 'bytes', 'en', t)).toBe('ui.chart.none')
  })
})

describe('bucketStates', () => {
  it('keeps the minute with the most trouble in a column', () => {
    const points = [
      { time: 0, counts: counts({ running: 5 }) },
      { time: 60, counts: counts({ running: 4, unhealthy: 1 }) },
      { time: 120, counts: counts({ running: 5 }) },
      { time: 180, counts: null },
    ]
    const cols = bucketStates(points, 0, 240, 2)
    expect(cols).toHaveLength(2)
    expect(cols[0]?.counts?.unhealthy).toBe(1)
    expect(cols[0]?.time).toBe(60)
    // The later of equals; a minute without states is no value, but counted as missing.
    expect(cols[1]?.time).toBe(120)
    expect(cols.map((c) => c.missing)).toEqual([0, 1])
  })

  it('leaves a column without minutes as a gap', () => {
    const cols = bucketStates([{ time: 10, counts: counts({ running: 1 }) }], 0, 100, 4)
    expect(cols.map((c) => c.counts === null)).toEqual([false, true, true, true])
  })

  it('takes the last moment into the last column', () => {
    const cols = bucketStates([{ time: 100, counts: counts({ stopped: 1 }) }], 0, 100, 4)
    expect(cols[3]?.counts?.stopped).toBe(1)
  })
})

describe('segments', () => {
  it('splits a line at its gaps', () => {
    expect(segments([1, 2, null, 3, null, null, 4, 5])).toEqual([
      { start: 0, values: [1, 2] },
      { start: 3, values: [3] },
      { start: 6, values: [4, 5] },
    ])
  })
})

describe('time range', () => {
  const now = 100 * HOUR
  const oldest = now - 7 * 24 * HOUR

  it('names the presets, which follow the time', () => {
    expect(preset({ span: HOUR })).toBe('1h')
    expect(preset({ span: 24 * HOUR })).toBe('24h')
    expect(preset({ span: HOUR, to: now - HOUR })).toBe('custom')
    expect(preset({ span: 2 * HOUR })).toBe('custom')
    expect(bounds({ span: HOUR }, now)).toEqual({ from: now - HOUR, to: now })
  })

  it('moves by its length within what is kept', () => {
    const earlier = shift({ span: 24 * HOUR }, -1, now, oldest)
    expect(earlier).toEqual({ span: 24 * HOUR, to: now - 24 * HOUR })
    // Back to now it follows the time again.
    expect(shift(earlier, 1, now, oldest)).toEqual({ span: 24 * HOUR })
    expect(shift({ span: 24 * HOUR }, 1, now, oldest)).toEqual({ span: 24 * HOUR })
    // Never before the oldest value kept.
    expect(shift({ span: 7 * 24 * HOUR }, -1, now, oldest)).toEqual({ span: 7 * 24 * HOUR })
    expect(shift({ span: 24 * HOUR, to: oldest + 30 * HOUR }, -1, now, oldest)).toEqual({ span: 24 * HOUR, to: oldest + 24 * HOUR })
  })

  it('takes a free range only within what is kept', () => {
    expect(custom(now - 2 * HOUR, now - HOUR, now, oldest)).toEqual({ span: HOUR, to: now - HOUR })
    expect(custom(oldest - HOUR, now + HOUR, now, oldest)).toEqual({ span: 7 * 24 * HOUR })
    expect(custom(now - HOUR, now - 2 * HOUR, now, oldest)).toBeUndefined()
    // Longer than a year: the last year of it, so that the arrows skip nothing.
    expect(custom(now - 3 * MAX_RANGE, now - HOUR, now, now - 4 * MAX_RANGE)).toEqual({ span: MAX_RANGE, to: now - HOUR })
  })
})

describe('times in a zone', () => {
  it('writes and reads a field in the zone, also across summer time', () => {
    // 2026-03-29 01:30 UTC is 03:30 in Berlin, just after the clocks went forward.
    const sec = Date.UTC(2026, 2, 29, 1, 30) / 1000
    expect(toLocalInput(sec, 'Europe/Berlin')).toBe('2026-03-29T03:30')
    expect(fromLocalInput('2026-03-29T03:30', 'Europe/Berlin')).toBe(sec)
    expect(fromLocalInput('2026-12-23T14:05', 'UTC')).toBe(Date.UTC(2026, 11, 23, 14, 5) / 1000)
    expect(fromLocalInput('', 'UTC')).toBeUndefined()
  })

  it('shows the clock within a day and the date beyond', () => {
    const sec = Date.UTC(2026, 11, 23, 14, 5) / 1000
    expect(formatTick(sec, HOUR, 'de', 'UTC')).toBe('14:05')
    expect(formatTick(Date.UTC(2026, 11, 23) / 1000, 7 * 24 * HOUR, 'de', 'UTC')).toBe('Mi., 23.12.')
  })
})

describe('tableRows', () => {
  it('puts many times together with mean and highest value', () => {
    const x = [0, 60, 120, 180]
    const { rows, joined } = tableRows(x, [{ key: 'a', label: 'A', values: [1, 3, 5, null] }], 2)
    expect(joined).toBe(2)
    expect(rows).toEqual([
      { time: 0, values: [2], max: [3], gap: false },
      { time: 120, values: [5], max: [5], gap: true },
    ])
  })

  it('shows one row for a long gap', () => {
    const { rows } = tableRows([0, 60, 120, 180], [{ key: 'a', label: 'A', values: [1, null, null, 2] }])
    expect(rows.map((r) => r.time)).toEqual([0, 60, 180])
  })
})

it('hexAlpha gives the fill of a colour', () => {
  expect(hexAlpha('#2b99bf', 0.1)).toBe('rgba(43, 153, 191, 0.1)')
  expect(hexAlpha('red', 0.1)).toBe('red')
})

describe('timeTicks', () => {
  it('puts the ticks on round times of the zone', () => {
    const from = Date.UTC(2026, 11, 23, 10, 7) / 1000
    const ticks = timeTicks(from, from + 24 * HOUR, 6, 'Asia/Kolkata')
    expect(ticks).toHaveLength(6)
    // Kolkata is 5:30 ahead: every tick is a full hour there, four hours apart.
    for (const tick of ticks) {
      expect(toLocalInput(tick, 'Asia/Kolkata').endsWith(':00')).toBe(true)
    }
    expect((ticks[1] ?? 0) - (ticks[0] ?? 0)).toBe(4 * HOUR)
  })

  it('keeps midnight across summer time', () => {
    const from = Date.UTC(2026, 2, 26) / 1000
    const ticks = timeTicks(from, from + 7 * 24 * HOUR, 7, 'Europe/Berlin')
    expect(ticks.map((s) => toLocalInput(s, 'Europe/Berlin').slice(11))).toEqual(Array(ticks.length).fill('00:00'))
    expect(zoneOffset(Date.UTC(2026, 6, 1) / 1000, 'Europe/Berlin')).toBe(2 * HOUR)
  })
})

describe('hostile and huge input', () => {
  it('finds the highest of a long array without a spread', () => {
    const many = Array.from({ length: 300_000 }, (_, i) => i % 1000)
    expect(maxOf(many)).toBe(999)
    expect(maxOf([null, Number.NaN, Number.POSITIVE_INFINITY, -3])).toBe(0)
    expect(axisMax(many, 'count')).toBe(1000)
  })

  it('never loops without end on numbers at the edge', () => {
    expect(Number.isFinite(axisMax([1.7e308], 'count'))).toBe(true)
    expect(axisSplits(Number.POSITIVE_INFINITY, 'count')).toEqual([0])
    expect(axisSplits(Number.NaN, 'percent')).toEqual([0])
    expect(axisSplits(1.7e308, 'count').length).toBeLessThanOrEqual(50)
    expect(niceStep(1e-323, 'percent')).toBeGreaterThan(0)
    expect(Number.isFinite(axisMax([1e-323], 'percent'))).toBe(true)
  })

  it('takes a value that is not a number as a gap', () => {
    const r = withGaps([0, 60, 120], [{ key: 'a', label: 'A', values: [1, Number.NaN, Number.POSITIVE_INFINITY], max: [1, 2, Number.NaN] }], 60)
    expect(r.series[0]?.values).toEqual([1, null, null])
    expect(r.series[0]?.max).toEqual([1, 2, null])
  })

  it('shows nothing for a time out of range instead of breaking', () => {
    expect(formatMoment(2 ** 53, 'en')).toBe('')
    expect(formatTick(Number.NaN, HOUR, 'en')).toBe('')
    expect(toLocalInput(Number.NaN, 'UTC')).toBe('')
    expect(timeTicks(0, 2 ** 53, 6, 'UTC')).toEqual([])
    expect(timeTicks(0, HOUR, Number.POSITIVE_INFINITY, 'UTC').length).toBeLessThanOrEqual(100)
    expect(fromLocalInput('999999-01-01T00:00', 'UTC')).toBeUndefined()
  })
})

describe('time axis of long ranges', () => {
  it('puts ticks only on midnight beyond 36 hours, however wide the chart', () => {
    const from = Date.UTC(2026, 11, 16, 9, 35) / 1000
    const ticks = timeTicks(from, from + 7 * 24 * HOUR, 16, 'Europe/Berlin')
    expect(ticks.length).toBe(7)
    expect(ticks.every((t) => toLocalInput(t, 'Europe/Berlin').endsWith('T00:00'))).toBe(true)
  })

  it('names the clock of a tick that is not at midnight', () => {
    const noon = Date.UTC(2026, 11, 23, 12) / 1000
    expect(formatTick(noon, 7 * 24 * HOUR, 'de', 'UTC')).toBe('Mi., 23.12., 12:00')
    expect(formatTick(noon - 12 * HOUR, 7 * 24 * HOUR, 'de', 'UTC')).toBe('Mi., 23.12.')
  })

  it('gives a time once on the day the clocks go forward', () => {
    const from = Date.UTC(2026, 2, 28, 22) / 1000
    const ticks = timeTicks(from, from + 6 * HOUR, 10, 'Europe/Berlin')
    expect(new Set(ticks).size).toBe(ticks.length)
  })
})

describe('gaps in long ranges', () => {
  it('knows the usual step when the page gives none', () => {
    expect(stepOf([0, 60, 120, 600, 660])).toBe(60)
    expect(stepOf([5])).toBe(0)
  })

  it('finds every stretch without values, also one at the start and the end', () => {
    const x = [0, 60, 120, 180, 240, 300]
    const series = [{ key: 'a', label: 'A', values: [null, 1, null, 2, 3, null] }]
    expect(gaps(x, series)).toEqual([
      { from: 0, to: 60 },
      { from: 60, to: 180 },
      { from: 240, to: 300 },
    ])
  })

  it('keeps the first row of a table that starts with a gap', () => {
    const { rows } = tableRows([0, 60, 120, 180], [{ key: 'a', label: 'A', values: [null, null, 1, 2] }])
    expect(rows.map((r) => [r.time, r.gap])).toEqual([
      [0, true],
      [120, false],
      [180, false],
    ])
  })
})

describe('second review', () => {
  it('gives the top of every axis its line of the grid', () => {
    expect(axisMax([10], 'count')).toBe(10)
    expect(axisSplits(10, 'count')).toEqual([0, 5, 10])
    for (const unit of ['count', 'cpus', 'percent', 'bytes', 'bytesPerSecond', 'seconds'] as const) {
      for (const m of [1, 2, 3, 7, 9.5, 10, 11, 99, 1000, 1023 * 1024, 5000, 123_456, 2 ** 30 + 1]) {
        const top = axisMax([m], unit)
        expect(top).toBeGreaterThanOrEqual(m)
        expect(axisSplits(top, unit).at(-1)).toBeCloseTo(top, 6)
      }
    }
  })

  it('finds the usual step among few values with long holes', () => {
    expect(stepOf([0, 60, 3600, 7200])).toBe(60)
  })

  it('shows a gap at the start and at the end of the range', () => {
    const r = withGaps([600, 660, 720], [{ key: 'a', label: 'A', values: [1, 2, 3] }], 60, { from: 0, to: 1200 })
    expect(r.x).toEqual([0, 600, 660, 720, 1200])
    expect(r.series[0]?.values).toEqual([null, 1, 2, 3, null])
    // The newest value may still be on its way: two steps are no gap at the end.
    expect(withGaps([0, 60], [{ key: 'a', label: 'A', values: [1, 2] }], 60, { from: 0, to: 170 }).x).toEqual([0, 60])
    expect(gaps([0, 60], [])).toEqual([])
  })

  it('has ticks only forward and only on clock times that exist, also in steps of minutes', () => {
    const from = Date.UTC(2026, 2, 28, 22) / 1000
    const ticks = timeTicks(from, from + 6 * HOUR, 13, 'Europe/Berlin')
    const shown = ticks.map((t) => toLocalInput(t, 'Europe/Berlin').slice(11))
    expect(ticks.every((t, i) => i === 0 || t > (ticks[i - 1] ?? 0))).toBe(true)
    expect(shown).toContain('03:00')
    expect(shown.some((s) => s.startsWith('02:'))).toBe(false)
  })

  it('keeps the peak of values below 0 in the table', () => {
    expect(tableRows([0, 10], [{ key: 'a', label: 'A', values: [-5, -3] }], 1).rows[0]?.max).toEqual([-3])
  })
})

describe('AI review of the second round', () => {
  it('gives at most as many ticks as asked for', () => {
    // An hour at 5 minutes has 13 round times; asked for 12, it gives 12 at most.
    for (const most of [1, 2, 3, 6, 12]) {
      expect(timeTicks(0, HOUR, most, 'UTC').length).toBeLessThanOrEqual(most)
    }
  })

  it('reads a day or a month that does not exist as no time', () => {
    expect(fromLocalInput('2026-02-31T10:00', 'UTC')).toBeUndefined()
    expect(fromLocalInput('2026-13-01T00:00', 'UTC')).toBeUndefined()
    expect(fromLocalInput('2026-12-23T24:00', 'UTC')).toBeUndefined()
    expect(fromLocalInput('2026-12-23T10:60', 'Europe/Berlin')).toBeUndefined()
    expect(fromLocalInput('2028-02-29T10:00', 'UTC')).toBe(Date.UTC(2028, 1, 29, 10) / 1000)
  })
})

describe('axes of step 5', () => {
  it('steps bytes below a kilobyte in whole bytes', () => {
    expect(axisSplits(axisMax([0], 'bytesPerSecond'), 'bytesPerSecond')).toEqual([0, 1])
    expect(axisSplits(axisMax([3], 'bytes'), 'bytes')).toEqual([0, 1, 2, 3])
    expect(niceStep(700, 'bytes')).toBe(200)
    // From a kilobyte on, halves of the unit stay: 0.5 KB is 512 bytes.
    expect(niceStep(2048, 'bytes')).toBe(512)
  })

  it('writes times below a second with two figures', () => {
    const t = (k: string, p?: Record<string, unknown>) => `${k}${p ? JSON.stringify(p) : ''}`
    expect(formatValue(0.053, 'seconds', 'en', t)).toBe('0.053 sec')
    expect(formatValue(0, 'seconds', 'en', t)).toBe('0 sec')
    expect(formatValue(2.25, 'seconds', 'en', t)).toBe('2.3 sec')
  })
})

