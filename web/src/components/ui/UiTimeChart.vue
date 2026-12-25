<script setup lang="ts">
// A chart over time (D-174, prompt 6.22), drawn by uPlot in our design: colours, fonts and the
// grid come from the variables of the design system, read when it draws. Up to four series,
// each a 2px line in the colours --chart-1 to --chart-4 in their order; one series alone has a
// light area below it. A series with maximums (container values are 5-minute means) shows the
// band up to the maximum. Limits are dashed lines with their name and number. What was not
// measured stays a gap; a value alone between gaps shows as a point, and a mark below the axis
// shows every gap, also one thinner than a pixel in a long range. The axis starts at 0.
//
// The tooltip names the time and every value, for the mouse, a tap and the arrow keys; the
// legend names the series from two on; the values are also a table below the chart. With a
// mouse, a range dragged across the chart chooses it (`select`, at least a minute; the page
// still keeps it within what the server keeps, charts.custom); on a phone a swipe moves the
// range by its length (`shift`). New values or a new range only give uPlot the new data (the
// cursor stays); the chart is built anew only when its kind changes (series, unit, zone,
// language). Values changed in place are not seen: a page passes new arrays.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import uPlot from 'uplot'
import {
  alone,
  axisMax,
  axisSplits,
  formatAxis,
  formatMoment,
  formatTick,
  formatValue,
  gaps,
  hexAlpha,
  stepOf,
  tableRows,
  timeTicks,
  withGaps,
  type ChartLimit,
  type ChartSeries,
  type ChartUnit,
} from '../../charts'
import { useText } from '../../i18n'
import { injectHostZone, resolveZone, serverZone, zoneMode } from '../../timezone'
import UiChartTip, { type ChartTipRow } from './UiChartTip.vue'
import UiIconButton from './UiIconButton.vue'
import UiLegend from './UiLegend.vue'
import UiTable, { type Column } from './UiTable.vue'
import '../../design/charts.css'

const props = withDefaults(
  defineProps<{
    /** Times in Unix seconds, ascending. */
    x: number[]
    series: ChartSeries[]
    unit: ChartUnit
    /** The range shown, in Unix seconds: the chart spans it even where values are missing. */
    from: number
    to: number
    /** The time between two values: further apart is a gap. Without it, the usual distance. */
    step?: number
    limits?: ChartLimit[]
    /** What the chart shows, for screen readers and as the name of the table. */
    label: string
    /** Loading new values: the chart stays, a little paler. */
    busy?: boolean
    /** The height of the plot in CSS pixels. */
    height?: number
  }>(),
  { step: 0, limits: () => [], height: 200 },
)

const emit = defineEmits<{
  /** A range chosen with the mouse, in Unix seconds. */
  select: [range: { from: number; to: number }]
  /** A swipe: earlier (-1) or later (+1). */
  shift: [dir: -1 | 1]
}>()

const { t, locale } = useText()
const hostZone = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, hostZone?.value))

const plot = ref<HTMLElement>()
const chart = shallowRef<uPlot>()
const hintId = useId()

/** The series at most four, as the palette has four colours (a fifth is a chart of its own). */
const shown = computed(() => props.series.slice(0, 4))
const data = computed(() => withGaps(props.x, shown.value, props.step || stepOf(props.x), { from: props.from, to: props.to }))
const hasValues = computed(() => data.value.series.some((s) => s.values.some((v) => v !== null)))
const holes = computed(() => gaps(data.value.x, data.value.series))
const swatch = (i: number) => `chart-key chart-key-${i + 1}`

// Keys by position: the keys of the series come with the data and may be anything.
const legend = computed(() => [
  ...(shown.value.length > 1 ? shown.value.map((s, i) => ({ key: `s${i}`, label: s.label, swatch: swatch(i) })) : []),
  ...props.limits.map((l, i) => ({ key: `l${i}`, label: l.label, swatch: 'chart-key chart-key-limit' })),
  ...(holes.value.length ? [{ key: 'gap', label: t('ui.chart.none'), swatch: 'chart-key chart-key-gap' }] : []),
])

const value = (v: number | null | undefined) => formatValue(v, props.unit, locale.value, t)

/** The point under the cursor: its index and where it lies, or none. */
const tip = ref<{ idx: number; left: number }>()
const width = ref(0)

