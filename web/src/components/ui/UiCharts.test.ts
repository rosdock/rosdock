import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, type App } from 'vue'
import type uPlot from 'uplot'
import { i18n } from '../../i18n'
import { HOUR, type StateCounts, type TimeRange } from '../../charts'
import UiRangePicker from './UiRangePicker.vue'
import UiSparkline from './UiSparkline.vue'
import UiStateChart from './UiStateChart.vue'
import UiTimeChart from './UiTimeChart.vue'

// The charts of D-174. happy-dom has no canvas: uPlot is replaced by a stand-in that keeps what
// the chart gives it and plays the cursor as uPlot does.

const plots = vi.hoisted(() => [] as FakePlot[])

interface FakePlot {
  opts: uPlot.Options
  data: uPlot.AlignedData
  destroyed: boolean
  setCursor(o: { left: number; top: number }): void
  setSelect(s: { left: number; top: number; width: number; height: number }, fire?: boolean): void
  select: { left: number; top: number; width: number; height: number }
}

vi.mock('uplot', () => {
  class Plot {
    static pxRatio = 1
    static tzDate = (d: Date) => d
    opts: uPlot.Options
    data: uPlot.AlignedData
    destroyed = false
    cursor: { idx: number | null; left: number } = { idx: null, left: -10 }
    select = { left: 0, top: 0, width: 0, height: 0 }
    bbox = { left: 40, top: 0, width: 500, height: 200 }
    constructor(opts: uPlot.Options, data: uPlot.AlignedData) {
      this.opts = opts
      this.data = data
      plots.push(this)
    }
    // One CSS pixel per second from the first time: enough to find the points again.
    valToPos(v: number) {
      return v - (this.data[0][0] ?? 0)
    }
    posToVal(p: number) {
      return p + (this.data[0][0] ?? 0)
    }
    setCursor(o: { left: number }) {
      const x = this.data[0]
      const idx = o.left < 0 ? null : x.findIndex((t) => this.valToPos(t) === o.left)
      this.cursor = { idx: idx === -1 ? null : idx, left: o.left }
      this.opts.hooks?.setCursor?.forEach((f) => f?.(this as unknown as uPlot))
    }
    setSelect(s: { left: number; top: number; width: number; height: number }, fire = true) {
      this.select = s
      if (fire) {
        this.opts.hooks?.setSelect?.forEach((f) => f?.(this as unknown as uPlot))
      }
    }
    setSize() {}
    setData(data: uPlot.AlignedData) {
      this.data = data
    }
    destroy() {
      this.destroyed = true
    }
  }
  return { default: Plot }
})

let app: App | undefined

async function mount(render: () => ReturnType<typeof h>): Promise<HTMLElement> {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp(defineComponent({ render }))
  app.use(i18n)
  i18n.global.locale.value = 'en'
  app.mount(root)
  await nextTick()
  await nextTick()
  return root
}

/** switchOf is the button in the head of a chart that shows its values as a table. */
function switchOf(root: HTMLElement): HTMLButtonElement {
  const b = [...root.querySelectorAll('button[aria-pressed]')].find((e) => e.getAttribute('aria-label') === 'Values as a table' || e.textContent?.includes('Values as a table'))
  expect(b, 'the switch to the table').toBeTruthy()
  return b as HTMLButtonElement
}
async function showTable(root: HTMLElement) {
  switchOf(root).click()
  await nextTick()
}

afterEach(() => {
  app?.unmount()
  app = undefined
  document.body.replaceChildren()
  plots.length = 0
})

const last = () => plots[plots.length - 1] as FakePlot
const T0 = Date.UTC(2026, 11, 23, 12) / 1000

