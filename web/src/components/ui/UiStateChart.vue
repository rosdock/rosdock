<script setup lang="ts">
// The states of the containers of a host over time (D-174): a column per stretch of time, the
// seven states stacked in it from the bottom, in the colours of the states as in UiRing. A
// column is not a mean but the minute in it with the most trouble (charts.bucketStates), so that
// an unhealthy minute never disappears in a long range; the note below the chart says so. A
// stretch without states (the host was not reached) stays empty, and a mark below the axis
// shows every column with minutes that were not measured, so that a gap stays visible when it
// is shorter than a column (6.22). Our own SVG: uPlot draws lines, and stacked columns with gaps
// of the surface between them are a few rectangles.
//
// Colour is never alone: the legend names every state, the tooltip (mouse, tap, arrow keys)
// gives every number, and the table below has them all.
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { STATES, axisMax, axisSplits, bucketStates, formatMoment, formatTick, timeTicks, total, type ContainerState, type StateColumn, type StatePoint } from '../../charts'
import { formatNumber } from '../../format'
import { useText } from '../../i18n'
import { injectHostZone, resolveZone, serverZone, zoneMode } from '../../timezone'
import UiChartTip, { type ChartTipRow } from './UiChartTip.vue'
import UiIconButton from './UiIconButton.vue'
import UiLegend from './UiLegend.vue'
import UiTable, { type Column } from './UiTable.vue'
import '../../design/charts.css'

const props = withDefaults(
  defineProps<{
    /** One count of states per minute, or null for a minute the host was not reached. */
    points: StatePoint[]
    from: number
    to: number
    label: string
    busy?: boolean
    height?: number
  }>(),
  { height: 160 },
)

const { t, locale } = useText()
const hostZone = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, hostZone?.value))
const hintId = useId()

/** Room for the numbers left of the plot and the times below it, in CSS pixels. */
const AXIS_LEFT = 32
const AXIS_BOTTOM = 28
const TOP = 8
/** A column and the gap to the next: never wider than 24 px, never narrower than 4. */
const BAR_MAX = 24
const BAR_MIN = 4
const GAP = 2

const box = ref<HTMLElement>()
const width = ref(600)
const plotWidth = computed(() => Math.max(40, width.value - AXIS_LEFT))
const plotHeight = computed(() => Math.max(40, props.height - AXIS_BOTTOM - TOP))

const minutes = computed(() => Math.max(1, Math.round((props.to - props.from) / 60)))
const columns = computed(() => bucketStates(props.points, props.from, props.to, Math.min(minutes.value, Math.floor(plotWidth.value / (BAR_MIN + GAP)))))
/** Whether a column covers more than a minute: then the note says which minute it shows. */
const joined = computed(() => columns.value.length < minutes.value)
const hasValues = computed(() => columns.value.some((c) => c.counts))

const top = computed(() => axisMax(columns.value.map((c) => (c.counts ? total(c.counts) : 0)), 'count'))
const grid = computed(() => axisSplits(top.value, 'count'))
const y = (v: number) => TOP + plotHeight.value - (v / top.value) * plotHeight.value

const slot = computed(() => plotWidth.value / columns.value.length)
const barWidth = computed(() => Math.max(1, Math.min(BAR_MAX, slot.value - GAP)))

interface Segment {
  key: string
  state: ContainerState
  d: string
}

/** A rectangle, its top corners rounded when it is the top of its column. */
function rect(x: number, top: number, w: number, h: number, round: boolean): string {
  const r = round ? Math.min(4, w / 2, h) : 0
  return `M${x},${top + h}V${top + r}Q${x},${top} ${x + r},${top}H${x + w - r}Q${x + w},${top} ${x + w},${top + r}V${top + h}Z`
}

const bars = computed(() =>
  columns.value.map((c, i) => {
    const x = AXIS_LEFT + i * slot.value + (slot.value - barWidth.value) / 2
    const segs: Segment[] = []
    if (c.counts) {
      const parts = STATES.filter((s) => (c.counts?.[s] ?? 0) > 0)
      let sum = 0
      parts.forEach((s, j) => {
        const n = c.counts?.[s] ?? 0
        const lo = y(sum)
        sum += n
        // A gap of the surface between two parts, taken from the upper one; at least a pixel
        // stays, so that a part that is not zero always shows.
        const hi = y(sum)
        const gap = j > 0 ? GAP : 0
        const h = Math.max(1, lo - hi - gap)
        segs.push({ key: `${i}-${s}`, state: s, d: rect(x, lo - gap - h, barWidth.value, h, j === parts.length - 1) })
      })
    }
    return { key: String(c.from), x, segs, missing: c.missing > 0 }
  }),
)

