<script setup lang="ts">
// One host (prompt 6.18), built from the parts of the host page of the pattern page (D-106):
// head with state and age of the data, notices, number tiles, the tabs with containers,
// stacks, volumes, images, networks, routes, graph, IP plan and findings over the full width (wide tables need it),
// then the disk usage of Docker beside where the host runs and its system. Agents and the
// server's own host look the same; only an agent has a link to its agent page.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce, formatBytes, muted, tone } from '../agents'
import { ApiError } from '../api'
import HostAccess from '../components/HostAccess.vue'
import HostPlacement from '../components/HostPlacement.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiStat from '../components/ui/UiStat.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTabs, { type Tab } from '../components/ui/UiTabs.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { getHost, utcOffset, zoneOf, type HostDetail } from '../hosts'
import { useText } from '../i18n'
import { provideHostZone } from '../timezone'

const { t, te, locale } = useText()
const route = useRoute()
const name = computed(() => String(route.params.host ?? ''))
const host = ref<HostDetail | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
provideHostZone(computed(() => zoneOf(host.value)))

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
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  // The numbers count the findings too (D-122); they come a moment after the data.
  const changed = (d: unknown) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === name.value) {
      later()
    }
  }
  offs.push(on('host', changed), on('findings', changed), on('updates', later))
})
onBeforeUnmount(() => offs.forEach((off) => off()))
watch(name, () => {
  host.value = null
  error.value = null
  missing.value = false
  void load()
})

