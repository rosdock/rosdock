<script setup lang="ts">
// Hosts (prompt 9: a small setup starts with the list of hosts): every agent and the
// server's own host, problems first, filtered and cut into pages on the server.
import { useId } from 'vue'
import { muted, tone } from '../agents'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import { errorText, formatNumber } from '../format'
import { listHosts, zoneOf, type HostRow } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const id = useId()
const { form, page, error, go, offset, limit } = useList(listHosts, { sort: 'problems' })

function state(h: HostRow): string {
  return muted(h) && h.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${h.reach}`)
}
</script>

<template>
  <section class="page">
    <h1>{{ t('hosts.title') }}</h1>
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
          <option value="-containers">{{ t('hosts.sort.containers') }}</option>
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
