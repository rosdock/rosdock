<script setup lang="ts">
// What a container uses over a range (6.22, D-174): CPU, memory with its limit, reads and
// writes, network and processes, as 5-minute means with their peaks. The values go with the
// name of the container, across new containers of the same name.
import { computed, ref } from 'vue'
import { custom } from '../charts'
import { errorText } from '../format'
import { useText } from '../i18n'
import { containerCharts, getContainerMetrics, useMetrics } from '../metrics'
import MetricsGrid from './MetricsGrid.vue'
import UiBox from './ui/UiBox.vue'
import UiNotice from './ui/UiNotice.vue'
import UiRangePicker from './ui/UiRangePicker.vue'

const props = defineProps<{ host: string; container: string }>()

const { t, te, locale } = useText()
const key = computed(() => `${props.host}/${props.container}`)
const { range, data, error, busy, cut, oldest, span } = useMetrics(key, (from, to) => getContainerMetrics(props.host, props.container, from, to))
const picker = ref<InstanceType<typeof UiRangePicker>>()
const charts = computed(() => (data.value ? containerCharts(data.value.container, t) : []))

function select(r: { from: number; to: number }) {
  range.value = custom(r.from, r.to, Math.floor(Date.now() / 1000), oldest.value) ?? range.value
}
</script>

<template>
  <UiBox
    class="container-metrics"
    :title="t('metrics.container.title')"
  >
    <div class="container-metrics-body">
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
        class="container-metrics-hint"
      >
        {{ t('metrics.cut') }}
      </p>
      <p class="container-metrics-hint">
        {{ t('metrics.container.hint') }}
      </p>
      <MetricsGrid
        v-if="data"
        :charts="charts"
        :x="data.container.t"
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
.container-metrics-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.container-metrics-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
