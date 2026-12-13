<script setup lang="ts">
// One site (prompt 9, D-99): its numbers, its machines with the number and state of their
// guests, and its hosts, both sortable and filterable. "-" is the hosts without site.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import { ApiError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import MachineTable from '../components/MachineTable.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { useText } from '../i18n'
import { getSite, NONE, noteText, problems, type SitePage } from '../view'
import HostsView from './HostsView.vue'

const { t, te, locale } = useText()
const route = useRoute()
const param = computed(() => String(route.params.site ?? ''))
const name = computed(() => (param.value === NONE ? '' : param.value))
const site = ref<SitePage | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)

async function load() {
  try {
    site.value = await getSite(name.value)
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
  off = on('host', later)
})
onBeforeUnmount(() => off?.())
watch(param, () => {
  site.value = null
  void load()
})
const n = (v: number) => formatNumber(v, locale.value)
</script>

<template>
  <section class="page">
    <p>
      <RouterLink to="/">
        {{ t('sites.back') }}
      </RouterLink>
    </p>
    <h1>{{ name || t('sites.without') }}</h1>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ missing ? t('errors.site.not_found') : errorText(error, t, te, locale) }}
    </p>
    <template v-if="site">
      <ul
        v-if="site.notes.length"
        class="notices"
      >
        <li
          v-for="(note, i) in site.notes"
          :key="i"
          class="banner warn"
        >
          <AppIcon name="warn" /> {{ noteText(note, t, te) }}
        </li>
      </ul>
      <dl class="facts">
        <dt>{{ t('sites.hosts') }}</dt>
        <dd>
          {{ n(site.hosts) }}
          <span
            v-if="problems(site)"
            class="tag tag-error"
          >{{ t('sites.problems', { count: problems(site) }) }}</span>
          <span
            v-if="site.muted"
            class="tag tag-muted"
          >{{ t('sites.mutedCount', { count: site.muted }) }}</span>
        </dd>
        <dt>{{ t('sites.containers') }}</dt>
        <dd>{{ t('hosts.running', { running: n(site.running), total: n(site.containers) }) }}</dd>
        <template v-if="site.timezone">
          <dt>{{ t('sites.timezone') }}</dt>
          <dd>{{ site.timezone }}</dd>
        </template>
      </dl>
      <section v-if="site.machines.length">
        <h2>{{ t('sites.machinesTitle') }}</h2>
        <MachineTable :machines="site.machines" />
      </section>
      <HostsView :site="name" />
    </template>
  </section>
</template>
