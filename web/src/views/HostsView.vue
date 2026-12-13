<script setup lang="ts">
// Hosts (prompt 9: a small setup starts with the list of hosts): every agent and the
// server's own host, problems first, filtered and cut into pages on the server. The columns
// site and machine appear only when there are any (D-99); names sort like a DNS tree.
import { computed, onMounted, ref, useId } from 'vue'
import { muted, tone } from '../agents'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import { errorText, formatNumber } from '../format'
import { listHosts, zoneOf, type HostRow, type ListQuery } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'
import { listMachines, listSites, NONE } from '../view'

/** site fixes the site of the list (the page of a site); "" is the hosts without one. */
const props = defineProps<{ site?: string }>()
const fixed = computed(() => props.site !== undefined)

const { t, te, locale } = useText()
const id = useId()
const { form, page, error, go, offset, limit } = useList(
  (q: ListQuery) => listHosts(fixed.value ? { ...q, site: props.site || NONE } : q),
  { sort: 'problems', site: '', machine: '' },
)

const sites = ref<string[]>([])
const machines = ref<string[]>([])
onMounted(async () => {
  try {
    const [s, m] = await Promise.all([fixed.value ? null : listSites(), listMachines({ limit: 500 })])
    sites.value = s?.items.map((c) => c.name) ?? []
    machines.value = m.items.map((r) => r.name)
  } catch {
    // the filters stay without choices; the list itself shows its own error
  }
})

const showSite = computed(() => !fixed.value && (page.value?.items.some((h) => h.site) ?? false))
const showMachine = computed(() => page.value?.items.some((h) => h.machine) ?? false)

function state(h: HostRow): string {
  return muted(h) && h.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${h.reach}`)
}
</script>

<template>
  <section :class="{ page: !fixed }">
    <h1 v-if="!fixed">
      {{ t('hosts.title') }}
    </h1>
    <h2 v-else>
      {{ t('sites.hostsTitle') }}
    </h2>
    <form
      class="filters"
      role="search"
      @submit.prevent
    >
      <label :for="`${id}-q`"><span>{{ t('list.search') }}</span>
        <input
          :id="`${id}-q`"
          v-model="form.q"
          type="search"
          autocomplete="off"
        >
      </label>
      <label :for="`${id}-sort`"><span>{{ t('list.sort') }}</span>
        <select
          :id="`${id}-sort`"
          v-model="form.sort"
        >
          <option value="problems">{{ t('hosts.sort.problems') }}</option>
          <option value="name">{{ t('hosts.sort.name') }}</option>
          <option
            v-if="sites.length"
            value="site"
          >{{ t('hosts.sort.site') }}</option>
          <option
            v-if="machines.length"
            value="machine"
          >{{ t('hosts.sort.machine') }}</option>
          <option value="-containers">{{ t('hosts.sort.containers') }}</option>
        </select>
      </label>
      <label
        v-if="sites.length"
        :for="`${id}-site`"
      ><span>{{ t('hosts.site') }}</span>
        <select
          :id="`${id}-site`"
          v-model="form.site"
        >
          <option value="">{{ t('list.all') }}</option>
          <option
            v-for="s in sites"
            :key="s"
            :value="s"
          >{{ s }}</option>
          <option :value="NONE">{{ t('sites.without') }}</option>
        </select>
      </label>
      <label
        v-if="machines.length"
        :for="`${id}-machine`"
      ><span>{{ t('hosts.machine') }}</span>
        <select
          :id="`${id}-machine`"
          v-model="form.machine"
        >
          <option value="">{{ t('list.all') }}</option>
          <option
            v-for="m in machines"
            :key="m"
            :value="m"
          >{{ m }}</option>
          <option :value="NONE">{{ t('machines.without') }}</option>
        </select>
      </label>
    </form>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <template v-if="page">
      <p
        v-if="page.total === 0"
        class="hint"
      >
        {{ t('hosts.empty') }}
      </p>
      <table
        v-else
        class="table agents-table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('hosts.name') }}
            </th>
            <th scope="col">
              {{ t('agents.status') }}
            </th>
            <th
              v-if="showSite"
              scope="col"
            >
              {{ t('hosts.site') }}
            </th>
            <th
              v-if="showMachine"
              scope="col"
            >
              {{ t('hosts.machine') }}
            </th>
            <th scope="col">
              {{ t('hosts.containers') }}
            </th>
            <th scope="col">
              {{ t('hosts.docker') }}
            </th>
            <th scope="col">
              {{ t('host.collected') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="h in page.items"
            :key="h.name"
            :class="`reach-${tone(h)}`"
          >
            <th
              scope="row"
              :data-label="t('hosts.name')"
            >
              <RouterLink :to="`/hosts/${encodeURIComponent(h.name)}`">
                {{ h.name }}
              </RouterLink>
              <span
                v-if="h.own"
                class="tag tag-muted"
              > {{ t('host.own') }}</span>
            </th>
            <td :data-label="t('agents.status')">
              <span :class="`tag tag-${tone(h)}`">{{ state(h) }}</span>
            </td>
            <td
              v-if="showSite"
              :data-label="t('hosts.site')"
            >
              <RouterLink
                v-if="h.site"
                :to="`/sites/${encodeURIComponent(h.site)}`"
              >
                {{ h.site }}
              </RouterLink>
              <span v-else>–</span>
            </td>
            <td
              v-if="showMachine"
              :data-label="t('hosts.machine')"
            >
              <template v-if="h.machine">
                <RouterLink :to="`/machines/${encodeURIComponent(h.machine.name)}`">
                  {{ h.machine.name }}
                </RouterLink>
                <span
                  v-if="h.machine.kind || h.machine.vmid"
                  class="muted"
                > · {{ [h.machine.kind ? t(`machines.kind.${h.machine.kind}`) : '', h.machine.vmid ?? ''].filter(Boolean).join(' ') }}</span>
              </template>
              <span v-else>–</span>
            </td>
            <td :data-label="t('hosts.containers')">
              {{ t('hosts.running', { running: formatNumber(h.counts.running, locale), total: formatNumber(h.counts.containers, locale) }) }}
              <span
                v-if="h.counts.unhealthy"
                class="tag tag-error"
              > {{ t('hosts.unhealthy', { count: h.counts.unhealthy }) }}</span>
            </td>
            <td :data-label="t('hosts.docker')">
              {{ h.docker_version ?? '–' }}
              <span
                v-if="h.operating_system"
                class="muted"
              > · {{ h.operating_system }}</span>
            </td>
            <td :data-label="t('host.collected')">
              <TimeText
                :iso="h.collected"
                :host="zoneOf(h)"
              />
            </td>
          </tr>
        </tbody>
      </table>
      <PageNav
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
    </template>
  </section>
</template>
