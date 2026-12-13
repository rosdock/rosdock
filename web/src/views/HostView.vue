<script setup lang="ts">
// One host (prompt 6.18): what Docker tells about it, the disk usage of Docker, and its
// containers, volumes, images and networks on their own tabs. Agents and the server's own
// host look the same; only an agent has a link to its agent page.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce, formatBytes, muted, tone } from '../agents'
import { ApiError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import HostPlacement from '../components/HostPlacement.vue'
import TimeText from '../components/TimeText.vue'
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
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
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

const state = computed(() => {
  const h = host.value
  if (!h) {
    return ''
  }
  return muted(h) && h.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${h.reach}`)
})
const stale = computed(() => host.value && host.value.reach !== 'connected' && host.value.reach !== 'docker_missing')
const base = computed(() => `/hosts/${encodeURIComponent(name.value)}`)
const tabs = computed(() => {
  const c = host.value?.counts
  return [
    { to: base.value, label: t('host.tabs.containers'), count: c?.containers },
    { to: `${base.value}/volumes`, label: t('host.tabs.volumes'), count: c?.volumes },
    { to: `${base.value}/images`, label: t('host.tabs.images'), count: c?.images },
    { to: `${base.value}/networks`, label: t('host.tabs.networks'), count: c?.networks },
    { to: `${base.value}/graph`, label: t('host.tabs.graph') },
    { to: `${base.value}/ip-plan`, label: t('host.tabs.ipPlan') },
  ]
})
const usage = computed(() => {
  const u = host.value?.disk_usage
  if (!u) {
    return []
  }
  return [
    { key: 'images', v: u.images },
    { key: 'containers', v: u.containers },
    { key: 'volumes', v: u.volumes },
    { key: 'build_cache', v: u.build_cache },
  ]
})
</script>

<template>
  <section class="page">
    <p>
      <RouterLink to="/hosts">
        {{ t('host.back') }}
      </RouterLink>
    </p>
    <div class="page-head">
      <h1>{{ name }}</h1>
      <RouterLink
        v-if="host && !host.own"
        :to="`/agents/${encodeURIComponent(name)}`"
      >
        {{ t('host.agentPage') }}
      </RouterLink>
    </div>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ missing ? t('errors.host.not_found') : errorText(error, t, te, locale) }}
    </p>
    <template v-if="host">
      <p
        v-if="host.own"
        class="banner info"
      >
        <AppIcon name="info" /> {{ t('host.ownHint') }}
      </p>
      <p
        v-if="host.reach === 'docker_missing'"
        class="banner warn"
      >
        <AppIcon name="warn" /> {{ t('host.dockerMissing') }}
      </p>
      <p
        v-if="!host.host"
        class="hint"
      >
        {{ t('host.noData') }}
      </p>
      <dl class="facts">
        <dt>{{ t('agents.status') }}</dt>
        <dd><span :class="`tag tag-${tone(host)}`">{{ state }}</span></dd>
        <dt>{{ t('host.collected') }}</dt>
        <dd>
          <TimeText :iso="host.collected" />
          <span
            v-if="stale && host.collected"
            class="tag tag-warn"
          >{{ t('agent.stale') }}</span>
        </dd>
        <HostPlacement
          :host="host"
          @changed="load"
        />
        <template v-if="host.host">
          <dt>{{ t('agent.hostName') }}</dt>
          <dd>{{ host.host.name }}</dd>
          <dt>{{ t('agent.os') }}</dt>
          <dd>{{ host.host.operating_system }} · {{ host.host.kernel_version }} · {{ host.host.architecture }}</dd>
          <dt>{{ t('agent.docker') }}</dt>
          <dd>
            {{ t('agent.dockerVersion', { version: host.host.docker_version, api: host.host.api_version }) }}
            <span v-if="host.host.storage_driver"> · {{ t('host.storageDriver', { driver: host.host.storage_driver }) }}</span>
          </dd>
          <dt>{{ t('agent.resources') }}</dt>
          <dd>{{ t('agent.cpus', { count: host.host.cpus }) }} · {{ formatBytes(host.host.memory_bytes, locale) }}</dd>
          <dt>{{ t('host.clock') }}</dt>
          <dd>
            <TimeText :iso="host.host.system_time" />
            <span v-if="utcOffset(host.host.system_time)"> · {{ t('host.offset', { offset: utcOffset(host.host.system_time) }) }}</span>
          </dd>
        </template>
      </dl>

      <section v-if="usage.length">
        <h2>{{ t('host.usage.title') }}</h2>
        <table class="table">
          <thead>
            <tr>
              <th scope="col">
                {{ t('host.usage.kind') }}
              </th>
              <th scope="col">
                {{ t('host.usage.count') }}
              </th>
              <th scope="col">
                {{ t('host.usage.size') }}
              </th>
              <th scope="col">
                {{ t('host.usage.reclaimable') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="u in usage"
              :key="u.key"
            >
              <th
                scope="row"
                :data-label="t('host.usage.kind')"
              >
                {{ t(`host.usage.${u.key}`) }}
              </th>
              <td :data-label="t('host.usage.count')">
                {{ t('host.usage.active', { active: formatNumber(u.v.active, locale), count: formatNumber(u.v.count, locale) }) }}
              </td>
              <td :data-label="t('host.usage.size')">
                {{ formatBytes(u.v.size_bytes, locale) }}
              </td>
              <td :data-label="t('host.usage.reclaimable')">
                {{ formatBytes(u.v.reclaimable_bytes, locale) }}
              </td>
            </tr>
          </tbody>
        </table>
        <p class="hint">
          {{ t('host.usage.hint') }} <TimeText :iso="host.disk_usage?.collected" />
        </p>
      </section>

      <nav
        class="tabs"
        :aria-label="t('host.tabs.label')"
      >
        <RouterLink
          v-for="tab in tabs"
          :key="tab.to"
          :to="tab.to"
          class="tab"
          exact-active-class="active"
        >
          {{ tab.label }}
          <span
            v-if="tab.count !== undefined"
            class="count"
          >{{ formatNumber(tab.count, locale) }}</span>
        </RouterLink>
      </nav>
      <RouterView />
    </template>
  </section>
</template>
