<script setup lang="ts">
// Image updates (stage A4.4, D-129): every container grouped by its stack (D-139) or by its
// image, those that need an action first; the state of the checks with "Check now"; under
// each stack the fixed command to copy, for the whole stack and for each container. The
// filters stand in the address, so the numbers of a host link to its updates.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { debounce } from '../agents'
import TimeText from '../components/TimeText.vue'
import UpdateState from '../components/UpdateState.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCode from '../components/ui/UiCode.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiExternalLink from '../components/ui/UiExternalLink.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiStat from '../components/ui/UiStat.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { useText } from '../i18n'
import { checkNow, filterStacks, getUpdates, needsAction, rank, shortRef, STATES, type UpdateGroup, type UpdatesPage } from '../updates'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const n = (v: number) => formatNumber(v, locale.value)

const FILTERS = ['show', 'by', 'host'] as const
type Filter = (typeof FILTERS)[number]
const fromQuery = () => Object.fromEntries(FILTERS.map((k) => [k, typeof route.query[k] === 'string' ? route.query[k] : ''])) as Record<Filter, string>

const form = reactive(fromQuery())
const page = ref<UpdatesPage | null>(null)
const error = ref<unknown>(null)
const checkError = ref<unknown>(null)
const checking = ref(false)

let seq = 0
async function load() {
  const s = ++seq
  try {
    const p = await getUpdates()
    if (s === seq) {
      page.value = p
      error.value = null
    }
  } catch (e) {
    if (s === seq) {
      error.value = e
    }
  }
}

watch(form, () => {
  const query = Object.fromEntries(FILTERS.filter((k) => form[k]).map((k) => [k, form[k]]))
  void router.replace({ query })
})
watch(
  () => route.query,
  () => {
    if (route.name === 'updates') {
      Object.assign(form, fromQuery())
    }
  },
)

const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  offs.push(on('updates', later), on('host', later))
})
onBeforeUnmount(() => offs.forEach((off) => off()))

async function check() {
  checking.value = true
  checkError.value = null
  try {
    await checkNow()
    await load()
  } catch (e) {
    checkError.value = e
  } finally {
    checking.value = false
  }
}

const meta = computed(() => page.value?.meta)

/** The groups of the filter: on one host only its containers, and the state among them. */
const groups = computed<UpdateGroup[]>(() => {
  const out: UpdateGroup[] = []
  for (const g of page.value?.groups ?? []) {
    const containers = form.host ? g.containers.filter((c) => c.host === form.host) : g.containers
    if (!containers.length) {
      continue
    }
    const state = containers.reduce((s, c) => (rank(c.update.state) < rank(s) ? c.update.state : s), containers[0]?.update.state ?? 'none')
    if (form.show !== 'all' && !needsAction(state)) {
      continue
    }
    out.push({ ...g, containers, state })
  }
  return out
})
const commands = computed(() => (page.value?.commands ?? []).filter((c) => !form.host || c.host === form.host))
const total = computed(() => (page.value?.groups ?? []).length)
const byImage = computed(() => form.by === 'image')

/** The stacks of the filter (D-139), and whether any of them has a command. */
const stacks = computed(() => filterStacks(page.value?.stacks ?? [], form.host, form.show === 'all'))
const stackCommands = computed(() => stacks.value.some(({ stack }) => stack.command || stack.containers.some((c) => c.command)))
const stackKey = (host: string, project?: string) => `${host}/${project ?? ''}`
const hostLink = (host: string) => `/hosts/${encodeURIComponent(host)}`

/** The changelog of an image group: that of its first container that has one. */
const groupChangelog = (g: UpdateGroup) => g.containers.find((c) => c.update.changelog)?.update.changelog

const hosts = computed(() => [...new Set((page.value?.groups ?? []).flatMap((g) => g.containers.map((c) => c.host)))].sort())
const showOptions = computed<Option[]>(() => [
  { value: '', label: t('updates.show.action') },
  { value: 'all', label: t('updates.show.all') },
])
const byOptions = computed<Option[]>(() => [
  { value: '', label: t('updates.by.stack') },
  { value: 'image', label: t('updates.by.image') },
])
const hostOptions = computed<Option[]>(() => {
  const all = form.host && !hosts.value.includes(form.host) ? [...hosts.value, form.host] : hosts.value
  return [{ value: '', label: t('list.all') }, ...all.map((h) => ({ value: h, label: h }))]
})