const tipTitle = computed(() => {
  const time = tip.value && data.value.x[tip.value.idx]
  return time === undefined ? '' : formatMoment(time, locale.value, zone.value.timeZone) + (zone.value.label ? ` ${zone.value.label}` : '')
})

const tipRows = computed<ChartTipRow[]>(() => {
  const idx = tip.value?.idx
  if (idx === undefined) {
    return []
  }
  return [
    ...data.value.series.map((s, i) => ({
      key: `s${i}`,
      label: s.label,
      swatch: swatch(i),
      value:
        s.max && s.values[idx] !== null
          ? t('ui.chart.meanMax', { mean: value(s.values[idx]), max: value(s.max[idx]) })
          : value(s.values[idx]),
    })),
    ...props.limits.map((l, i) => ({ key: `l${i}`, label: l.label, swatch: 'chart-key chart-key-limit', value: value(l.value) })),
  ]
})

/**
 * What a screen reader hears while the keys move through the values; only then, not for every
 * move of the mouse.
 */
const keyed = ref(false)
const spoken = computed(() => (tip.value && keyed.value ? [tipTitle.value, ...tipRows.value.map((r) => `${r.label}: ${r.value}`)].join(', ') : ''))

/** The table view: the values as rows, many times put together (charts.tableRows). */
const table = computed(() => tableRows(data.value.x, data.value.series))
// The values as a table in place of the chart, switched in the head; built only when shown.
const asTable = ref(false)
const columns = computed<Column[]>(() => [
  { key: 'time', label: t('ui.chart.time') },
  ...data.value.series.flatMap((s, i): Column[] => [
    { key: `s${i}`, label: s.max || table.value.joined > 1 ? t('ui.chart.meanOf', { label: s.label }) : s.label, align: 'end' },
    ...(s.max || table.value.joined > 1 ? [{ key: `s${i}-max`, label: t('ui.chart.maxOf', { label: s.label }), align: 'end' as const }] : []),
  ]),
  ...(table.value.rows.some((r) => r.gap) ? [{ key: 'gap', label: t('ui.chart.none') }] : []),
])
const rows = computed(() =>
  table.value.rows.map((r) => {
    const row: Record<string, string> = { key: String(r.time), time: formatMoment(r.time, locale.value, zone.value.timeZone), gap: r.gap ? t('ui.chart.gap') : '–' }
    data.value.series.forEach((_s, i) => {
      row[`s${i}`] = value(r.values[i])
      row[`s${i}-max`] = value(r.max[i])
    })
    return row
  }),
)

/** The variables of the design, as the canvas needs them: colours and a font in pixels. */
function theme(el: HTMLElement) {
  const css = getComputedStyle(el)
  const v = (name: string) => css.getPropertyValue(name).trim()
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
  const size = (parseFloat(v('--text-xs')) || 0.75) * rem
  return {
    series: [1, 2, 3, 4].map((i) => v(`--chart-${i}`) || '#2b99bf'),
    grid: v('--chart-grid') || '#dde3ea',
    axis: v('--chart-axis') || '#4c5f6e',
    surface: v('--color-surface') || '#ffffff',
    font: `${size}px ${v('--font-sans') || 'sans-serif'}`,
    size,
  }
}

/** The width of the widest label on the axis, so that the numbers are never cut. */
let measure: CanvasRenderingContext2D | null | undefined
function textWidth(texts: string[], font: string): number {
  measure ??= document.createElement('canvas').getContext('2d')
  if (!measure) {
    return 48
  }
  measure.font = font
  return Math.max(0, ...texts.map((s) => measure?.measureText(s).width ?? 0))
}

/** The top of the axis, from every value, maximum and limit. */
const top = computed(() => axisMax([...data.value.series.flatMap((s) => [...s.values, ...(s.max ?? [])]).filter((v): v is number => v !== null), ...props.limits.map((l) => l.value)], props.unit))

