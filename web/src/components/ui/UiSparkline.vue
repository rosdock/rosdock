<script setup lang="ts">
// A small line of the last values (D-174), for the host list and the overview: our own SVG,
// light enough for a hundred rows, without axes. A 2px line in the first colour of the charts,
// broken where nothing was measured, and a dot on the newest value. The axis starts at 0, so
// that a flat line on a small value does not look like a full one; with `max` (100 for a share)
// all rows share the same scale. The line is a picture with a name (`label`, such as "CPU over
// the last 24 hours"); the number beside it, which the page shows, says the value.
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
  }>(),
  { max: undefined, width: 96, height: 24 },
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
