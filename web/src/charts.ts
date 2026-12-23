// The logic of the charts (D-174, prompt 6.22), apart from drawing them, so that it can be
// tested: gaps that stay gaps, the steps of an axis, values with their unit, the states of the
// containers in columns, and the time range. Times are Unix seconds, as uPlot takes them.
import { formatBytes } from './agents'

type Translate = (key: string, params?: Record<string, unknown>) => string

/** What a value means; the unit picks the steps of the axis and how a value reads. */
export type ChartUnit = 'percent' | 'bytes' | 'bytesPerSecond' | 'cpus' | 'count' | 'seconds'

export interface ChartSeries {
  key: string
  label: string
  /** One value per time, null where nothing was measured. */
  values: (number | null)[]
  /** The highest value within each time (container values are 5-minute means, 6.22). */
  max?: (number | null)[]
}

/** A line across the chart, such as the memory limit of a container. */
export interface ChartLimit {
  key: string
  label: string
  value: number
}

/**
 * withGaps puts a time without values wherever two times lie further apart than one and a half
 * steps: a line never bridges what was not measured (6.22). Times must be ascending.
 */
export function withGaps(x: number[], series: ChartSeries[], step: number): { x: number[]; series: ChartSeries[] } {
  const out = series.map((s) => ({ ...s, values: [] as (number | null)[], max: s.max ? ([] as (number | null)[]) : undefined }))
  const times: number[] = []
  x.forEach((t, i) => {
    const prev = x[i - 1]
    if (step > 0 && prev !== undefined && t - prev > step * 1.5) {
      times.push(prev + step)
      out.forEach((s) => {
        s.values.push(null)
        s.max?.push(null)
      })
    }
    times.push(t)
    out.forEach((s, j) => {
      const src = series[j]
      s.values.push(src?.values[i] ?? null)
      s.max?.push(src?.max?.[i] ?? null)
    })
  })
  return { x: times, series: out }
}

/** alone gives the indexes of values with no value beside them: as a line they would not show. */
export function alone(values: (number | null)[]): number[] {
  return values.flatMap((v, i) => (v !== null && (values[i - 1] ?? null) === null && (values[i + 1] ?? null) === null ? [i] : []))
}

/** The binary steps of bytes, as in formatBytes. */
const KIB = 1024

/**
 * niceStep is a round step for about `count` steps up to max: 1, 2 or 5 times a power of ten, in
 * the unit of the largest value for bytes (256 MB, 1.5 GB), whole CPUs and counts.
 */
export function niceStep(max: number, unit: ChartUnit, count = 4): number {
  if (!(max > 0)) {
    return 1
  }
  let scale = 1
  if (unit === 'bytes' || unit === 'bytesPerSecond') {
    while (max / scale >= KIB) {
      scale *= KIB
    }
  }
  const raw = max / scale / count
  const power = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 2.5, 5, 10].map((f) => f * power).find((s) => s >= raw) ?? 10 * power
  // Counts and processes have no halves.
  const whole = unit === 'count' ? Math.max(1, Math.ceil(step)) : step
  return whole * scale
}

/** axisMax is the top of the axis: always from 0, a round step above the highest value or limit. */
export function axisMax(values: number[], unit: ChartUnit): number {
  const max = Math.max(0, ...values.filter((v) => Number.isFinite(v)))
  if (max === 0) {
    return unit === 'percent' ? 100 : 1
  }
  // A share above half reads best on a whole scale up to 100.
  if (unit === 'percent' && max > 50 && max <= 100) {
    return 100
  }
  const step = niceStep(max, unit)
  return Math.ceil(max / step) * step
}

/** axisSplits are the values of the lines of the grid from 0 to top. */
export function axisSplits(top: number, unit: ChartUnit): number[] {
  const step = niceStep(top, unit)
  const out: number[] = []
  for (let v = 0; v <= top + step / 1e6; v += step) {
    out.push(Number(v.toPrecision(12)))
  }
  return out
}

const BYTE_UNITS = ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte'] as const

/**
 * formatAxis writes the values of an axis all in the unit of its top, so that the steps read
 * alike (0.5 GB, 1 GB, 1.5 GB, not 512 MB beside 1.5 GB).
 */