function options(w: number): uPlot.Options {
  const th = theme(plot.value as HTMLElement)
  const span = () => props.to - props.from
  const coarse = typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches
  const series: uPlot.Series[] = [{}]
  const bands: uPlot.Band[] = []
  /** Which uPlot series is the maximum of another: it has no point under the cursor. */
  const isMax = new Set<number>()
  data.value.series.forEach((s, i) => {
    const color = th.series[i] ?? th.series[0] ?? '#2b99bf'
    const single = data.value.series.length === 1
    // The values alone, from the data of the moment: setData keeps these options.
    const lonely = () => {
      const l = alone(data.value.series[i]?.values ?? [])
      return l.length ? l : null
    }
    series.push({
      label: s.label,
      stroke: color,
      width: 2,
      fill: single && !s.max ? hexAlpha(color, 0.1) : undefined,
      spanGaps: false,
      points: { show: false, filter: lonely, size: 8, width: 2, stroke: th.surface, fill: color },
    })
    if (s.max) {
      const mean = series.length - 1
      series.push({ label: t('ui.chart.maxOf', { label: s.label }), stroke: 'transparent', width: 0, spanGaps: false, points: { show: false } })
      isMax.add(series.length - 1)
      bands.push({ series: [series.length - 1, mean], fill: hexAlpha(color, 0.12) })
    }
  })
  return {
    width: w,
    height: props.height,
    padding: [12, 8, 0, 0],
    legend: { show: false },
    series,
    bands,
    tzDate: (ts) => (zone.value.timeZone ? uPlot.tzDate(new Date(ts * 1000), zone.value.timeZone) : new Date(ts * 1000)),
    scales: {
      x: { time: true, range: () => [props.from, props.to] },
      y: { range: () => [0, top.value] },
    },
    axes: [
      {
        stroke: th.axis,
        font: th.font,
        grid: { stroke: th.grid, width: 1 },
        ticks: { show: false },
        // Our own ticks on round times of the zone, beyond 36 hours only on midnight
        // (charts.timeTicks): uPlot's own day steps slip to 01:00 near a change of summer time.
        splits: (u) => {
          // Measured on a label as the ticks have it: a midnight for days, a clock time within one.
          const sample = span() > 36 * 3600 ? formatTick(Date.UTC(2026, 11, 30) / 1000, span(), locale.value, 'UTC') : formatTick(props.to, span(), locale.value, zone.value.timeZone)
          const space = Math.max(64, textWidth([sample], th.font) + 24)
          return timeTicks(props.from, props.to, Math.max(2, Math.floor(u.bbox.width / uPlot.pxRatio / space)), zone.value.timeZone)
        },
        values: (_u, splits) => splits.map((s) => formatTick(s, span(), locale.value, zone.value.timeZone)),
        size: th.size * 2.5 + 8,
        gap: 10,
      },
      {
        stroke: th.axis,
        font: th.font,
        grid: { stroke: th.grid, width: 1 },
        ticks: { show: false },
        splits: () => axisSplits(top.value, props.unit),
        values: (_u, splits) => formatAxis(splits, top.value, props.unit, locale.value, t),
        size: (_u, values) => Math.ceil(textWidth(values ?? [], th.font)) + 12,
        gap: 6,
      },
    ],
    cursor: {
      y: false,
      drag: { x: !coarse, y: false, setScale: false },
      points: {
        show: (_u, si) => (isMax.has(si) ? (undefined as unknown as HTMLElement) : document.createElement('div')),
        size: 10,
        width: 2,
        stroke: () => th.surface,
        fill: (_u, si) => (typeof series[si]?.stroke === 'string' ? series[si]?.stroke : th.series[0] ?? ''),
      },
    },
    hooks: {
      setCursor: [
        (u) => {
          const idx = u.cursor.idx
          const left = u.cursor.left ?? -1
          // From the left edge of the whole chart: the plot starts after the axis.
          const plotLeft = u.bbox.left / uPlot.pxRatio
          tip.value = idx === null || idx === undefined || left < 0 ? undefined : { idx, left: plotLeft + u.valToPos(u.data[0][idx] ?? 0, 'x') }
        },
      ],
      setSelect: [
        (u) => {
          const from = Math.round(u.posToVal(u.select.left, 'x'))
          const to = Math.round(u.posToVal(u.select.left + u.select.width, 'x'))
          if (u.select.width >= 8 && to - from >= 60) {
            emit('select', { from, to })
          }
          u.setSelect({ left: 0, top: 0, width: 0, height: 0 }, false)
        },
      ],
      // The limits: a dashed line across the plot, its name and number above it at the right.
      // The gaps: a short bar below the plot for each, at least 3 px wide.
      draw: [
        (u) => {
          const ctx = u.ctx
          const ratio = uPlot.pxRatio
          ctx.save()
          ctx.fillStyle = th.axis
          const bottom = u.bbox.top + u.bbox.height + 3 * ratio
          for (const g of holes.value) {
            // A gap outside the range shown has no mark at its edge.
            if (g.to < props.from || g.from > props.to) {
              continue
            }
            const a = Math.max(u.bbox.left, u.valToPos(g.from, 'x', true))
            const b = Math.min(u.bbox.left + u.bbox.width, u.valToPos(g.to, 'x', true))
            const w = Math.max(3 * ratio, b - a)
            ctx.fillRect(Math.min(a, u.bbox.left + u.bbox.width - w), bottom, w, 3 * ratio)
          }
          for (const l of props.limits) {
            const y = Math.round(u.valToPos(l.value, 'y', true))
            ctx.strokeStyle = th.axis
            ctx.lineWidth = 1.5 * ratio
            ctx.setLineDash([6 * ratio, 4 * ratio])
            ctx.beginPath()
            ctx.moveTo(u.bbox.left, y)
            ctx.lineTo(u.bbox.left + u.bbox.width, y)
            ctx.stroke()
            ctx.setLineDash([])
            ctx.fillStyle = th.axis
            ctx.font = `${th.size * ratio}px ${th.font.slice(th.font.indexOf(' ') + 1)}`
            ctx.textAlign = 'right'
            // Above the line, or below it when the line runs along the top of the plot.
            const below = y - u.bbox.top < (th.size + 6) * ratio
            ctx.textBaseline = below ? 'top' : 'bottom'
            ctx.fillText(`${l.label} ${value(l.value)}`, u.bbox.left + u.bbox.width - 4 * ratio, below ? y + 4 * ratio : y - 3 * ratio)
          }
          ctx.restore()
        },
      ],
    },
  }
}

