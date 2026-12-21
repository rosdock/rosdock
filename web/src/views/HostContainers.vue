<script setup lang="ts">
// The containers of a host (prompt 6.18), filtered and cut into pages on the server; a tab
// of the host page (D-106). Narrow columns so that the table fits: the stack below
// the name, state and health as two tiles with the exit code beside them, the date above the
// time, the ports short. A container whose image has an update says so below the image (D-129).
// The stack view (D-141, on by default) makes a block of each Compose stack, with the number
// of all its containers and of those running (D-142).
import { computed, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import ContainerState from '../components/ContainerState.vue'
import StackHead from '../components/StackHead.vue'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import UpdateState from '../components/UpdateState.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { listContainers, portLines, stateTone, type ContainerRow } from '../hosts'
import { useText } from '../i18n'
import { needsAction } from '../updates'
import { useList } from '../useList'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listContainers(host.value, q), { state: '', sort: 'name', group: 'stack', socket: route.query.socket === 'true' ? 'true' : '' }, host)

/** Only containers with the Docker socket: in the address, so that a link can lead here. */
const socketOnly = computed({
  get: () => form.socket === 'true',
  set: (on: boolean) => void router.replace({ query: on ? { socket: 'true' } : {} }),
})
watch(
  () => route.query.socket,
  (v) => (form.socket = v === 'true' ? 'true' : ''),
)

/** The stack view, as a yes or no for its checkbox; the server keeps a stack together. */
const byStack = computed({
  get: () => form.group === 'stack',
  set: (on: boolean) => (form.group = on ? 'stack' : ''),
})
const stackOf = (c: ContainerRow) => c.project ?? ''
const stackName = (c: ContainerRow) => c.project || t('containers.noStack')
const countOf = (project: string) => page.value?.stacks?.find((s) => (s.project ?? '') === project)

const stateOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...['running', 'exited', 'created', 'paused', 'restarting', 'dead'].map((s) => ({ value: s, label: t(`containers.states.${s}`) })),
])
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('containers.sort.name') },
  { value: 'state', label: t('containers.sort.state') },
  { value: 'image', label: t('containers.sort.image') },
  { value: 'project', label: t('containers.sort.project') },
  { value: '-started', label: t('containers.sort.started') },
])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('containers.name') },
  { key: 'state', label: t('containers.state') },
  { key: 'image', label: t('containers.image'), mono: true, wrap: true },
  { key: 'since', label: t('containers.since') },
  { key: 'ports', label: t('containers.ports'), mono: true },
])

function rowTone(c: ContainerRow): 'warn' | 'error' | undefined {
  const tn = stateTone(c.state, c.health)
  return tn === 'error' || tn === 'warn' ? tn : undefined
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
      <UiCheck
        v-model="byStack"
        :label="t('containers.stackView')"
      />
      <UiCheck
        v-model="socketOnly"
        :label="t('containers.socketOnly')"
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
        :group="byStack ? stackOf : undefined"
        :group-label="stackName"
      >
        <template #group="{ row: first }">
          <StackHead :name="stackName(first)">
            <template
              v-for="s in [countOf(stackOf(first))]"
              :key="s?.project"
            >
              <template v-if="s">
                <span class="quiet">{{ t('containers.stackCount', { count: s.containers }) }}</span>
                <UiBadge
                  v-if="s.running === s.containers"
                  tone="ok"
                  variant="plain"
                  :label="t('containers.stackRunning', { count: s.running })"
                />
                <UiBadge
                  v-else
                  tone="quiet"
                  variant="plain"
                  :label="t('containers.stackPartly', { running: s.running, total: s.containers })"
                />
              </template>
            </template>
          </StackHead>
        </template>
        <template #cell-name="{ row }">
          <span class="containers-name">
            <RouterLink :to="link(row.name)">
              {{ row.name }}
            </RouterLink>
            <span
              v-if="row.project && !byStack"
              class="quiet"
            >{{ row.project }}</span>
          </span>
        </template>
        <template #cell-state="{ row }">
          <ContainerState
            :state="row.state"
            :health="row.health"
          />
          <span
            v-if="row.state === 'exited'"
            class="quiet containers-exit"
          >{{ t('containers.exitCode', { code: row.exit_code ?? 0 }) }}</span>
        </template>
        <template #cell-image="{ row }">
          <span class="lines">
            <span>{{ row.image }}</span>
            <UpdateState
              v-if="needsAction(row.update)"
              class="containers-update"
              :status="{ state: row.update ?? '', newer: row.newer }"
            />
          </span>
        </template>
        <template #cell-since="{ row }">
          <TimeText
            :iso="row.state === 'running' ? row.started_at : row.finished_at"
            stacked
          />
        </template>
        <template #cell-ports="{ row }">
          <span
            v-if="row.ports?.length"
            class="lines"
          >
            <span
              v-for="line in portLines(row.ports)"
              :key="line"
            >{{ line }}</span>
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

<style scoped>
.containers-update {
  font-family: var(--font-sans);
}

.containers-name {
  display: inline-flex;
  flex-direction: column;
}

/* Beside the tiles a small gap is enough; after the words on phones a dot separates them. */
.containers-exit {
  margin-inline-start: var(--space-2);
}

@media (max-width: 639.98px) {
  .containers-exit {
    margin-inline-start: 0;
  }

  .containers-exit::before {
    content: ' · ';
  }
}
</style>