const ticks = computed(() => {
  const most = Math.max(2, Math.floor(plotWidth.value / 90))
  // A range of no length has no ticks; the guard keeps the division away from 0.
  const span = Math.max(1, props.to - props.from)
  return timeTicks(props.from, props.to, most, zone.value.timeZone).map((s) => {
    const x = AXIS_LEFT + ((s - props.from) / span) * plotWidth.value
    const label = formatTick(s, span, locale.value, zone.value.timeZone)
    // About half the label at 12 px; a label that would run past the right edge ends there.
    const half = label.length * 3.6
    return x + half > width.value ? { key: s, x: width.value, label, anchor: 'end' } : { key: s, x, label, anchor: 'middle' }
  })
})

const legend = computed(() => [...STATES.map((s) => ({ key: s, label: t(`ui.chart.states.${s}`) })), { key: 'gap', label: t('ui.chart.none') }])
const keyClass = (key: string) => (key === 'gap' ? ['chart-key', 'chart-key-gap'] : ['chart-key', 'chart-key-state', `chart-state-${key}`])
const missingText = (c: StateColumn) => t('ui.chart.missing', { count: c.missing })

const current = ref<number>()
// Fewer columns (a narrower box, a shorter range): a cursor past the last one goes away.
watch(
  () => columns.value.length,
  (n) => {
    if (current.value !== undefined && current.value >= n) {
      current.value = undefined
    }
  },
)
const columnAt = (i: number | undefined): StateColumn | undefined => (i === undefined ? undefined : columns.value[i])
const when = (c: StateColumn) => formatMoment(c.time ?? c.from, locale.value, zone.value.timeZone) + (zone.value.label ? ` ${zone.value.label}` : '')

const tipRows = computed<ChartTipRow[]>(() => {
  const c = columnAt(current.value)
  if (!c) {
    return []
  }
  const gap = c.missing ? [{ key: 'gap', label: missingText(c), value: '', swatch: 'chart-key chart-key-gap' }] : []
  if (!c.counts) {
    return gap.length ? gap : [{ key: 'gap', label: t('ui.chart.none'), value: '', swatch: 'chart-key chart-key-gap' }]
  }
  const counts = c.counts
  return [
    ...STATES.filter((s) => counts[s] > 0).map((s) => ({
      key: s,
      label: t(`ui.chart.states.${s}`),
      value: formatNumber(counts[s], locale.value),
      swatch: `chart-key chart-key-state chart-state-${s}`,
    })),
    ...gap,
  ]
})
const tipTitle = computed(() => {
  const c = columnAt(current.value)
  return c ? when(c) : ''
})
const tipLeft = computed(() => (current.value === undefined ? 0 : AXIS_LEFT + (current.value + 0.5) * slot.value))
/** What a screen reader hears while the keys move through the columns; not for the mouse. */
const keyed = ref(false)
const spoken = computed(() => (current.value === undefined || !keyed.value ? '' : [tipTitle.value, ...tipRows.value.map((r) => `${r.label} ${r.value}`.trim())].join(', ')))

function onMove(e: MouseEvent) {
  const el = box.value
  if (!el) {
    return
  }
  keyed.value = false
  const left = e.clientX - el.getBoundingClientRect().left - AXIS_LEFT
  current.value = left < 0 ? undefined : Math.min(columns.value.length - 1, Math.floor(left / slot.value))
}

function onKey(e: KeyboardEvent) {
  const n = columns.value.length
  const cur = current.value
  const page = Math.max(1, Math.round(n / 20))
  const keys: Record<string, () => number | undefined> = {
    ArrowRight: () => (cur === undefined ? 0 : Math.min(n - 1, cur + 1)),
    ArrowLeft: () => (cur === undefined ? n - 1 : Math.max(0, cur - 1)),
    PageDown: () => (cur === undefined ? 0 : Math.min(n - 1, cur + page)),
    PageUp: () => (cur === undefined ? n - 1 : Math.max(0, cur - page)),
    Home: () => 0,
    End: () => n - 1,
    Escape: () => undefined,
  }
  const k = keys[e.key]
  if (k) {
    e.preventDefault()
    keyed.value = true
    current.value = k()
  }
}

/** The table view: a row per column, with the minute it shows. */
const tableColumns = computed<Column[]>(() => [
  { key: 'time', label: t('ui.chart.time') },
  ...STATES.map((s) => ({ key: s, label: t(`ui.chart.states.${s}`), align: 'end' as const })),
  { key: 'missing', label: t('ui.chart.none'), align: 'end' },
])
// The values as a table in place of the chart, switched in the head; built only when shown.
const asTable = ref(false)
const rows = computed(() =>
  columns.value.flatMap((c, i) => {
    // A long gap is one row, not many; the first row always stays, so that a gap at the start shows.
    if (i > 0 && !c.counts && !columns.value[i - 1]?.counts) {
      return []
    }
    const row: Record<string, string> = { key: String(c.from), time: when(c) }
    for (const s of STATES) {
      row[s] = c.counts ? formatNumber(c.counts[s], locale.value) : '–'
    }
    row.missing = c.missing ? missingText(c) : '–'
    return [row]
  }),
)