export function formatAxis(values: number[], top: number, unit: ChartUnit, locale: string, t: Translate): string[] {
  if (unit !== 'bytes' && unit !== 'bytesPerSecond') {
    return values.map((v) => formatValue(v, unit, locale, t))
  }
  let i = 0
  while (top / KIB ** i >= KIB && i < BYTE_UNITS.length - 1) {
    i++
  }
  const f = new Intl.NumberFormat(locale, { style: 'unit', unit: BYTE_UNITS[i], unitDisplay: 'short', maximumFractionDigits: 1 })
  return values.map((v) => {
    const text = f.format(v / KIB ** i)
    return unit === 'bytesPerSecond' ? t('ui.chart.perSecond', { value: text }) : text
  })
}

/** formatValue writes a value with its unit in the language of the page. */
export function formatValue(v: number | null | undefined, unit: ChartUnit, locale: string, t: Translate): string {
  if (v === null || v === undefined || !Number.isFinite(v)) {
    return t('ui.chart.none')
  }
  switch (unit) {
    case 'percent':
      return new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: v < 10 ? 1 : 0 }).format(v / 100)
    case 'bytes':
      return formatBytes(v, locale)
    case 'bytesPerSecond':
      return t('ui.chart.perSecond', { value: formatBytes(v, locale) })
    case 'cpus':
      return t('ui.chart.cpus', { count: v, value: new Intl.NumberFormat(locale, { maximumFractionDigits: v < 1 ? 2 : 1 }).format(v) })
    case 'seconds':
      return new Intl.NumberFormat(locale, { style: 'unit', unit: 'second', unitDisplay: 'short', maximumFractionDigits: v < 10 ? 1 : 0 }).format(v)
    default:
      return new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(v)
  }
}

/**
 * The seven states of the containers (D-174), in the order they stack from the bottom: what
 * runs well first, what needs a look above it, what does not run on top.
 */
export const STATES = ['running', 'unhealthy', 'restarting', 'paused', 'sleeping', 'stopped', 'failed'] as const
export type ContainerState = (typeof STATES)[number]
export type StateCounts = Record<ContainerState, number>

/** The states a person should look at: a column shows the minute with most of them. */
const TROUBLE: readonly ContainerState[] = ['unhealthy', 'restarting', 'failed']

/**
 * One minute of states, or null where the host was not reached (a gap). The minutes of a gap
 * come as such points, one per minute, so that the chart can count them.
 */
export interface StatePoint {
  time: number
  counts: StateCounts | null
}

export interface StateColumn {
  from: number
  to: number
  /** The minute the column shows, or null when no minute in it has states. */
  counts: StateCounts | null
  /** When the minute was, for the tooltip. */
  time?: number
  /** How many minutes in the column were not measured: a gap stays visible within a column too. */
  missing: number
}

const trouble = (c: StateCounts) => TROUBLE.reduce((s, k) => s + c[k], 0)
export const total = (c: StateCounts) => STATES.reduce((s, k) => s + c[k], 0)

/**
 * bucketStates puts the minutes from `from` to `to` into `columns` columns of equal length. A
 * column is not a mean (half a container is none) but the minute in it with the most trouble,
 * the later one of equals: so that an unhealthy minute is never averaged away. A column with no
 * minute is a gap.
 */
export function bucketStates(points: StatePoint[], from: number, to: number, columns: number): StateColumn[] {
  const n = Math.max(1, Math.floor(columns))
  const width = (to - from) / n
  const out: StateColumn[] = Array.from({ length: n }, (_, i) => ({ from: from + i * width, to: from + (i + 1) * width, counts: null, missing: 0 }))
  if (!(width > 0)) {
    return out
  }
  for (const p of points) {
    if (p.time < from || p.time > to) {
      continue
    }
    const col = out[Math.min(n - 1, Math.floor((p.time - from) / width))]
    if (col && !p.counts) {
      col.missing++
    } else if (col && p.counts && (!col.counts || trouble(p.counts) >= trouble(col.counts))) {
      col.counts = p.counts
      col.time = p.time
    }
  }
  return out
}