describe('UiTimeChart', () => {
  const x = [T0, T0 + 60, T0 + 120, T0 + 300]

  it('never bridges a gap and shows a value alone as a point', async () => {
    await mount(() => h(UiTimeChart, { x, series: [{ key: 'cpu', label: 'CPU', values: [10, 20, 30, 40] }], unit: 'percent', from: T0, to: T0 + 360, step: 60, label: 'CPU by containers' }))
    const p = last()
    expect(p.data[0]).toEqual([T0, T0 + 60, T0 + 120, T0 + 180, T0 + 300])
    expect(p.data[1]).toEqual([10, 20, 30, null, 40])
    const s = p.opts.series[1] as uPlot.Series
    expect(s.spanGaps).toBe(false)
    expect(s.width).toBe(2)
    // One series alone: a light area below it.
    expect(s.fill).toMatch(/^rgba\(.*0\.1\)$/)
    const filter = s.points?.filter as () => number[] | null
    expect(filter()).toEqual([4])
    const range = p.opts.scales?.y?.range as () => [number, number]
    expect(range()).toEqual([0, 40])
    const xr = p.opts.scales?.x?.range as () => [number, number]
    expect(xr()).toEqual([T0, T0 + 360])
  })

  it('names series and limits in a legend, the band of the peaks, and the limit on the axis', async () => {
    const root = await mount(() =>
      h(UiTimeChart, {
        x,
        series: [
          { key: 'rx', label: 'Received', values: [1, 2, 3, 4], max: [2, 3, 4, 5] },
          { key: 'tx', label: 'Sent', values: [1, 1, 1, 1] },
        ],
        limits: [{ key: 'limit', label: 'Limit', value: 9 }],
        unit: 'bytes',
        from: T0,
        to: T0 + 360,
        label: 'Network',
      }),
    )
    const items = [...root.querySelectorAll('.ui-legend-item')].map((e) => e.textContent?.trim())
    // The times jump from 120 to 300: a gap, named too.
    expect(items).toEqual(['Received', 'Sent', 'Limit', 'not measured'])
    expect(root.querySelector('.ui-legend-item .chart-key-2')).not.toBeNull()
    const p = last()
    // Mean, its peaks, the second series: three series after the times, a band between the first two.
    expect(p.data).toHaveLength(4)
    expect(p.opts.bands).toEqual([{ series: [2, 1], fill: expect.stringMatching(/^rgba/) }])
    expect((p.opts.series[1] as uPlot.Series).fill).toBeUndefined()
    const range = p.opts.scales?.y?.range as () => [number, number]
    expect(range()[1]).toBeGreaterThanOrEqual(9)
  })

  it('shows every value of a time for the arrow keys, and says it to screen readers', async () => {
    const root = await mount(() =>
      h(UiTimeChart, {
        x,
        series: [{ key: 'mem', label: 'Memory', values: [1024, 2048, null, 4096], max: [2048, 2048, null, 8192] }],
        unit: 'bytes',
        from: T0,
        to: T0 + 360,
        label: 'Memory by containers',
      }),
    )
    const plot = root.querySelector('.ui-time-chart-plot') as HTMLElement
    expect(plot.getAttribute('tabindex')).toBe('0')
    expect(plot.getAttribute('aria-label')).toBe('Memory by containers')
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    await nextTick()
    const tip = root.querySelector('.ui-chart-tip')
    expect(tip?.textContent).toContain('Memory')
    expect(tip?.textContent).toContain('1 kB on average, up to 2 kB')
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    await nextTick()
    expect(root.querySelector('.ui-chart-tip')?.textContent).toContain('not measured')
    expect(root.querySelector('[aria-live]')?.textContent).toContain('Memory: not measured')
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(root.querySelector('.ui-chart-tip')).toBeNull()
  })

  it('switches to the values as a table in the head, built only when shown', async () => {
    const root = await mount(() => h(UiTimeChart, { x, series: [{ key: 'cpu', label: 'CPU', values: [10, 20, 30, 40] }], unit: 'percent', from: T0, to: T0 + 360, label: 'CPU' }))
    const button = switchOf(root)
    expect(button.getAttribute('aria-pressed')).toBe('false')
    expect(root.querySelector('table')).toBeNull()
    await showTable(root)
    expect(button.getAttribute('aria-pressed')).toBe('true')
    expect((root.querySelector('.ui-time-chart-plot') as HTMLElement).style.display).toBe('none')
    const cells = [...root.querySelectorAll('tbody tr')].map((r) => r.children[1]?.textContent?.trim())
    expect(cells).toEqual(['10%', '20%', '30%', 'not measured', '40%'])
    // Back to the chart.
    button.click()
    await nextTick()
    expect(root.querySelector('table')).toBeNull()
    expect((root.querySelector('.ui-time-chart-plot') as HTMLElement).style.display).toBe('')
  })

  it('says when there is nothing to show', async () => {
    const root = await mount(() => h(UiTimeChart, { x: [], series: [{ key: 'cpu', label: 'CPU', values: [] }], unit: 'percent', from: T0, to: T0 + HOUR, label: 'CPU' }))
    expect(root.querySelector('.ui-time-chart-empty')?.textContent?.trim()).toBe('There are no values in this time range.')
    expect(root.querySelector('button[aria-pressed]')).toBeNull()
  })

  it('takes a range chosen with the mouse and a swipe on the phone', async () => {
    const select = vi.fn()
    const shift = vi.fn()
    const root = await mount(() => h(UiTimeChart, { x, series: [{ key: 'cpu', label: 'CPU', values: [1, 2, 3, 4] }], unit: 'percent', from: T0, to: T0 + 360, label: 'CPU', onSelect: select, onShift: shift }))
    const p = last()
    p.setSelect({ left: 60, top: 0, width: 120, height: 200 })
    expect(select).toHaveBeenCalledWith({ from: T0 + 60, to: T0 + 180 })
    expect(p.select.width).toBe(0)
    // A small drag is a click, no range; less than a minute is no range either.
    p.setSelect({ left: 60, top: 0, width: 3, height: 200 })
    p.setSelect({ left: 60, top: 0, width: 30, height: 200 })
    expect(select).toHaveBeenCalledTimes(1)
    const plot = root.querySelector('.ui-time-chart-plot') as HTMLElement
    const touch = (type: string, clientX: number) => {
      const e = new Event(type, { bubbles: true }) as TouchEvent
      const list = [{ clientX, clientY: 100 }]
      Object.defineProperty(e, 'touches', { value: type === 'touchstart' ? list : [] })
      Object.defineProperty(e, 'changedTouches', { value: list })
      plot.dispatchEvent(e)
    }
    touch('touchstart', 300)
    touch('touchend', 100)
    expect(shift).toHaveBeenLastCalledWith(1)
    touch('touchstart', 100)
    touch('touchend', 300)
    expect(shift).toHaveBeenLastCalledWith(-1)
  })

  it('marks a host down at the end of the range and puts the ticks of a week on midnight', async () => {
    const day = Date.UTC(2026, 11, 16) / 1000
    const times = Array.from({ length: 6 * 24 }, (_, i) => day + i * 3600)
    const root = await mount(() => h(UiTimeChart, { x: times, series: [{ key: 'cpu', label: 'CPU', values: times.map(() => 5) }], unit: 'percent', from: day, to: day + 7 * 86400, step: 3600, label: 'CPU' }))
    expect([...root.querySelectorAll('.ui-legend-item')].map((e) => e.textContent?.trim())).toEqual(['not measured'])
    const p = last()
    expect(p.data[0].at(-1)).toBe(day + 7 * 86400)
    const splits = p.opts.axes?.[0]?.splits as (u: unknown) => number[]
    const ticks = splits({ bbox: { width: 1400 } })
    expect(ticks.length).toBeGreaterThan(2)
    expect(ticks.every((t) => (t - day) % 86400 === 0)).toBe(true)
  })

  it('names gaps in the legend and the table, and keys columns by position', async () => {
    const root = await mount(() =>
      h(UiTimeChart, {
        x: [T0, T0 + 60, T0 + 300, T0 + 360],
        series: [{ key: 'time', label: 'Odd name', values: [1, 2, 3, 4] }],
        unit: 'count',
        from: T0,
        to: T0 + 360,
        label: 'Processes',
      }),
    )
    // No step given: the usual one, 60 s, finds the gap.
    expect(last().data[1]).toEqual([1, 2, null, 3, 4])
    expect([...root.querySelectorAll('.ui-legend-item')].map((e) => e.textContent?.trim())).toEqual(['not measured'])
    await showTable(root)
    const first = [...root.querySelectorAll('tbody tr')].map((r) => [...r.children].map((c) => c.textContent?.trim()))
    expect(first[0]?.[0]).not.toBe('1')
    expect(first.map((r) => r.at(-1))).toEqual(['–', '–', 'gap', '–', '–'])
  })

  it('moves a twentieth of the values with Page Down, and speaks only for the keys', async () => {
    const many = Array.from({ length: 100 }, (_, i) => T0 + i * 60)
    const root = await mount(() => h(UiTimeChart, { x: many, series: [{ key: 'cpu', label: 'CPU', values: many.map((_, i) => i) }], unit: 'count', from: T0, to: T0 + 6000, label: 'CPU' }))
    const plot = root.querySelector('.ui-time-chart-plot') as HTMLElement
    const p = last()
    p.setCursor({ left: 0, top: 10 })
    await nextTick()
    expect(root.querySelector('.ui-chart-tip')).not.toBeNull()
    expect(root.querySelector('[aria-live]')?.textContent?.trim()).toBe('')
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'PageDown', bubbles: true }))
    await nextTick()
    expect(root.querySelector('.ui-chart-tip-value')?.textContent?.trim()).toBe('5')
    expect(root.querySelector('[aria-live]')?.textContent).toContain('CPU: 5')
  })

  it('keeps the chart for a new array around the same values', async () => {
    const values = [1, 2, 3, 4]
    const tick = ref(0)
    await mount(() => h('div', [String(tick.value), h(UiTimeChart, { x, series: [{ key: 'cpu', label: 'CPU', values }], unit: 'percent', from: T0, to: T0 + 360, label: 'CPU' })]))
    const count = plots.length
    tick.value++
    await nextTick()
    await nextTick()
    expect(plots.length).toBe(count)
  })

  it('gives new values to the same chart, builds anew for a new kind, and lets go of uPlot when it leaves', async () => {
    const values = ref([1, 2, 3, 4])
    const name = ref('CPU')
    await mount(() => h(UiTimeChart, { x, series: [{ key: 'cpu', label: name.value, values: values.value }], unit: 'percent', from: T0, to: T0 + 360, label: 'CPU' }))
    const first = last()
    values.value = [5, 6, 7, 8]
    await nextTick()
    await nextTick()
    // The same chart, the cursor stays.
    expect(first.destroyed).toBe(false)
    expect(plots).toHaveLength(1)
    expect(first.data[1]).toEqual([5, 6, 7, null, 8])
    name.value = 'Memory'
    await nextTick()
    await nextTick()
    expect(first.destroyed).toBe(true)
    expect((last().opts.series[1] as uPlot.Series).label).toBe('Memory')
    app?.unmount()
    app = undefined
    expect(last().destroyed).toBe(true)
  })
})

