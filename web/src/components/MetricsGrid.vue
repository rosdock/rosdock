<script setup lang="ts">
// The charts of a page of metrics (6.22, D-174): one per row on a phone, two side by side on a
// wide screen. Each has its heading; a range dragged across one, or a swipe, goes to the page.
import type { StatePoint } from '../charts'
import type { Chart } from '../metrics'
import UiStateChart from './ui/UiStateChart.vue'
import UiTimeChart from './ui/UiTimeChart.vue'

withDefaults(
  defineProps<{
    charts: Chart[]
    /** The times of the values, in Unix seconds. */
    x: number[]
    from: number
    to: number
    busy?: boolean
    /** The states of the containers per minute; none: no chart of states. */
    states?: StatePoint[]
    statesTitle?: string
    /** The level of the headings. */
    level?: 3 | 4
  }>(),
  { busy: false, states: undefined, statesTitle: '', level: 3 },
)

defineEmits<{
  select: [range: { from: number; to: number }]
  shift: [dir: -1 | 1]
}>()
</script>

<template>
  <div class="metrics-grid">
    <section
      v-for="c in charts"
      :key="c.key"
      class="metrics-chart"
      :data-chart="c.key"
    >
      <component
        :is="`h${level}`"
        class="metrics-chart-title"
      >
        {{ c.title }}
      </component>
      <UiTimeChart
        :x="x"
        :series="c.series"
        :limits="c.limits"
        :unit="c.unit"
        :from="from"
        :to="to"
        :label="c.title"
        :busy="busy"
        :height="180"
        @select="(r) => $emit('select', r)"
        @shift="(d) => $emit('shift', d)"
      />
    </section>
    <section
      v-if="states"
      class="metrics-chart"
      data-chart="states"
    >
      <component
        :is="`h${level}`"
        class="metrics-chart-title"
      >
        {{ statesTitle }}
      </component>
      <UiStateChart
        :points="states"
        :from="from"
        :to="to"
        :label="statesTitle"
        :busy="busy"
      />
    </section>
  </div>
</template>

<style scoped>
.metrics-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--space-6) var(--space-5);
}

@media (min-width: 1024px) {
  .metrics-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.metrics-chart {
  min-width: 0;
}

.metrics-chart-title {
  margin: 0 0 var(--space-2);
  font-size: var(--text-md);
  font-weight: var(--weight-strong);
}
</style>