function aligned(): uPlot.AlignedData {
  const cols: (number | null)[][] = []
  for (const s of data.value.series) {
    cols.push(s.values)
    if (s.max) {
      cols.push(s.max)
    }
  }
  return [data.value.x, ...cols] as uPlot.AlignedData
}

function build() {
  const el = plot.value
  if (!el) {
    return
  }
  chart.value?.destroy()
  tip.value = undefined
  width.value = el.clientWidth || 600
  chart.value = new uPlot(options(width.value), aligned(), el)
}

let observer: ResizeObserver | undefined
onMounted(() => {
  build()
  if (typeof ResizeObserver === 'function' && plot.value) {
    observer = new ResizeObserver(() => {
      const w = plot.value?.clientWidth ?? 0
      if (w > 0 && w !== width.value) {
        width.value = w
        chart.value?.setSize({ width: w, height: props.height })
      }
    })
    observer.observe(plot.value)
  }
})

onBeforeUnmount(() => {
  observer?.disconnect()
  chart.value?.destroy()
})

/** Item by item, so that a new array around the same items counts as the same. */
const same = (a: unknown[], b: unknown[]) => a.length === b.length && a.every((v, i) => v === b[i])

/** What makes the chart what it is: a change builds it anew. */
const kind = computed(() => [
  ...shown.value.flatMap((s) => [s.label, s.max !== undefined]),
  ...props.limits.flatMap((l) => [l.label, l.value]),
  props.unit,
  props.height,
  zone.value.timeZone,
  locale.value,
])
/** The data and the range: a change only gives uPlot the new data, the cursor stays. */
const values = computed(() => [props.x, ...props.series.flatMap((s) => [s.values, s.max]), props.from, props.to, props.step])

watch(kind, (now, before) => {
  if (!same(now, before)) {
    void nextTick(build)
  }
})
watch(values, (now, before) => {
  if (same(now, before)) {
    return
  }
  void nextTick(() => {
    const u = chart.value
    if (!u) {
      return
    }
    if (tip.value && tip.value.idx >= data.value.x.length) {
      tip.value = undefined
    }
    u.setData(aligned())
  })
})

/** The arrow keys move the cursor from value to value; Home and End to the first and last. */
function onKey(e: KeyboardEvent) {
  const u = chart.value
  const n = data.value.x.length
  if (!u || !n) {
    return
  }
  const cur = tip.value?.idx
  // A page of the keys is a twentieth of the values: a week has thousands.
  const page = Math.max(1, Math.round(n / 20))
  let idx: number | undefined
  if (e.key === 'ArrowRight' || e.key === 'PageDown') {
    idx = cur === undefined ? 0 : Math.min(n - 1, cur + (e.key === 'PageDown' ? page : 1))
  } else if (e.key === 'ArrowLeft' || e.key === 'PageUp') {
    idx = cur === undefined ? n - 1 : Math.max(0, cur - (e.key === 'PageUp' ? page : 1))
  } else if (e.key === 'Home') {
    idx = 0
  } else if (e.key === 'End') {
    idx = n - 1
  } else if (e.key === 'Escape') {
    hide()
    return
  } else {
    return
  }
  e.preventDefault()
  keyed.value = true
  u.setCursor({ left: u.valToPos(data.value.x[idx] ?? 0, 'x'), top: props.height / 3 })
}

