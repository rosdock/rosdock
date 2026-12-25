<script setup lang="ts">
// Settings of one host: where it runs (site, machine), how a person gets to it, the
// integrations for this host alone (D-158) and the thresholds of its metrics (D-174). They left the host page, which shows what the host
// does; the gear in its head leads here.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import { ApiError } from '../api'
import DNSResultsBox from '../components/DNSResultsBox.vue'
import HostAccess from '../components/HostAccess.vue'
import HostIntegrations from '../components/HostIntegrations.vue'
import HostPlacement from '../components/HostPlacement.vue'
import HostThresholds from '../components/HostThresholds.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import { on } from '../events'
import { errorText } from '../format'
import { getHost, type HostDetail } from '../hosts'
import { useText } from '../i18n'

const { t, te, locale } = useText()
const route = useRoute()
const name = computed(() => String(route.params.host ?? ''))
const host = ref<HostDetail | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)

async function load() {
  try {
    host.value = await getHost(name.value)
    error.value = null
    missing.value = false
  } catch (e) {
    missing.value = e instanceof ApiError && e.status === 404
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d: unknown) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === name.value) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(name, () => {
  host.value = null
  error.value = null
  missing.value = false
  void load()
})
const base = computed(() => `/hosts/${encodeURIComponent(name.value)}`)
</script>

<template>
  <section class="page host-settings">
    <UiPageHeader
      :title="t('host.settings.title')"
      variant="detail"
      icon="settings"
      :path="[{ label: t('nav.hosts'), to: '/hosts' }, { label: name, to: base }, { label: t('host.settings.title') }]"
    >
      {{ t('host.settings.intro', { name }) }}
    </UiPageHeader>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.host.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>

    <div
      v-if="host"
      class="host-settings-boxes"
    >
      <HostPlacement
        :host="host"
        @changed="load"
      />
      <HostAccess
        :host="host"
        @changed="load"
      />
      <HostIntegrations
        :host="host"
        @changed="load"
      />
      <DNSResultsBox
        v-if="host.integrations?.dns_results?.length"
        :results="host.integrations.dns_results"
        :intro="t('host.integrations.dnsResultsIntro')"
      />
      <HostThresholds :host="name" />
    </div>
  </section>
</template>

<style scoped>
.host-settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.host-settings-boxes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 24rem), 1fr));
  align-items: start;
  gap: var(--space-4);
}
</style>
