<script setup lang="ts">
// The containers of a host (prompt 6.18), filtered and cut into pages on the server.
import { computed, useId } from 'vue'
import { useRoute } from 'vue-router'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import { errorText } from '../format'
import { listContainers, stateTone, type Port } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const id = useId()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listContainers(host.value, q), { state: '', sort: 'name' }, host)

const states = ['running', 'exited', 'created', 'paused', 'restarting', 'dead']

function port(p: Port): string {
  const inner = `${p.port}/${p.proto}`
  if (!p.host_port) {
    return inner
  }
  const ip = p.host_ip && p.host_ip.includes(':') ? `[${p.host_ip}]` : (p.host_ip ?? '')
  return `${ip ? `${ip}:` : ''}${p.host_port} → ${inner}`
}
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.containers') }}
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
      <label :for="`${id}-state`"><span>{{ t('containers.state') }}</span>
        <select
          :id="`${id}-state`"
          v-model="form.state"
        >
          <option value="">{{ t('list.all') }}</option>
          <option
            v-for="s in states"
            :key="s"
            :value="s"
          >{{ t(`containers.states.${s}`) }}</option>
        </select>
      </label>
      <label :for="`${id}-sort`"><span>{{ t('list.sort') }}</span>
        <select
          :id="`${id}-sort`"
          v-model="form.sort"
        >
          <option value="name">{{ t('containers.sort.name') }}</option>
          <option value="state">{{ t('containers.sort.state') }}</option>
          <option value="image">{{ t('containers.sort.image') }}</option>
          <option value="-started">{{ t('containers.sort.started') }}</option>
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
        {{ t('containers.empty') }}
      </p>
      <table
        v-else
        class="table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('containers.name') }}
            </th>
            <th scope="col">
              {{ t('containers.state') }}
            </th>
            <th scope="col">
              {{ t('containers.image') }}
            </th>
            <th scope="col">
              {{ t('containers.since') }}
            </th>
            <th scope="col">
              {{ t('containers.ports') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="c in page.items"
            :key="c.id"
          >
            <th
              scope="row"
              :data-label="t('containers.name')"
            >
              <RouterLink :to="`/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(c.name)}`">
                {{ c.name }}
              </RouterLink>
              <span
                v-if="c.project"
                class="muted"
              > · {{ c.project }}</span>
            </th>
            <td :data-label="t('containers.state')">
              <span :class="`tag tag-${stateTone(c.state, c.health)}`">{{ te(`containers.states.${c.state}`) ? t(`containers.states.${c.state}`) : c.state }}</span>
              <span
                v-if="c.health"
                :class="`tag tag-${stateTone(c.state, c.health)}`"
              > {{ te(`containers.health.${c.health}`) ? t(`containers.health.${c.health}`) : c.health }}</span>
              <span
                v-if="c.state === 'exited'"
                class="muted"
              > {{ t('containers.exitCode', { code: c.exit_code ?? 0 }) }}</span>
            </td>
            <td :data-label="t('containers.image')">
              <code class="wrap">{{ c.image }}</code>
            </td>
            <td :data-label="t('containers.since')">
              <TimeText :iso="c.state === 'running' ? c.started_at : c.finished_at" />
            </td>
            <td :data-label="t('containers.ports')">
              <span v-if="!c.ports?.length">–</span>
              <span
                v-for="(p, i) in c.ports ?? []"
                :key="i"
                class="item"
              >{{ port(p) }}</span>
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