const columns = computed<Column[]>(() => [
  { key: 'image', label: t('updates.image'), mono: true, wrap: true },
  { key: 'state', label: t('updates.state'), wrap: true },
  { key: 'containers', label: t('updates.containers'), wrap: true },
  { key: 'checked', label: t('updates.checked') },
])
const stackColumns = computed<Column[]>(() => [
  { key: 'name', label: t('updates.stacks.container'), wrap: true },
  { key: 'image', label: t('updates.image'), mono: true, wrap: true },
  { key: 'state', label: t('updates.state'), wrap: true },
  { key: 'command', label: t('updates.stacks.command'), wrap: true },
])
const containerLink = (host: string, name: string) => `/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(name)}`

/** How far a running check is. */
const progress = computed(() => (meta.value?.running ? t('updates.meta.running', { done: n(meta.value.done), total: n(meta.value.total) }) : ''))

/** The states with their explanation, for "What do the states mean?". */
const legend = computed(() => STATES.filter((s) => te(`updates.states.${s}.text`)))
</script>

<template>
  <section class="page updates">
    <UiPageHeader :title="t('updates.title')">
      {{ t('updates.intro') }}
    </UiPageHeader>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>

    <template v-if="page && meta">
      <UiBox :title="t('updates.meta.title')">
        <div class="updates-meta">
          <UiNotice
            v-if="!meta.enabled"
            tone="info"
          >
            {{ t('updates.meta.off') }}
            <RouterLink to="/settings/registries">
              {{ t('updates.meta.offLink') }}
            </RouterLink>
          </UiNotice>
          <dl
            v-else
            class="updates-times"
          >
            <div v-if="meta.running">
              <dt>{{ t('updates.meta.now') }}</dt>
              <dd role="status">
                {{ progress }}
              </dd>
            </div>
            <div>
              <dt>{{ t('updates.meta.last') }}</dt>
              <dd>
                <TimeText
                  v-if="meta.finished"
                  :iso="meta.finished"
                />
                <span v-else>{{ t('updates.meta.never') }}</span>
              </dd>
            </div>
            <div v-if="meta.next && !meta.running">
              <dt>{{ t('updates.meta.next') }}</dt>
              <dd>
                <TimeText :iso="meta.next" />
              </dd>
            </div>
            <div v-if="meta.queue">
              <dt>{{ t('updates.meta.queue') }}</dt>
              <dd>{{ t('updates.meta.queued', { count: meta.queue }) }}</dd>
            </div>
          </dl>
          <div class="updates-actions">
            <UiButton
              v-if="meta.enabled"
              icon="refresh"
              :busy="checking"
              :disabled="meta.running"
              @click="check"
            >
              {{ t('updates.checkNow') }}
            </UiButton>
          </div>
          <p class="quiet updates-hint">
            {{ t('updates.meta.hint') }}
          </p>
          <UiNotice
            v-if="checkError"
            tone="error"
            role="alert"
          >
            {{ errorText(checkError, t, te, locale) }}
          </UiNotice>
        </div>
      </UiBox>

      <div class="updates-stats">
        <UiStat
          icon="refresh"
          :tone="page.counts.update ? 'amber' : 'green'"
          :value="n(page.counts.update)"
          :label="t('updates.counts.update')"
        />
        <UiStat
          icon="arrowRight"
          tone="blue"
          :value="n(page.counts.newer)"
          :label="t('updates.counts.newer')"
        />
        <UiStat
          v-if="page.counts.moved"
          icon="refresh"
          tone="amber"
          :value="n(page.counts.moved)"
          :label="t('updates.counts.moved')"
        />
      </div>
      <p class="updates-links">
        <RouterLink to="/updates/images">
          {{ t('updates.allImages') }}
        </RouterLink>
        <RouterLink to="/settings/registries">
          {{ t('updates.settingsLink') }}
        </RouterLink>
      </p>

      <UiBox
        v-if="byImage && commands.length"
        :title="t('updates.commands.title')"
      >
        <p class="updates-text">
          {{ t('updates.commands.intro') }}
        </p>
        <ul class="updates-commands">
          <li
            v-for="c in commands"
            :key="`${c.host}/${c.project}`"
          >
            <h3 class="updates-command-title">
              {{ t('updates.commands.stack', { project: c.project, host: c.host }) }}
            </h3>
            <UiCode
              :code="c.command"
              :copy-label="t('updates.commands.copy')"
              :copied-label="t('updates.commands.copied')"
            />
          </li>
        </ul>
        <p class="quiet updates-hint">
          {{ t('updates.commands.upgrade') }}
        </p>
      </UiBox>

      <UiBox
        flush
        :title="byImage ? t('updates.listTitle') : t('updates.listTitleStacks')"
        :meta="form.show === 'all' ? '' : t('updates.listMeta')"
      >
        <UiFilterBar
          inset
          role="search"
          :aria-label="t('updates.filters')"
        >
          <UiSelectField
            v-model="form.show"
            :label="t('updates.show.label')"
            :options="showOptions"
          />
          <UiSelectField
            v-model="form.by"
            :label="t('updates.by.label')"
            :options="byOptions"
          />
          <UiSelectField
            v-if="hostOptions.length > 2 || form.host"
            v-model="form.host"
            :label="t('updates.host')"
            :options="hostOptions"
          />
        </UiFilterBar>
        <template v-if="!byImage">
          <ul
            v-if="stacks.length"
            class="updates-stacks"
          >
            <li
              v-for="{ stack: st, hidden } in stacks"
              :key="stackKey(st.host, st.project)"
              class="updates-stack"
            >
              <div class="updates-stack-head">
                <h3 class="updates-stack-title">
                  {{ st.project || t('updates.stacks.none') }}
                </h3>
                <span class="quiet">
                  {{ t('updates.stacks.host') }}:
                  <RouterLink :to="hostLink(st.host)">{{ st.host }}</RouterLink>
                </span>
                <UpdateState :status="{ state: st.state }" />
              </div>
              <UiTable
                :columns="stackColumns"
                :rows="st.containers"
                :row-key="(c) => `${c.host}/${c.id}`"
                :caption="st.project || t('updates.stacks.none')"
              >
                <template #cell-name="{ row: c }">
                  <RouterLink :to="containerLink(c.host, c.name)">
                    {{ c.name }}
                  </RouterLink>
                </template>
                <template #cell-image="{ row: c }">
                  {{ shortRef(c.image) }}
                </template>
                <template #cell-state="{ row: c }">
                  <span class="lines">
                    <UpdateState
                      :status="c.update"
                      reason
                    />
                    <UiExternalLink
                      v-if="c.update.changelog"
                      :href="c.update.changelog"
                      :new-tab="t('common.newTab')"
                    >
                      {{ t('updates.changelog') }}
                    </UiExternalLink>
                  </span>
                </template>
                <template #cell-command="{ row: c }">
                  <UiDetails
                    v-if="c.command"
                    :summary="t('updates.commands.one')"
                  >
                    <UiCode
                      :code="c.command"
                      :copy-label="t('updates.commands.copy')"
                      :copied-label="t('updates.commands.copied')"
                    />
                  </UiDetails>
                  <span v-else>–</span>
                </template>
              </UiTable>
              <p
                v-if="hidden"
                class="quiet updates-stack-more"
              >
                {{ t('updates.stacks.hidden', { count: hidden }) }}
              </p>
              <div
                v-if="st.command"
                class="updates-stack-command"
              >
                <h4 class="updates-command-title">
                  {{ t('updates.commands.wholeStack') }}
                </h4>
                <UiCode
                  :code="st.command"
                  :copy-label="t('updates.commands.copy')"
                  :copied-label="t('updates.commands.copied')"
                />
              </div>
            </li>
          </ul>
          <div
            v-if="stackCommands"
            class="updates-stack-hints"
          >
            <p class="quiet updates-hint">
              {{ t('updates.commands.hint') }}
            </p>
            <p class="quiet updates-hint">
              {{ t('updates.commands.upgrade') }}
            </p>
          </div>
        </template>
        <UiTable
          v-else-if="groups.length"
          :columns="columns"
          :rows="groups"
          :row-key="(g) => `${g.base ? 'base:' : ''}${g.image}`"
          :caption="t('updates.listTitle')"
        >
          <template #cell-image="{ row }">
            <span class="lines">
              <span>{{ shortRef(row.image) }}</span>
              <span
                v-if="row.base"
                class="quiet"
              >{{ t('updates.baseOf') }}</span>
            </span>
          </template>
          <template #cell-state="{ row }">
            <span class="lines">
              <UpdateState
                :status="{ state: row.state, newer: row.newer, base: row.base ? row.image : undefined, error: row.error }"
                reason
              />
              <UiExternalLink
                v-if="groupChangelog(row)"
                :href="groupChangelog(row) ?? ''"
                :new-tab="t('common.newTab')"
              >
                {{ t('updates.changelog') }}
              </UiExternalLink>
            </span>
          </template>
          <template #cell-containers="{ row }">
            <span class="lines">
              <span
                v-for="c in row.containers"
                :key="`${c.host}/${c.id}`"
              >
                <RouterLink :to="containerLink(c.host, c.name)">
                  {{ c.name }}
                </RouterLink>
                <span class="quiet"> · {{ c.host }}</span>
                <span
                  v-if="c.update.state !== row.state"
                  class="quiet"
                > · <UpdateState :status="c.update" /></span>
              </span>
            </span>
          </template>
          <template #cell-checked="{ row }">
            <TimeText
              v-if="row.checked"
              :iso="row.checked"
              stacked
            />
            <span v-else>–</span>
          </template>
        </UiTable>
        <UiEmpty
          v-if="total === 0"
          icon="box"
          :title="t('updates.empty')"
        >
          {{ t('updates.emptyText') }}
        </UiEmpty>
        <UiEmpty
          v-else-if="byImage ? !groups.length : !stacks.length"
          icon="ok"
          :title="t('updates.noneWaiting')"
        >
          {{ t('updates.noneWaitingText') }}
        </UiEmpty>
      </UiBox>

      <UiDetails :summary="t('updates.legend')">
        <dl class="updates-legend">
          <div
            v-for="s in legend"
            :key="s"
          >
            <dt>
              <UpdateState :status="{ state: s, newer: s === 'newer' ? t('updates.legendTag') : undefined }" />
            </dt>
            <dd>{{ t(`updates.states.${s}.text`, { registry: 'ghcr.io', tag: t('updates.legendTag'), base: '', pattern: '' }) }}</dd>
          </div>
        </dl>
      </UiDetails>
    </template>
    <p
      v-else-if="!error"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
  </section>
