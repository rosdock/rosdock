<script setup lang="ts">
// The thresholds of the metrics of one host (D-174, step 6b), on the settings page of the host.
// The box is kept when the route goes to another host: the thresholds remember the host they
// belong to, a late answer for the host before is dropped, and the form shows only with the
// thresholds of this host, so that it never writes those of one host into the file of another.
import { computed, onMounted, ref, watch } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getHostThresholds, type ThresholdSettingsPage } from '../thresholds'
import ThresholdSettingsForm from './ThresholdSettingsForm.vue'
import UiBox from './ui/UiBox.vue'
import UiNotice from './ui/UiNotice.vue'

const props = defineProps<{ host: string }>()

const { t, te, locale } = useText()

const thresholds = ref<{ host: string; page: ThresholdSettingsPage } | null>(null)
const error = ref<unknown>(null)
let asked = 0
async function load() {
  const n = ++asked
  const name = props.host
  try {
    const page = await getHostThresholds(name)
    if (n === asked) {
      thresholds.value = { host: name, page }
      error.value = null
    }
  } catch (e) {
    if (n === asked) {
      error.value = e
    }
  }
}
onMounted(load)
watch(
  () => props.host,
  () => {
    thresholds.value = null
    error.value = null
    void load()
  },
)
const shown = computed(() => (thresholds.value?.host === props.host ? thresholds.value : null))
</script>

<template>
  <UiBox
    class="host-thresholds"
    :title="t('thresholdSettings.hostTitle')"
  >
    <template #intro>
      {{ t('thresholdSettings.hostIntro') }}
    </template>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="shown?.page.problem"
      tone="warn"
    >
      {{ t('agents.settingsProblem', { path: shown.page.problem.path, message: shown.page.problem.message }) }}
    </UiNotice>
    <ThresholdSettingsForm
      v-if="shown"
      :key="shown.host"
      level="agent"
      :name="shown.host"
      :levels="shown.page"
      @saved="load"
    />
  </UiBox>
</template>

<style scoped>
/* The form is a wide table: the box takes the whole width of the grid of the page. */
.host-thresholds {
  grid-column: 1 / -1;
}
</style>