const counts = (c: Partial<StateCounts>): StateCounts => ({ running: 0, unhealthy: 0, restarting: 0, paused: 0, sleeping: 0, stopped: 0, failed: 0, ...c })

describe('UiStateChart', () => {
  const points = [
    { time: T0, counts: counts({ running: 3, stopped: 1 }) },
    { time: T0 + 60, counts: counts({ running: 2, unhealthy: 1, stopped: 1 }) },
    { time: T0 + 120, counts: null },
  ]

  it('stacks the states that are not zero, in their colours, and leaves a gap empty', async () => {
    const root = await mount(() => h(UiStateChart, { points, from: T0, to: T0 + 180, label: 'States of the containers' }))
    const legend = [...root.querySelectorAll('.ui-legend-item')].map((e) => e.textContent?.trim())
    expect(legend).toEqual(['running', 'running, but unhealthy', 'restarting', 'paused', 'sleeping (Sablier)', 'stopped', 'exited with an error', 'not measured'])
    const groups = [...root.querySelectorAll('svg > g:not([class])')]
    expect(groups.map((g) => [...g.querySelectorAll('path')].map((p) => p.getAttribute('class')))).toEqual([
      ['chart-state-running', 'chart-state-stopped'],
      ['chart-state-running', 'chart-state-unhealthy', 'chart-state-stopped'],
      [],
    ])
    // Three minutes in three columns: no note on which minute a column shows. The gap is marked.
    expect(root.querySelector('.ui-state-chart-note')).toBeNull()
    expect(groups.map((g) => g.querySelector('.ui-state-chart-gap') !== null)).toEqual([false, false, true])
  })

  it('gives the numbers of a column for the arrow keys', async () => {
    const root = await mount(() => h(UiStateChart, { points, from: T0, to: T0 + 180, label: 'States' }))
    const plot = root.querySelector('.ui-state-chart-plot') as HTMLElement
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    await nextTick()
    const rows = [...root.querySelectorAll('.ui-chart-tip-row')].map((r) => [...r.children].map((c) => c.textContent?.trim()).filter(Boolean).join(' '))
    expect(rows).toEqual(['running 2', 'running, but unhealthy 1', 'stopped 1'])
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }))
    await nextTick()
    expect(root.querySelector('.ui-chart-tip')?.textContent).toContain('1 minute not measured')
  })

  it('drops the cursor when the columns become fewer, and draws no ticks for a range of no length', async () => {
    const to = ref(T0 + 180)
    const root = await mount(() => h(UiStateChart, { points, from: T0, to: to.value, label: 'States' }))
    const plot = root.querySelector('.ui-state-chart-plot') as HTMLElement
    plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }))
    await nextTick()
    expect(root.querySelector('.ui-chart-tip')).not.toBeNull()
    // Two minutes leave two columns: the cursor on the third goes away instead of an empty tooltip.
    to.value = T0 + 120
    await nextTick()
    await nextTick()
    expect(root.querySelector('.ui-chart-tip')).toBeNull()
    to.value = T0
    await nextTick()
    expect([...root.querySelectorAll('text')].some((t) => t.textContent === 'NaN' || t.getAttribute('x') === 'NaN')).toBe(false)
  })

  it('marks a gap shorter than a column, which the column itself would hide', async () => {
    const minutes = Array.from({ length: 60 }, (_, i) => ({ time: T0 + i * 60, counts: i >= 20 && i < 25 ? null : counts({ running: 2 }) }))
    const root = await mount(() => h(UiStateChart, { points: minutes, from: T0, to: T0 + 3600, label: 'States', height: 160 }))
    // At 600 px there is room for all 60 minutes: five columns are empty and marked.
    const marked = [...root.querySelectorAll('svg > g:not([class])')].filter((g) => g.querySelector('.ui-state-chart-gap'))
    expect(marked).toHaveLength(5)
    // In a range of a day, those five minutes lie in one column with values: marked all the same.
    app?.unmount()
    const day = await mount(() => h(UiStateChart, { points: minutes, from: T0, to: T0 + 24 * HOUR, label: 'States' }))
    const cols = [...day.querySelectorAll('svg > g:not([class])')]
    const withGap = cols.filter((g) => g.querySelector('.ui-state-chart-gap'))
    expect(withGap).toHaveLength(1)
    expect(withGap[0]?.querySelector('path')).not.toBeNull()
  })

  it('has a row for a gap at the start of the table', async () => {
    const root = await mount(() => h(UiStateChart, { points: [{ time: T0, counts: null }, { time: T0 + 60, counts: null }, { time: T0 + 120, counts: counts({ running: 1 }) }], from: T0, to: T0 + 180, label: 'States' }))
    await showTable(root)
    const last = [...root.querySelectorAll('tbody tr')].map((r) => r.lastElementChild?.textContent?.trim())
    expect(last).toEqual(['1 minute not measured', '–'])
  })

  it('says which minute a column shows when it holds many', async () => {
    const root = await mount(() => h(UiStateChart, { points, from: T0, to: T0 + 7 * 24 * HOUR, label: 'States' }))
    expect(root.querySelector('.ui-state-chart-note')).not.toBeNull()
  })
})

