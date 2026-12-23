<script setup lang="ts">
// What rosdock itself uses on a host (6.22, D-174): the CPU and memory of the agent, how long
// a round of measuring takes and the size of its buffer. The tab "Auslastung" of the host shows
// the same, folded, below the values of the containers.
import { computed, ref } from 'vue'
import { custom } from '../charts'
import { errorText } from '../format'
import { useText } from '../i18n'
import { agentCharts, getHostMetrics, useMetrics } from '../metrics'
import MetricsGrid from './MetricsGrid.vue'
import UiBox from './ui/UiBox.vue'
import UiNotice from './ui/UiNotice.vue'
import UiRangePicker from './ui/UiRangePicker.vue'

const props = defineProps<{ host: string }>()

const { t, te, locale } = useText()
const key = computed(() => props.host)
const { range, data, error, busy, cut, oldest, span } = useMetrics(key, (from, to) => getHostMetrics(props.host, from, to))
const picker = ref<InstanceType<typeof UiRangePicker>>()
const charts = computed(() => (data.value ? agentCharts(data.value.host, t) : []))

function select(r: { from: number; to: number }) {
  range.value = custom(r.from, r.to, Math.floor(Date.now() / 1000), oldest.value) ?? range.value
}
</script>

<template>
  <UiBox
    class="agent-metrics"
    :title="t('metrics.agent.title')"
  >
    <div class="agent-metrics-body">
      <p class="agent-metrics-hint">
        {{ t('metrics.agent.hint') }}
      </p>
      <UiRangePicker
        ref="picker"
        v-model="range"
        :oldest="oldest"
      />
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ errorText(error, t, te, locale) }}
      </UiNotice>
      <p
        v-if="cut"
        class="agent-metrics-hint"
      >
        {{ t('metrics.cut') }}
      </p>
      <MetricsGrid
        v-if="data"
        :charts="charts"
        :x="data.host.t"
        :from="span.from"
        :to="span.to"
        :busy="busy"
        @select="select"
        @shift="(d) => picker?.move(d)"
      />
    </div>
  </UiBox>
</template>

<style scoped>
.agent-metrics-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.agent-metrics-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