/** segments splits values at their gaps: each run of values is a line of its own. */
export function segments(values: (number | null)[]): { start: number; values: number[] }[] {
  const out: { start: number; values: number[] }[] = []
  let run: { start: number; values: number[] } | undefined
  values.forEach((v, i) => {
    if (v === null || !Number.isFinite(v)) {
      run = undefined
      return
    }
    if (!run) {
      run = { start: i, values: [] }
      out.push(run)
    }
    run.values.push(v)
  })
  return out
}

/** A time range: `span` seconds up to `to`, or up to now with no `to` (it follows the time). */
export interface TimeRange {
  span: number
  to?: number
}

export const HOUR = 3600
export const PRESETS = [
  { key: '1h', span: HOUR },
  { key: '24h', span: 24 * HOUR },
  { key: '7d', span: 7 * 24 * HOUR },
] as const

/** preset names the range among 1 h, 24 h and 7 days up to now, or custom. */
export function preset(r: TimeRange): string {
  return (r.to === undefined && PRESETS.find((p) => p.span === r.span)?.key) || 'custom'
}

export function bounds(r: TimeRange, now: number): { from: number; to: number } {
  const to = Math.min(r.to ?? now, now)
  return { from: to - r.span, to }
}

/**
 * shift moves a range by its length, earlier (-1) or later (+1), within what is kept: not
 * before `oldest`, not past now. Reaching now, it follows the time again.
 */
export function shift(r: TimeRange, dir: -1 | 1, now: number, oldest: number): TimeRange {
  const { to } = bounds(r, now)
  const next = Math.max(oldest + r.span, Math.min(now, to + dir * r.span))
  return next >= now ? { span: r.span } : { span: r.span, to: next }
}

/** A range from a free choice; refused (undefined) when it is empty or lies outside what is kept. */
export function custom(from: number, to: number, now: number, oldest: number): TimeRange | undefined {
  const a = Math.max(from, oldest)
  const b = Math.min(to, now)
  if (!(b - a >= 60)) {
    return undefined
  }
  return b >= now ? { span: b - a } : { span: b - a, to: b }
}

