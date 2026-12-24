<script setup lang="ts">
// The tab "Auslastung" of a host (6.22, D-174): what its containers use over a range, the
// states of the containers per minute and the space Docker takes; below, folded, what rosdock
// itself uses on the host. All from the server, never asked of the agent.
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { custom } from '../charts'
import MetricsGrid from '../components/MetricsGrid.vue'
import ThresholdSettingsForm from '../components/ThresholdSettingsForm.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiRangePicker from '../components/ui/UiRangePicker.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { agentCharts, getHostMetrics, hostCharts, statePoints, useMetrics } from '../metrics'
import { getHostThresholds, type ThresholdSettingsPage } from '../thresholds'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { range, data, error, busy, cut, oldest, span } = useMetrics(host, (from, to) => getHostMetrics(host.value, from, to))
const picker = ref<InstanceType<typeof UiRangePicker>>()

const x = computed(() => data.value?.host.t ?? [])
const charts = computed(() => (data.value ? hostCharts(data.value.host, t) : []))
const own = computed(() => (data.value ? agentCharts(data.value.host, t) : []))
const states = computed(() => (data.value?.states ? statePoints(data.value.states) : undefined))

// The thresholds of the host (D-174, step 6b), folded below the charts.
// The page is kept when the route goes to another host: the thresholds remember the host they
// belong to, a late answer for the host before is dropped, and the form shows only with the
// thresholds of this host, so that it never writes those of one host into the file of another.
const thresholds = ref<{ host: string; page: ThresholdSettingsPage } | null>(null)
const thresholdsError = ref<unknown>(null)
let asked = 0
async function loadThresholds() {
  const n = ++asked
  const name = host.value
  try {
    const page = await getHostThresholds(name)
    if (n === asked) {
      thresholds.value = { host: name, page }
      thresholdsError.value = null
    }
  } catch (e) {
    if (n === asked) {
      thresholdsError.value = e
    }
  }
}
onMounted(loadThresholds)
watch(host, () => {
  thresholds.value = null
  thresholdsError.value = null
  void loadThresholds()
})
const shownThresholds = computed(() => (thresholds.value?.host === host.value ? thresholds.value : null))

function select(r: { from: number; to: number }) {
  range.value = custom(r.from, r.to, Math.floor(Date.now() / 1000), oldest.value) ?? range.value
}
</script>

<template>
  <section class="host-metrics">
    <h2 class="visually-hidden">
      {{ t('host.tabs.metrics') }}
    </h2>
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
      class="host-metrics-missing"
    >
      {{ t('metrics.cut') }}
    </p>
    <template v-if="data">
      <MetricsGrid
        :charts="charts"
        :x="x"
        :from="span.from"
        :to="span.to"
        :busy="busy"
        :states="states"
        :states-title="t('metrics.host.states')"
        @select="select"
        @shift="(d) => picker?.move(d)"
      />
      <p
        v-if="!states"
        class="host-metrics-missing"
      >
        {{ t('metrics.host.statesTooLong') }}
      </p>
      <p class="host-metrics-missing">
        {{ t('metrics.host.notMeasured') }}
      </p>
      <UiDetails :summary="t('metrics.agent.title')">
        <p class="host-metrics-hint">
          {{ t('metrics.agent.hint') }}
        </p>
        <MetricsGrid
          :charts="own"
          :x="x"
          :from="span.from"
          :to="span.to"
          :busy="busy"
          :level="4"
          @select="select"
          @shift="(d) => picker?.move(d)"
        />
      </UiDetails>
    </template>
    <UiDetails :summary="t('thresholdSettings.editHost')">
      <UiNotice
        v-if="thresholdsError"
        tone="error"
        role="alert"
      >
        {{ errorText(thresholdsError, t, te, locale) }}
      </UiNotice>
      <UiNotice
        v-if="shownThresholds?.page.problem"
        tone="warn"
      >
        {{ t('agents.settingsProblem', { path: shownThresholds.page.problem.path, message: shownThresholds.page.problem.message }) }}
      </UiNotice>
      <ThresholdSettingsForm
        v-if="shownThresholds"
        :key="shownThresholds.host"
        level="agent"
        :name="shownThresholds.host"
        :levels="shownThresholds.page"
        @saved="loadThresholds"
      />
    </UiDetails>
  </section>
</template>

<style scoped>
.host-metrics {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
  padding: var(--space-4);
}

.host-metrics-missing,
.host-metrics-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.host-metrics-hint {
  margin-bottom: var(--space-4);
}
</style>
