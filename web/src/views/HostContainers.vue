<script setup lang="ts">
// The containers of a host (prompt 6.18), filtered and cut into pages on the server; a tab
// of the host page (D-106). State and health stand in one badge, the exit code beside it.
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { listContainers, stateTone, type ContainerRow, type Port } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listContainers(host.value, q), { state: '', sort: 'name' }, host)

const stateOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...['running', 'exited', 'created', 'paused', 'restarting', 'dead'].map((s) => ({ value: s, label: t(`containers.states.${s}`) })),
])
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('containers.sort.name') },
  { value: 'state', label: t('containers.sort.state') },
  { value: 'image', label: t('containers.sort.image') },
  { value: '-started', label: t('containers.sort.started') },
])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('containers.name') },
  { key: 'state', label: t('containers.state') },
  { key: 'image', label: t('containers.image'), mono: true, wrap: true },
  { key: 'since', label: t('containers.since') },
  { key: 'ports', label: t('containers.ports'), mono: true },
])

const tones: Record<ReturnType<typeof stateTone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
const word = (group: string, v: string) => (te(`containers.${group}.${v}`) ? t(`containers.${group}.${v}`) : v)

/** "running, healthy": the state and, if there is one, the health. */
function state(c: ContainerRow): string {
  return [word('states', c.state), c.health ? word('health', c.health) : ''].filter(Boolean).join(', ')
}

function rowTone(c: ContainerRow): 'warn' | 'error' | undefined {
  const tn = stateTone(c.state, c.health)
  return tn === 'error' || tn === 'warn' ? tn : undefined
}

function port(p: Port): string {
  const inner = `${p.port}/${p.proto}`
  if (!p.host_port) {
    return inner
  }
  const ip = p.host_ip && p.host_ip.includes(':') ? `[${p.host_ip}]` : (p.host_ip ?? '')
  return `${ip ? `${ip}:` : ''}${p.host_port} → ${inner}`
}

const link = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.containers') }}
    </h2>
    <UiFilterBar
      inset
      role="search"
      :aria-label="t('list.search')"
    >
      <UiTextField
        v-model="form.q"
        type="search"
        :label="t('list.search')"
        autocomplete="off"
      />
      <UiSelectField
        v-model="form.state"
        :label="t('containers.state')"
        :options="stateOptions"
      />
      <UiSelectField
        v-model="form.sort"
        :label="t('list.sort')"
        :options="sortOptions"
      />
    </UiFilterBar>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiEmpty
        v-if="page.total === 0"
        icon="box"
        :title="t('containers.empty')"
      />
      <UiTable
        v-else
        :columns="columns"
        :rows="page.items"
        :row-key="(c) => c.id"
        :row-tone="rowTone"
        :caption="t('host.tabs.containers')"
      >
        <template #cell-name="{ row }">
          <RouterLink :to="link(row.name)">
            {{ row.name }}
          </RouterLink>
          <span
            v-if="row.project"
            class="quiet"
          > · {{ row.project }}</span>
        </template>
        <template #cell-state="{ row }">
          <UiBadge
            :tone="tones[stateTone(row.state, row.health)]"
            :label="state(row)"
            variant="plain"
          />
          <span
            v-if="row.state === 'exited'"
            class="quiet"
          > · {{ t('containers.exitCode', { code: row.exit_code ?? 0 }) }}</span>
        </template>
        <template #cell-since="{ row }">
          <TimeText :iso="row.state === 'running' ? row.started_at : row.finished_at" />
        </template>
        <template #cell-ports="{ row }">
          <span
            v-if="row.ports?.length"
            class="lines"
          >
            <span
              v-for="(p, i) in row.ports"
              :key="i"
            >{{ port(p) }}</span>
          </span>
          <span v-else>–</span>
        </template>
      </UiTable>
      <PageNav
        inset
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
    </template>
  </section>
</template>