describe('UiSparkline', () => {
  it('breaks the line at gaps and marks the newest value', async () => {
    const root = await mount(() => h(UiSparkline, { values: [1, 2, null, 3, 4, null, 5], label: 'CPU over the last 24 hours' }))
    const svg = root.querySelector('svg') as SVGElement
    expect(svg.getAttribute('role')).toBe('img')
    expect(svg.getAttribute('aria-label')).toBe('CPU over the last 24 hours')
    expect(svg.querySelectorAll('polyline')).toHaveLength(2)
    // The 5 alone: a point, and the dot of the newest value on it.
    expect(svg.querySelectorAll('.ui-sparkline-point')).toHaveLength(1)
    expect(svg.querySelector('.ui-sparkline-end')).not.toBeNull()
  })

  it('has no dot when the newest time has no value, and starts at 0', async () => {
    const root = await mount(() => h(UiSparkline, { values: [50, 50, null], label: 'Memory', max: 100 }))
    expect(root.querySelector('.ui-sparkline-end')).toBeNull()
    const y = root.querySelector('polyline')?.getAttribute('points')?.split(' ')[0]?.split(',')[1]
    // Half of the scale up to 100: the middle of the 24 px.
    expect(Number(y)).toBe(12)
  })

  it('fills below each piece of the line down to 0 with area, and not without', async () => {
    const plain = await mount(() => h(UiSparkline, { values: [1, 2], label: 'CPU' }))
    expect(plain.querySelector('polygon')).toBeNull()
    app?.unmount()
    const root = await mount(() => h(UiSparkline, { values: [50, 50, null, 7, null, 20, 30], label: 'CPU', max: 100, height: 36, area: true }))
    const areas = [...root.querySelectorAll('polygon.ui-sparkline-area')]
    // Two pieces of more than one value; the 7 alone stays a point.
    expect(areas).toHaveLength(2)
    const corners = areas[0]?.getAttribute('points')?.split(' ') ?? []
    // The line (two values), then down to the axis at 36 - 4 and back.
    expect(corners).toHaveLength(4)
    expect(corners[2]?.split(',')[1]).toBe('32.0')
    expect(corners[3]?.split(',')[1]).toBe('32.0')
    expect(corners[3]?.split(',')[0]).toBe(corners[0]?.split(',')[0])
  })
})