/** zoneParts gives the parts of a time in a zone, as numbers. */
function zoneParts(ms: number, timeZone?: string): number[] {
  const f = new Intl.DateTimeFormat('en-US', {
    timeZone,
    hourCycle: 'h23',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
  const p = Object.fromEntries(f.formatToParts(new Date(ms)).map((x) => [x.type, x.value]))
  return [p.year, p.month, p.day, p.hour, p.minute, p.second].map(Number)
}

const pad = (n: number) => String(n).padStart(2, '0')

/** toLocalInput writes a time as a field of type datetime-local shows it in a zone: 2026-12-23T14:05. */
export function toLocalInput(sec: number, timeZone?: string): string {
  const [y = 0, mo = 1, d = 1, h = 0, mi = 0] = zoneParts(sec * 1000, timeZone)
  return `${y}-${pad(mo)}-${pad(d)}T${pad(h)}:${pad(mi)}`
}

/** fromLocalInput reads such a field as a time in the zone; undefined when it is no time. */
export function fromLocalInput(value: string, timeZone?: string): number | undefined {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(value)
  if (!m) {
    return undefined
  }
  const [y, mo, d, h, mi] = m.slice(1).map(Number) as [number, number, number, number, number]
  const wall = Date.UTC(y, mo - 1, d, h, mi)
  // The offset of the zone at that time; a second try finds it across a change of summer time.
  let guess = wall
  for (let i = 0; i < 2; i++) {
    const [py = 0, pmo = 1, pd = 1, ph = 0, pmi = 0, ps = 0] = zoneParts(guess, timeZone)
    guess = wall - (Date.UTC(py, pmo - 1, pd, ph, pmi, ps) - guess)
  }
  return Number.isFinite(guess) ? Math.floor(guess / 1000) : undefined
}

/** formatTick writes a time on the axis: the clock within a day, the day and date beyond. */
export function formatTick(sec: number, span: number, locale: string, timeZone?: string): string {
  const o: Intl.DateTimeFormatOptions = span <= 36 * HOUR ? { hour: '2-digit', minute: '2-digit' } : { weekday: 'short', day: 'numeric', month: 'numeric' }
  return format(sec, o, locale, timeZone)
}

/** formatMoment writes a time in full for a tooltip or a table. */
export function formatMoment(sec: number, locale: string, timeZone?: string): string {
  return format(sec, { dateStyle: 'medium', timeStyle: 'short' }, locale, timeZone)
}

function format(sec: number, o: Intl.DateTimeFormatOptions, locale: string, timeZone?: string): string {
  const l = locale === 'en' ? 'en-GB' : locale
  try {
    return new Intl.DateTimeFormat(l, { ...o, timeZone }).format(new Date(sec * 1000))
  } catch {
    return new Intl.DateTimeFormat(l, o).format(new Date(sec * 1000))
  }
}

/** A row of the table beside a chart: a time and a value per series (with its maximum). */
export interface TableRow {
  time: number
  values: (number | null)[]
  max: (number | null)[]
}

/**
 * tableRows gives the values as rows for the table view, at most `most`: more times are put
 * together, the mean of the values and the highest maximum of each part, so that the table
 * stays readable and keeps the peaks.
 */
export function tableRows(x: number[], series: ChartSeries[], most = 200): { rows: TableRow[]; joined: number } {
  const per = Math.max(1, Math.ceil(x.length / most))
  const rows: TableRow[] = []
  for (let i = 0; i < x.length; i += per) {
    const idx = Array.from({ length: Math.min(per, x.length - i) }, (_, k) => i + k)
    const mean = (vs: (number | null | undefined)[]) => {
      const ok = vs.filter((v): v is number => v !== null && v !== undefined && Number.isFinite(v))
      return ok.length ? ok.reduce((a, b) => a + b, 0) / ok.length : null
    }
    const top = (vs: (number | null | undefined)[]) => {
      const ok = vs.filter((v): v is number => v !== null && v !== undefined && Number.isFinite(v))
      return ok.length ? Math.max(...ok) : null
    }
    rows.push({
      time: x[i] ?? 0,
      values: series.map((s) => mean(idx.map((j) => s.values[j]))),
      max: series.map((s) => (s.max ? top(idx.map((j) => s.max?.[j] ?? s.values[j])) : per > 1 ? top(idx.map((j) => s.values[j])) : null)),
    })
  }
  // Rows without any value are gaps: one row says so, not many.
  const kept = rows.filter((r, i) => r.values.some((v) => v !== null) || rows[i - 1]?.values.some((v) => v !== null))
  return { rows: kept, joined: per }
}

/** hexAlpha gives a colour #rrggbb with an opacity as rgba(), for the fills on the canvas. */
export function hexAlpha(color: string, alpha: number): string {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(color.trim())
  if (!m) {
    return color
  }
  const [r, g, b] = m.slice(1).map((h) => parseInt(h, 16))
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

/** zoneOffset is how many seconds a zone is ahead of UTC at a time. */
export function zoneOffset(sec: number, timeZone?: string): number {
  const ms = Math.floor(sec) * 1000
  const [y = 0, mo = 1, d = 1, h = 0, mi = 0, s = 0] = zoneParts(ms, timeZone)
  return (Date.UTC(y, mo - 1, d, h, mi, s) - ms) / 1000
}

const TICK_STEPS = [5, 10, 15, 30, 60, 120, 180, 240, 360, 720, 1440, 2880].map((m) => m * 60)

/**
 * timeTicks gives the times for the labels of a time axis: round times in the zone (full hours,
 * midnight), at most `most` of them, as uPlot places them for its own charts.
 */
export function timeTicks(from: number, to: number, most: number, timeZone?: string): number[] {
  const span = to - from
  if (!(span > 0) || most < 1) {
    return []
  }
  const step = TICK_STEPS.find((s) => span / s <= most) ?? Math.ceil(span / most / 86400) * 86400
  const out: number[] = []
  const off = zoneOffset(from, timeZone)
  for (let local = Math.ceil((from + off) / step) * step; local - off <= to; local += step) {
    // The offset at the tick itself, so that midnight stays midnight across summer time.
    const tick = local - zoneOffset(local - off, timeZone)
    if (tick >= from && tick <= to) {
      out.push(tick)
    }
  }
  return out
}
