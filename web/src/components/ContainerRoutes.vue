<script setup lang="ts">
// The routes of one container on its page (D-123): the ways in that lead to it and, for a
// reverse proxy, the routes through it. Nothing is shown for a container without routes.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { debounce } from '../agents'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getRoutes, type RoutesPage } from '../routes'
import ContainerIntegrations from './ContainerIntegrations.vue'
import RouteTable from './RouteTable.vue'
import UiBox from './ui/UiBox.vue'
import UiNotice from './ui/UiNotice.vue'

const props = defineProps<{ host: string; container: string }>()
const { t, te, locale } = useText()
const page = ref<RoutesPage | null>(null)
const error = ref<unknown>(null)

let gone = false // set when the page is left: a request still running must not write any more
async function load() {
  const host = props.host
  const container = props.container
  try {
    const next = await getRoutes(host, container)
    if (gone || host !== props.host || container !== props.container) {
      return // a slower answer for a container that is no longer shown
    }
    page.value = next
    error.value = null
  } catch (e) {
    if (!gone && host === props.host && container === props.container) {
      error.value = e
    }
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === props.host) {
      later()
    }
  })
})
onBeforeUnmount(() => {
  gone = true
  off?.()
})
watch(
  () => [props.host, props.container],
  () => {
    page.value = null
    error.value = null // the error belonged to the container shown before
    void load()
  },
)

const toIt = computed(() => (page.value?.routes ?? []).filter((r) => r.target.container === props.container))
const through = computed(() => (page.value?.routes ?? []).filter((r) => r.proxy === props.container))
const isProxy = computed(() => through.value.length > 0)
</script>

<template>
  <UiNotice
    v-if="error"
    tone="error"
    role="alert"
  >
    {{ errorText(error, t, te, locale) }}
  </UiNotice>
  <UiBox
    v-if="toIt.length"
    flush
    :title="t('routes.toContainer')"
  >
    <RouteTable
      :host="host"
      :routes="toIt"
      :caption="t('routes.toContainer')"
    />
  </UiBox>
  <UiBox
    v-if="isProxy"
    flush
    :title="t('routes.throughContainer')"
  >
    <RouteTable
      :host="host"
      :routes="through"
      :caption="t('routes.throughContainer')"
      no-proxy
    />
  </UiBox>
  <ContainerIntegrations
    v-if="page"
    :host="host"
    :sleeper="page.sleepers?.[0]"
    :dns="page.dns"
    :dns-check="page.dns_check"
  />
</template>