function hide() {
  chart.value?.setCursor({ left: -10, top: -10 })
  tip.value = undefined
  keyed.value = false
}

/** A swipe across the chart moves the range: to the left is later, as when moving a page. */
let touch: { x: number; y: number } | undefined
function onTouchStart(e: TouchEvent) {
  const p = e.touches[0]
  touch = p && e.touches.length === 1 ? { x: p.clientX, y: p.clientY } : undefined
}
function onTouchEnd(e: TouchEvent) {
  const p = e.changedTouches[0]
  if (!touch || !p) {
    return
  }
  const dx = p.clientX - touch.x
  const dy = p.clientY - touch.y
  touch = undefined
  if (Math.abs(dx) >= 60 && Math.abs(dx) > 2 * Math.abs(dy)) {
    emit('shift', dx < 0 ? 1 : -1)
  }
}
</script>

<template>
  <figure :class="['ui-time-chart', { 'ui-time-chart-busy': busy }]">
    <div class="ui-time-chart-head">
      <UiLegend
        v-if="legend.length"
        :items="legend"
      >
        <template #swatch="{ item }">
          <span :class="legend.find((l) => l.key === item.key)?.swatch" />
        </template>
      </UiLegend>
      <UiIconButton
        v-if="hasValues"
        class="ui-time-chart-switch"
        :icon="asTable ? 'graph' : 'list'"
        :label="t('ui.chart.table', { label })"
        :pressed="asTable"
        @click="asTable = !asTable"
      />
    </div>
    <div
      v-show="!asTable || !hasValues"
      ref="plot"
      class="ui-time-chart-plot"
      role="group"
      tabindex="0"
      :aria-label="label"
      :aria-describedby="hintId"
      :aria-busy="busy || undefined"
      @keydown="onKey"
      @mousemove="keyed = false"
      @blur="hide"
      @touchstart.passive="onTouchStart"
      @touchend.passive="onTouchEnd"
    >
      <UiChartTip
        v-if="tip"
        :title="tipTitle"
        :rows="tipRows"
        :left="tip.left"
        :width="width"
      />
      <p
        v-if="!hasValues"
        class="ui-time-chart-empty"
      >
        {{ t('ui.chart.empty') }}
      </p>
    </div>
    <p
      :id="hintId"
      class="visually-hidden"
    >
      {{ t('ui.chart.keys') }}
    </p>
    <p
      class="visually-hidden"
      aria-live="polite"
    >
      {{ spoken }}
    </p>
    <div
      v-if="asTable && hasValues"
      class="ui-time-chart-table"
    >
      <p
        v-if="table.joined > 1"
        class="ui-time-chart-joined"
      >
        {{ t('ui.chart.joined', { count: table.joined }) }}
      </p>
      <UiTable
        :columns="columns"
        :rows="rows"
        :row-key="(r) => r.key ?? ''"
        :caption="label"
      />
    </div>
  </figure>
</template>

<style scoped>
.ui-time-chart-head {
  display: flex;
  gap: var(--space-2);
  align-items: flex-start;
  justify-content: space-between;
  min-width: 0;
}

.ui-time-chart-switch {
  flex: none;
  margin-inline-start: auto;
}

.ui-time-chart {
  display: grid;
  gap: var(--space-2);
  min-width: 0;
  margin: 0;
  transition: opacity 0.2s;
}

.ui-time-chart-busy {
  opacity: 0.6;
}

.ui-time-chart-plot {
  position: relative;
  min-width: 0;
  border-radius: var(--radius-sm);
  touch-action: pan-y;
}

.ui-time-chart-plot:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.ui-time-chart-empty {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
  pointer-events: none;
}

.ui-time-chart-joined {
  margin: 0 0 var(--space-2);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

@media (prefers-reduced-motion: reduce) {
  .ui-time-chart {
    transition: none;
  }
}
</style>