const n = (v: number) => formatNumber(v, locale.value)
const tones: Record<ReturnType<typeof tone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
const state = computed(() => {
  const h = host.value
  if (!h) {
    return ''
  }
  return muted(h) && h.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${h.reach}`)
})
const stale = computed(() => host.value && host.value.reach !== 'connected' && host.value.reach !== 'docker_missing')
const base = computed(() => `/hosts/${encodeURIComponent(name.value)}`)
/** The graph is no list: it keeps the space of a box. The IP plan brings parts of its own. */
const padded = computed(() => route.name === 'host-graph')

function findingState(c?: HostDetail['counts']): Tab['state'] {
  if (c?.errors) {
    return { tone: 'error', icon: 'error', label: t('findings.count.errors', { count: c.errors }) }
  }
  if (c?.warnings) {
    return { tone: 'warn', icon: 'warn', label: t('findings.count.warnings', { count: c.warnings }) }
  }
  return undefined
}

const tabs = computed<Tab[]>(() => {
  const c = host.value?.counts
  const count = (v?: number) => (v === undefined ? undefined : n(v))
  return [
    { to: base.value, label: t('host.tabs.containers'), count: count(c?.containers) },
    { to: `${base.value}/stacks`, label: t('host.tabs.stacks') },
    { to: `${base.value}/volumes`, label: t('host.tabs.volumes'), count: count(c?.volumes) },
    { to: `${base.value}/images`, label: t('host.tabs.images'), count: count(c?.images) },
    { to: `${base.value}/networks`, label: t('host.tabs.networks'), count: count(c?.networks) },
    // Only open routes show, as a state: a bare number would read as the number of routes.
    {
      to: `${base.value}/routes`,
      label: t('host.tabs.routes'),
      state: c?.open_routes ? { tone: 'error', icon: 'unlock', label: t('hosts.openCount', { count: c.open_routes }) } : undefined,
    },
    { to: `${base.value}/graph`, label: t('host.tabs.graph') },
    { to: `${base.value}/ip-plan`, label: t('host.tabs.ipPlan') },
    // Findings show as a state: errors, else warnings; hints alone need no attention.
    { to: `${base.value}/findings`, label: t('host.tabs.findings'), state: findingState(c) },
  ]
})

const usageColumns = computed<Column[]>(() => [
  { key: 'kind', label: t('host.usage.kind') },
  { key: 'count', label: t('host.usage.count') },
  { key: 'size', label: t('host.usage.size'), align: 'end', mono: true },
  { key: 'reclaimable', label: t('host.usage.reclaimable'), align: 'end', mono: true },
])
const usage = computed(() => {
  const u = host.value?.disk_usage
  if (!u) {
    return []
  }
  return (['images', 'containers', 'volumes', 'build_cache'] as const).map((key) => ({
    key,
    kind: t(`host.usage.${key}`),
    count: t('host.usage.active', { active: n(u[key].active), count: n(u[key].count) }),
    size: formatBytes(u[key].size_bytes, locale.value),
    reclaimable: formatBytes(u[key].reclaimable_bytes, locale.value),
  }))
})

const system = computed<Fact[]>(() => {
  const h = host.value?.host
  if (!h) {
    return []
  }
  return [
    { key: 'os', label: t('agent.os'), value: h.operating_system },
    { key: 'docker', label: t('agent.docker'), value: h.docker_version, mono: true },
    { key: 'resources', label: t('agent.resources'), value: `${t('agent.cpus', { count: h.cpus })} · ${formatBytes(h.memory_bytes, locale.value)}` },
    { key: 'clock', label: t('host.clock') },
  ]
})
const technical = computed<Fact[]>(() => {
  const h = host.value?.host
  if (!h) {
    return []
  }
  return [
    { key: 'hostname', label: t('agent.hostName'), value: h.name, mono: true },
    { key: 'kernel', label: t('host.system.kernel'), value: [h.kernel_version, h.architecture].filter(Boolean).join(' · '), mono: true },
    { key: 'api', label: t('host.system.api'), value: h.api_version, mono: true },
    { key: 'driver', label: t('host.system.driver'), value: h.storage_driver, mono: true },
  ]
})
</script>

<template>
  <section class="page host">
    <UiPageHeader
      :title="name"
      variant="detail"
      icon="box"
      :path="[{ label: t('nav.hosts'), to: '/hosts' }, { label: name }]"
    >
      <template
        v-if="host"
        #status
      >
        <UiBadge
          :tone="tones[tone(host)]"
          :label="state"
        />
        <UiBadge
          v-if="host.own"
          tone="info"
          icon="server"
          :label="t('host.own')"
        />
      </template>
      <template
        v-if="host?.collected"
        #default
      >
        {{ t('host.collected') }}: <TimeText :iso="host.collected" />
        <UiBadge
          v-if="stale"
          tone="warn"
          variant="plain"
          :label="t('agent.stale')"
        />
      </template>
      <template
        v-if="host && !host.own"
        #actions
      >
        <UiButton :to="`/agents/${encodeURIComponent(name)}`">
          {{ t('host.agentPage') }}
        </UiButton>
      </template>
    </UiPageHeader>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.host.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>

    <template v-if="host">
      <UiNotice v-if="host.own">
        {{ t('host.ownHint') }}
      </UiNotice>
      <UiNotice
        v-if="host.reach === 'docker_missing'"
        tone="warn"
      >
        {{ t('host.dockerMissing') }}
      </UiNotice>
      <UiNotice v-if="!host.host">
        {{ t('host.noData') }}
      </UiNotice>

      <div
        v-if="host.host"
        class="host-stats"
      >
        <UiStat
          icon="box"
          :tone="host.counts.unhealthy ? 'amber' : 'navy'"
          :value="n(host.counts.running)"
          :of="n(host.counts.containers)"
          :label="t('host.stats.running')"
          :to="base"
        />
        <UiStat
          icon="key"
          :value="n(host.counts.sockets ?? 0)"
          :label="t('host.stats.sockets')"
          :to="{ path: base, query: { socket: 'true' } }"
        />
        <UiStat
          icon="layers"
          tone="blue"
          :value="n(host.counts.images)"
          :label="t('host.stats.images', { orphaned: host.counts.orphaned_images })"
          :to="`${base}/images`"
        />
        <UiStat
          icon="database"
          :tone="host.counts.orphaned_volumes ? 'amber' : 'navy'"
          :value="n(host.counts.volumes)"
          :label="t('host.stats.volumes', { orphaned: host.counts.orphaned_volumes })"
          :to="`${base}/volumes`"
        />
        <UiStat
          icon="network"
          :value="n(host.counts.networks)"
          :label="t('host.stats.networks', { empty: host.counts.empty_networks })"
          :to="`${base}/networks`"
        />
        <UiStat
          icon="refresh"
          :tone="host.counts.updates || host.counts.pulled ? 'amber' : host.counts.upgrades ? 'blue' : 'green'"
          :value="n((host.counts.updates ?? 0) + (host.counts.pulled ?? 0))"
          :label="t('host.stats.updates', { upgrades: host.counts.upgrades ?? 0 })"
          :to="{ path: '/updates', query: { host: name } }"
        />
      </div>

      <UiBox flush>
        <UiTabs
          :tabs="tabs"
          :label="t('host.tabs.label')"
        />
        <div :class="['host-tab', { 'host-tab-padded': padded }]">
          <RouterView />
        </div>
      </UiBox>

      <div class="host-columns">
        <UiBox
          v-if="usage.length"
          class="host-usage"
          flush
          :title="t('host.usage.title')"
        >
          <template #intro>
            {{ t('host.usage.hint') }} <TimeText :iso="host.disk_usage?.collected" />
          </template>
          <UiTable
            :columns="usageColumns"
            :rows="usage"
            :row-key="(r) => r.key"
            :caption="t('host.usage.title')"
          />
        </UiBox>

        <div class="host-side">
          <HostPlacement
            :host="host"
            @changed="load"
          />
          <HostAccess
            :host="host"
            @changed="load"
          />
          <UiBox
            v-if="host.host"
            :title="t('host.system.title')"
          >
            <UiFacts :facts="system">
              <template #clock>
                <TimeText :iso="host.host.system_time" />
                <span
                  v-if="utcOffset(host.host.system_time)"
                  class="quiet"
                > · {{ t('host.offset', { offset: utcOffset(host.host.system_time) }) }}</span>
              </template>
            </UiFacts>
            <UiDetails :summary="t('host.system.details')">
              <UiFacts :facts="technical" />
            </UiDetails>
          </UiBox>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped>
.host {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.host-stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11.5rem, 1fr));
  gap: var(--space-3);
}

@media (max-width: 639.98px) {
  .host-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.host-columns {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--space-4);
}

.host-usage {
  flex: 2 1 34rem;
}

/* Beside the disk usage one box below the other; alone, side by side. */
.host-side {
  display: grid;
  flex: 1 1 20rem;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr));
  gap: var(--space-4);
  min-width: 0;
}

/* The views of the tabs sit in a box without padding: lists from edge to edge, notices of the
   view with their own space (filter bar and page buttons take theirs with "inset"). */
.host-tab:not(.host-tab-padded) > :deep(* > .ui-notice) {
  margin: var(--space-3) var(--space-4);
}

.host-tab-padded {
  padding: var(--space-3) var(--space-4) var(--space-4);
}
</style>
