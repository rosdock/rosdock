<script setup lang="ts">
// The routes of a host (prompt 6.15, D-123): how the host is reached from the internet, its
// reverse proxies with what rosdock could read of them, and every route with address, target,
// reach, protection and source. A tab of the host page.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { debounce } from '../agents'
import RouteSettingsForm from '../components/RouteSettingsForm.vue'
import RouteTable from '../components/RouteTable.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { useText } from '../i18n'
import { address, getRoutes, targetText, type Proxy, type Route, type RoutesPage } from '../routes'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<RoutesPage | null>(null)
const error = ref<unknown>(null)

async function load() {
  try {
    page.value = await getRoutes(host.value)
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(host, () => {
  page.value = null
  void load()
})

const n = (v: number) => formatNumber(v, locale.value)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`
const codeText = (code: string) => (te(`routes.codes.${code}`) ? t(`routes.codes.${code}`) : code)

// The counts of 6.15: open apart from own login and public.
const summary = computed(() => {
  const c = page.value?.counts
  if (!c) {
    return ''
  }
  const parts: string[] = []
  for (const [key, v] of [
    ['open', c.open],
    ['app-login', c.app_login],
    ['public', c.public],
    ['protected', c.protected],
    ['custom', c.custom],
  ] as const) {
    if (v) {
      parts.push(`${n(v)} ${t(`routes.state.${key}`)}`)
    }
  }
  return parts.join(' · ')
})

// Filters, in the browser: a host has hundreds of routes at most.
const q = ref('')
const state = ref('')
const stateOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...(['open', 'custom', 'app-login', 'public', 'protected', 'redirect', 'catch-all'] as const).map((s) => ({ value: s, label: t(`routes.state.${s}`) })),
])
const shown = computed<Route[]>(() => {
  const needle = q.value.trim().toLowerCase()
  return (page.value?.routes ?? []).filter(
    (r) =>
      (!state.value || r.state === state.value) &&
      (!needle || [...address(r), targetText(r), r.proxy, r.name ?? ''].some((s) => s.toLowerCase().includes(needle))),
  )
})

const proxyColumns = computed<Column[]>(() => [
  { key: 'container', label: t('routes.proxy') },
  { key: 'kind', label: t('routes.kind') },
  { key: 'listeners', label: t('routes.entrypoints') },
  { key: 'files', label: t('routes.files') },
])
const kindName = (p: Proxy) => (te(`routes.kinds.${p.kind}`) ? t(`routes.kinds.${p.kind}`) : p.kind)
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.routes') }}
    </h2>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiBox
        part
        :title="t('routes.internet')"
        :level="3"
      >
        <p class="internet">
          <span>{{ t(`routes.inbound.${page.internet.inbound}`) }}</span>
          <span>{{ t(`routes.outbound.${page.internet.outbound}`) }}</span>
        </p>
        <p
          v-if="!page.internet.inbound_set"
          class="quiet"
        >
          {{ t('routes.inboundDefault') }}
        </p>
        <UiDetails :summary="t('routeSettings.editHost')">
          <RouteSettingsForm
            level="agent"
            :name="host"
            :levels="page.levels"
            @saved="load"
          />
        </UiDetails>
      </UiBox>
      <UiBox
        part
        :title="t('routes.proxies')"
        :level="3"
      >
        <UiEmpty
          v-if="page.proxies.length === 0"
          icon="network"
          :title="t('routes.noProxy')"
          :level="2"
        >
          {{ t('routes.noProxyText') }}
        </UiEmpty>
        <UiTable
          v-else
          :columns="proxyColumns"
          :rows="page.proxies"
          :row-key="(p) => p.container"
          :caption="t('routes.proxies')"
        >
          <template #cell-container="{ row }">
            <RouterLink :to="containerLink(row.container)">
              {{ row.container }}
            </RouterLink>
          </template>
          <template #cell-kind="{ row }">
            {{ kindName(row) }}<span
              v-if="row.from_settings"
              class="quiet"
            > · {{ t('routes.fromSettings') }}</span>
            <span
              v-if="row.not_evaluated"
              class="block"
            >
              <UiBadge
                tone="quiet"
                variant="plain"
                icon="help"
                :label="codeText(row.not_evaluated)"
              />
            </span>
          </template>
          <template #cell-listeners="{ row }">
            <span
              v-if="row.listeners?.length"
              class="lines"
            >
              <span
                v-for="l in row.listeners"
                :key="l.name"
              ><code>{{ l.name }}</code><span v-if="l.port">:{{ l.port }}</span> · {{ t(`routes.exp.${l.exposure}`) }}<span
                v-if="l.from_settings"
                class="quiet"
              > · {{ t('routes.fromSettings') }}</span></span>
            </span>
            <span v-else>–</span>
          </template>
          <template #cell-files="{ row }">
            <span
              v-if="row.files?.length"
              class="lines"
            >
              <span
                v-for="f in row.files"
                :key="f.mount"
              ><code>{{ f.mount }}</code> · <template v-if="f.read">{{ t('routes.fileRead', { path: f.path }) }}</template><template v-else>{{ codeText(f.note ?? 'file.missing') }}</template></span>
            </span>
            <span v-else>–</span>
          </template>
        </UiTable>
      </UiBox>
      <UiBox
        part
        :title="t('routes.title')"
        :meta="summary"
        :level="3"
      >
        <UiFilterBar
          role="search"
          :aria-label="t('list.search')"
        >
          <UiTextField
            v-model="q"
            type="search"
            :label="t('list.search')"
            autocomplete="off"
          />
          <UiSelectField
            v-model="state"
            :label="t('routes.protection')"
            :options="stateOptions"
          />
        </UiFilterBar>
        <RouteTable
          :host="host"
          :routes="shown"
          :caption="t('routes.title')"
        />
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.internet {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  margin: 0;
}

.quiet {
  color: var(--color-text-muted);
}

.block {
  display: block;
}

.lines {
  display: inline-flex;
  flex-direction: column;
}
</style>
