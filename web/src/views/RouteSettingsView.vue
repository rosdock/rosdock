<script setup lang="ts">
// Settings "Routes and internet" (D-117): internet access, VPN ranges and login services of
// one's own for all hosts, the keys internet, vpn_cidrs and auth_providers of /_rosdock.yml.
// A site and a host can replace them on their own pages.
import { computed, onMounted, ref } from 'vue'
import RouteSettingsForm from '../components/RouteSettingsForm.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getRouteSettings, type RouteSettingsPage } from '../routes'

const { t, te, locale } = useText()
const loaded = ref<RouteSettingsPage | null>(null)
const loadError = ref<unknown>(null)
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }, { label: t('routeSettings.title') }])

async function load() {
  try {
    loaded.value = await getRouteSettings()
    loadError.value = null
  } catch (e) {
    loadError.value = e
  }
}
onMounted(load)
</script>

<template>
  <section class="page route-settings">
    <UiPageHeader
      :title="t('routeSettings.title')"
      :path="path"
    >
      {{ t('routeSettings.intro') }}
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
      :title="t('routeSettings.allHosts')"
    >
      <RouteSettingsForm
        level="global"
        :levels="loaded"
        @saved="load"
      />
    </UiBox>
  </section>
</template>

<style scoped>
.route-settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
