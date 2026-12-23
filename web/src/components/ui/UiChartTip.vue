<script setup lang="ts">
// The tooltip of a chart (D-174): the time on top, below it a row per series with its key and
// its value, the value strong. It stands beside the point it belongs to, on the side with more
// room, and never covers the line under the cursor. The chart shows it for the mouse, a tap
// and the arrow keys alike; screen readers hear it as it changes.
import { computed } from 'vue'

export interface ChartTipRow {
  key: string
  label: string
  value: string
  /** The class of the key, as in the legend of the chart. */
  swatch: string
}

const props = defineProps<{
  title: string
  rows: ChartTipRow[]
  /** Where the point lies in the plot, in CSS pixels from its left edge. */
  left: number
  /** The width of the plot, so that the tip turns to the side with more room. */
  width: number
}>()

const toLeft = computed(() => props.left > props.width / 2)
const place = computed(() => (toLeft.value ? { right: `${props.width - props.left + 12}px` } : { left: `${props.left + 12}px` }))
</script>

<template>
  <div
    class="ui-chart-tip"
    :style="place"
  >
    <p class="ui-chart-tip-title">
      {{ title }}
    </p>
    <ul class="ui-chart-tip-rows">
      <li
        v-for="r in rows"
        :key="r.key"
        :class="['ui-chart-tip-row', { 'ui-chart-tip-row-long': r.value.length > 12 }]"
      >
        <span
          :class="['ui-chart-tip-key', r.swatch]"
          aria-hidden="true"
        />
        <span class="ui-chart-tip-label">{{ r.label }}</span>
        <strong class="ui-chart-tip-value">{{ r.value }}</strong>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.ui-chart-tip {
  position: absolute;
  z-index: 2;
  top: var(--space-2);
  min-width: 10rem;
  max-width: min(20rem, 90%);
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface);
  box-shadow: var(--shadow-overlay);
  color: var(--color-text);
  font-size: var(--text-sm);
  pointer-events: none;
}

.ui-chart-tip-title {
  margin: 0 0 var(--space-1);
  color: var(--color-text-muted);
}

.ui-chart-tip-rows {
  display: grid;
  gap: var(--space-1);
  margin: 0;
  padding: 0;
  list-style: none;
}

/* Key, name and value on one line; a long value such as "1.6 GB on average, up to 1.8 GB"
   goes below the name, so that both keep their room. */
.ui-chart-tip-row {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  gap: 0 var(--space-2);
  align-items: center;
}

.ui-chart-tip-row-long {
  grid-template-columns: auto minmax(0, 1fr);
}

.ui-chart-tip-value {
  font-weight: var(--weight-strong);
  font-variant-numeric: tabular-nums;
  text-align: end;
}

.ui-chart-tip-row-long .ui-chart-tip-value {
  grid-column: 2;
  text-align: start;
}
</style>