describe('UiRangePicker', () => {
  async function picker(start: TimeRange) {
    const range = ref<TimeRange>(start)
    const oldest = Math.floor(Date.now() / 1000) - 7 * 24 * HOUR
    const root = await mount(() => h(UiRangePicker, { modelValue: range.value, 'onUpdate:modelValue': (v: TimeRange) => (range.value = v), oldest }))
    return { root, range, buttons: () => [...root.querySelectorAll('button')] }
  }

  it('marks the preset that shows and changes to another', async () => {
    const { range, buttons } = await picker({ span: HOUR })
    const pressed = () => buttons().filter((b) => b.getAttribute('aria-pressed') === 'true').map((b) => b.textContent?.trim())
    expect(pressed()).toEqual(['1 hour'])
    buttons()
      .find((b) => b.textContent?.trim() === '24 hours')
      ?.click()
    await nextTick()
    expect(range.value).toEqual({ span: 24 * HOUR })
    expect(pressed()).toEqual(['24 hours'])
  })

  it('moves earlier and back to now, not later than now', async () => {
    const { range, buttons } = await picker({ span: HOUR })
    const by = (label: string) => buttons().find((b) => b.getAttribute('aria-label') === label) as HTMLButtonElement
    expect(by('Later').disabled).toBe(true)
    by('Earlier').click()
    await nextTick()
    expect(range.value.to).toBeDefined()
    expect(by('Later').disabled).toBe(false)
    by('Later').click()
    await nextTick()
    expect(range.value).toEqual({ span: HOUR })
  })

  it('tells screen readers the new range after a choice, not while it follows the time', async () => {
    const { root, buttons } = await picker({ span: HOUR })
    const live = root.querySelector('[aria-live]') as HTMLElement
    expect(live.textContent?.trim()).toBe('')
    buttons()
      .find((b) => b.getAttribute('aria-label') === 'Earlier')
      ?.click()
    await nextTick()
    await nextTick()
    expect(live.textContent).toContain(' to ')
  })

  it('takes a free range in the zone and refuses one before what is kept', async () => {
    const { root, range, buttons } = await picker({ span: HOUR })
    buttons()
      .find((b) => b.textContent?.trim() === 'Custom')
      ?.click()
    await nextTick()
    const [from, to] = [...root.querySelectorAll('input')] as HTMLInputElement[]
    expect(from?.type).toBe('datetime-local')
    if (!from || !to) {
      throw new Error('no fields')
    }
    from.value = '2000-01-01T00:00'
    from.dispatchEvent(new Event('input'))
    // A day long, but long before the oldest value: cut to what is kept, nothing is left.
    to.value = '2000-01-02T00:00'
    to.dispatchEvent(new Event('input'))
    root.querySelector('form')?.dispatchEvent(new Event('submit'))
    await nextTick()
    expect(root.textContent).toContain('Choose at least a minute')
    expect(range.value).toEqual({ span: HOUR })
  })
})