</template>

<style scoped>
.updates {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.updates-meta {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.updates-times {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-6);
  margin: 0;
}

.updates-times dt {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.updates-times dd {
  margin: 0;
}

.updates-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.updates-hint,
.updates-text {
  margin: 0;
}

.updates-stats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 13rem), 1fr));
  gap: var(--space-3);
}

.updates-links {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-5);
  margin: 0;
}

.updates-commands {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  margin: var(--space-3) 0;
  padding: 0;
  list-style: none;
}

.updates-command-title {
  margin: 0 0 var(--space-2);
  font-size: var(--text-md);
}

.updates-stacks {
  margin: 0;
  padding: 0;
  list-style: none;
}

.updates-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4) 0;
  border-top: 1px solid var(--color-line-soft);
}

.updates-stack:first-child {
  border-top: none;
}

.updates-stack-head,
.updates-stack-more,
.updates-stack-command,
.updates-stack-hints {
  padding-inline: var(--space-4);
}

.updates-stack-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--space-2) var(--space-4);
}

.updates-stack-title {
  margin: 0;
  font-size: var(--text-md);
}

.updates-stack-more {
  margin: 0;
}

.updates-stack-hints {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding-bottom: var(--space-4);
}

.updates-legend {
  display: grid;
  gap: var(--space-3);
  margin: 0;
}

.updates-legend dd {
  margin: var(--space-1) 0 0;
  color: var(--color-text-muted);
}
</style>
