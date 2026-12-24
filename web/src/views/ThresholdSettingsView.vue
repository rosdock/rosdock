<script setup lang="ts">
// Settings "Thresholds of the metrics" (D-174, step 6b): from when the usage of a host makes a
// finding, for all hosts, the key metrics of /_rosdock.yml. A site and a host can replace each
// threshold on their own pages.
import { computed, onMounted, ref } from 'vue'
import ThresholdSettingsForm from '../components/ThresholdSettingsForm.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getThresholdSettings, type ThresholdSettingsPage } from '../thresholds'

const { t, te, locale } = useText()
const loaded = ref<ThresholdSettingsPage | null>(null)
const loadError = ref<unknown>(null)
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }, { label: t('thresholdSettings.title') }])

async function load() {
  try {
    loaded.value = await getThresholdSettings()
    loadError.value = null
  } catch (e) {
    loadError.value = e
  }
}
onMounted(load)
</script>

<template>
  <section class="page threshold-settings">
    <UiPageHeader
      :title="t('thresholdSettings.title')"
      :path="path"
    >
      {{ t('thresholdSettings.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="loadError"
      tone="error"
      role="alert"
    >
      {{ errorText(loadError, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="loaded?.problem"
      tone="warn"
    >
      {{ t('agents.settingsProblem', { path: loaded.problem.path, message: loaded.problem.message }) }}
    </UiNotice>
    <UiBox
      v-if="loaded"
      :title="t('thresholdSettings.allHosts')"
    >
      <ThresholdSettingsForm
        level="global"
        :levels="loaded"
        @saved="load"
      />
    </UiBox>
  </section>
</template>

<style scoped>
.threshold-settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
