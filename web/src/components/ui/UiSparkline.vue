<script setup lang="ts">
// A small line of the last values (D-174), for the host list and the overview: our own SVG,
// light enough for a hundred rows, without axes. A 2px line in the first colour of the charts,
// broken where nothing was measured, and a dot on the newest value. The axis starts at 0, so
// that a flat line on a small value does not look like a full one; with `max` (100 for a share)
// all rows share the same scale. The line is a picture with a name (`label`, such as "CPU over
// the last 24 hours"); the number beside it, which the page shows, says the value. With `area`
// the space below the line is filled lightly, so that a taller line reads as an amount at a glance.
import { computed } from 'vue'
import { segments } from '../../charts'
import '../../design/charts.css'

const props = withDefaults(
  defineProps<{
    values: (number | null)[]
    label: string
    /** The top of the scale; else the highest value. */
    max?: number
    width?: number
    height?: number
    /** Fill the space below the line. */
    area?: boolean
  }>(),
  { max: undefined, width: 96, height: 24, area: false },
)

/** Room for the dot at the end and the width of the line. */
const PAD = 4

const top = computed(() => props.max ?? Math.max(0, ...props.values.filter((v): v is number => v !== null && Number.isFinite(v))))
const x = (i: number) => PAD + (props.values.length > 1 ? (i / (props.values.length - 1)) * (props.width - 2 * PAD) : (props.width - 2 * PAD) / 2)
const y = (v: number) => {
  const h = props.height - 2 * PAD
  return PAD + h - (top.value > 0 ? (Math.min(v, top.value) / top.value) * h : 0)
}

const lines = computed(() =>
  segments(props.values).map((s) => ({
    key: s.start,
    points: s.values.map((v, j) => `${x(s.start + j).toFixed(1)},${y(v).toFixed(1)}`).join(' '),
    // The line, then down to the axis at its end and back to the axis at its start.
    area: `${s.values.map((v, j) => `${x(s.start + j).toFixed(1)},${y(v).toFixed(1)}`).join(' ')} ${x(s.start + s.values.length - 1).toFixed(1)},${y(0).toFixed(1)} ${x(s.start).toFixed(1)},${y(0).toFixed(1)}`,
    alone: s.values.length === 1,
  })),
)

/** The newest value, if the last time has one. */
const end = computed(() => {
  const i = props.values.length - 1
  const v = props.values[i]
  return v === null || v === undefined || !Number.isFinite(v) ? undefined : { x: x(i), y: y(v) }
})
</script>

<template>
  <svg
    class="ui-sparkline"
    :width="width"
    :height="height"
    :viewBox="`0 0 ${width} ${height}`"
    role="img"
    :aria-label="label"
    focusable="false"
  >
    <template
      v-for="l in lines"
      :key="l.key"
    >
      <polygon
        v-if="area && !l.alone"
        class="ui-sparkline-area"
        :points="l.area"
      />
      <polyline
        v-if="!l.alone"
        class="ui-sparkline-line"
        :points="l.points"
      />
      <circle
        v-else
        class="ui-sparkline-point"
        :cx="l.points.split(',')[0]"
        :cy="l.points.split(',')[1]"
        r="2"
      />
    </template>
    <circle
      v-if="end"
      class="ui-sparkline-end"
      :cx="end.x"
      :cy="end.y"
      r="3"
    />
  </svg>
</template>

<style scoped>
.ui-sparkline {
  display: block;
  flex: none;
  overflow: visible;
}

.ui-sparkline-line {
  fill: none;
  stroke: var(--chart-1);
  stroke-linecap: round;
  stroke-linejoin: round;
  stroke-width: 2;
}

.ui-sparkline-area {
  fill: color-mix(in srgb, var(--chart-1) 22%, transparent);
  stroke: none;
}

.ui-sparkline-point {
  fill: var(--chart-1);
}

/* The newest value: a dot ringed in the surface, so that it stands out of the line. */
.ui-sparkline-end {
  fill: var(--chart-1);
  stroke: var(--color-surface);
  stroke-width: 2;
}
</style>