let observer: ResizeObserver | undefined
onMounted(() => {
  width.value = box.value?.clientWidth || 600
  if (typeof ResizeObserver === 'function' && box.value) {
    observer = new ResizeObserver(() => {
      width.value = box.value?.clientWidth || width.value
    })
    observer.observe(box.value)
  }
})
onBeforeUnmount(() => observer?.disconnect())
</script>

<template>
  <figure :class="['ui-state-chart', { 'ui-state-chart-busy': busy }]">
    <div class="ui-state-chart-head">
      <UiLegend :items="legend">
        <template #swatch="{ item }">
          <span :class="keyClass(item.key)" />
        </template>
      </UiLegend>
      <UiIconButton
        v-if="hasValues"
        class="ui-state-chart-switch"
        :icon="asTable ? 'graph' : 'list'"
        :label="t('ui.chart.table', { label })"
        :pressed="asTable"
        @click="asTable = !asTable"
      />
    </div>
    <div
      v-show="!asTable || !hasValues"
      ref="box"
      class="ui-state-chart-plot"
      role="group"
      tabindex="0"
      :aria-label="label"
      :aria-describedby="hintId"
      :aria-busy="busy || undefined"
      @mousemove="onMove"
      @mouseleave="current = undefined"
      @click="onMove"
      @keydown="onKey"
      @blur="current = undefined"
    >
      <svg
        class="ui-state-chart-svg"
        :viewBox="`0 0 ${width} ${height}`"
        :height="height"
        aria-hidden="true"
        focusable="false"
      >
        <g class="ui-state-chart-grid">
          <line
            v-for="v in grid"
            :key="v"
            :x1="AXIS_LEFT"
            :x2="width"
            :y1="Math.round(y(v)) + 0.5"
            :y2="Math.round(y(v)) + 0.5"
          />
        </g>
        <g class="ui-state-chart-axis">
          <text
            v-for="v in grid"
            :key="v"
            :x="AXIS_LEFT - 6"
            :y="y(v)"
            text-anchor="end"
            dominant-baseline="middle"
          >{{ formatNumber(v, locale) }}</text>
          <text
            v-for="tk in ticks"
            :key="tk.key"
            :x="tk.x"
            :y="height - 4"
            :text-anchor="tk.anchor"
          >{{ tk.label }}</text>
        </g>
        <rect
          v-if="current !== undefined"
          class="ui-state-chart-hover"
          :x="AXIS_LEFT + current * slot"
          :y="TOP"
          :width="slot"
          :height="plotHeight"
        />
        <g
          v-for="b in bars"
          :key="b.key"
        >
          <rect
            v-if="b.missing"
            class="ui-state-chart-gap"
            :x="b.x"
            :y="TOP + plotHeight + 3"
            :width="barWidth"
            height="3"
          />
          <path
            v-for="s in b.segs"
            :key="s.key"
            :class="`chart-state-${s.state}`"
            :d="s.d"
          />
        </g>
      </svg>
      <UiChartTip
        v-if="current !== undefined"
        :title="tipTitle"
        :rows="tipRows"
        :left="tipLeft"
        :width="width"
      />
      <p
        v-if="!hasValues"
        class="ui-state-chart-empty"
      >
        {{ t('ui.chart.empty') }}
      </p>
    </div>
    <p
      v-if="joined"
      class="ui-state-chart-note"
    >
      {{ t('ui.chart.statesWorst') }}
    </p>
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
    <UiTable
      v-if="asTable && hasValues"
      :columns="tableColumns"
      :rows="rows"
      :row-key="(r) => r.key ?? ''"
      :caption="label"
    />
  </figure>
</template>

<style scoped>
.ui-state-chart-head {
  display: flex;
  gap: var(--space-2);
  align-items: flex-start;
  justify-content: space-between;
  min-width: 0;
}

.ui-state-chart-switch {
  flex: none;
  margin-inline-start: auto;
}

.ui-state-chart {
  display: grid;
  gap: var(--space-2);
  min-width: 0;
  margin: 0;
  transition: opacity 0.2s;
}

.ui-state-chart-busy {
  opacity: 0.6;
}

.ui-state-chart-plot {
  position: relative;
  min-width: 0;
  border-radius: var(--radius-sm);
}

.ui-state-chart-plot:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.ui-state-chart-svg {
  display: block;
  width: 100%;
}

.ui-state-chart-grid line {
  stroke: var(--chart-grid);
  stroke-width: 1;
}

.ui-state-chart-axis {
  fill: var(--chart-axis);
  font-family: var(--font-sans);
  font-size: var(--text-xs);
  font-variant-numeric: tabular-nums;
}

.ui-state-chart-gap {
  fill: var(--chart-axis);
}

.ui-state-chart-hover {
  fill: var(--color-grey-tint);
}

.ui-state-chart-empty {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
  pointer-events: none;
}

.ui-state-chart-note {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

@media (prefers-reduced-motion: reduce) {
  .ui-state-chart {
    transition: none;
  }
}
</style>
