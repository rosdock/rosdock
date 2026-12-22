<script setup lang="ts">
// Tasks (6.26, D-160): every task of the repository, filtered and sorted in the browser,
// marked done on its card. Files in _tasks/ that are no task are named with the reason. The
// links of the open tasks show how their objects are now (D-167). Tabs choose a tag, with
// how many tasks of the other filters have it; the tasks stand as cards (D-173).
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, type LocationQueryRaw } from 'vue-router'
import TaskCard from '../components/TaskCard.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTabs, { type Tab } from '../components/ui/UiTabs.vue'
import { on } from '../events'
import { errorText } from '../format'
import { listHosts } from '../hosts'
import { useText } from '../i18n'
import { emptyData, loadLinkData, type LinkData } from '../taskinfo'
import { filterTasks, hostsOf, listTasks, setDone, sortTasks, type Filter, type Sort, type Task, type TasksPage } from '../tasks'

const { t, te, locale } = useText()
const page = ref<TasksPage | null>(null)
const error = ref<unknown>(null)
/** The tasks whose button waits for the server; one each, so that two cards can wait at once. */
const busy = ref(new Set<string>())
const siteOfHost = ref<Record<string, string>>({})
const route = useRoute()
// A host page links here with its host as the filter.
const queryTag = () => (typeof route.query.tag === 'string' ? route.query.tag : '')
const filter = reactive<Filter>({ status: 'open', priority: '', tag: queryTag(), site: '', host: typeof route.query.host === 'string' ? route.query.host : '', due: '' })
// The tabs are links: the tag in the address, so that back and a bookmark keep it.
watch(
  () => route.query.tag,
  () => (filter.tag = queryTag()),
)
const sort = ref<Sort>('priority')
const data = ref<LinkData>(emptyData())
// The number of the last load: a slower answer of an older one must not replace newer facts.
let loads = 0
/** The links whose facts are shown, and when they came. */
let factsKey = ''
let factsAt = 0
const factsFresh = 60_000

async function load() {
  const n = ++loads
  try {
    page.value = await listTasks()
    error.value = null
  } catch (e) {
    error.value = e
    return
  }
  // The facts come a moment after the list; done tasks need none. Every commit in the repository
  // loads the list again; the facts only when the links changed or a minute has passed, as they
  // ask every host linked.
  const links = page.value.tasks.filter((x) => x.status === 'open').flatMap((x) => x.links)
  const key = JSON.stringify(links)
  if (key === factsKey && Date.now() - factsAt < factsFresh) {
    return
  }
  const facts = await loadLinkData(links)
  if (n === loads) {
    data.value = facts
    factsKey = key
    factsAt = Date.now()
  }
}

onMounted(async () => {
  await load()
  try {
    const hosts = await listHosts({ limit: 500 })
    siteOfHost.value = Object.fromEntries(hosts.items.filter((h) => h.site).map((h) => [h.name, h.site!]))
  } catch {
    // without the hosts the site filter knows only the sites linked directly
  }
})
const offs = [on('repo', () => void load())]
onBeforeUnmount(() => offs.forEach((off) => off()))

const all = computed(() => page.value?.tasks ?? [])
const shown = computed(() => {
  const p = page.value
  if (!p) {
    return []
  }
  return sortTasks(
    filterTasks(p.tasks, filter, p.today, (h) => siteOfHost.value[h]),
    sort.value,
    p.today,
  )
})
const filtered = computed(() => filter.priority || filter.tag || filter.site || filter.host || filter.due || filter.status !== 'open')

const uniq = (list: string[]) => [...new Set(list)].sort((a, b) => a.localeCompare(b))
/** The tasks of the other filters, without the tag: what the tabs count. */
const untagged = computed(() => {
  const p = page.value
  return p ? filterTasks(p.tasks, { ...filter, tag: '' }, p.today, (h) => siteOfHost.value[h]) : []
})
const tabTo = (tag: string): { query: LocationQueryRaw } => {
  const query: LocationQueryRaw = { ...route.query }
  if (tag) {
    query.tag = tag
  } else {
    delete query.tag
  }
  return { query }
}
const tabs = computed<Tab[]>(() => {
  // Tags compare without case, as the filter does; the first spelling names the tab.
  const tags = new Map<string, string>()
  for (const tag of uniq(all.value.flatMap((x) => x.tags))) {
    if (!tags.has(tag.toLowerCase())) {
      tags.set(tag.toLowerCase(), tag)
    }
  }
  // A tag from an old address that no task has any more stays as a tab, so that it can be left.
  if (filter.tag && !tags.has(filter.tag.toLowerCase())) {
    tags.set(filter.tag.toLowerCase(), filter.tag)
  }
  // One pass over the tasks counts every tag.
  const counts = new Map<string, number>()
  for (const x of untagged.value) {
    for (const k of new Set(x.tags.map((tag) => tag.toLowerCase()))) {
      counts.set(k, (counts.get(k) ?? 0) + 1)
    }
  }
  const current = filter.tag.toLowerCase()
  return [
    { key: '*all', label: t('tasks.tabs.all'), to: tabTo(''), count: String(untagged.value.length), current: !filter.tag },
    ...[...tags].map(([k, tag]) => ({ key: `tag:${k}`, label: tag, to: tabTo(tag), count: String(counts.get(k) ?? 0), current: current === k })),
  ]
})
const hostOptions = computed<Option[]>(() => [
  { value: '', label: t('tasks.filter.all') },
  ...uniq(all.value.flatMap(hostsOf)).map((x) => ({ value: x, label: x })),
])
const siteOptions = computed<Option[]>(() => [
  { value: '', label: t('tasks.filter.all') },
  ...uniq([
    ...all.value.flatMap((x) => x.links.flatMap((l) => (l.site ? [l.site] : []))),
    ...all.value.flatMap(hostsOf).flatMap((h) => (siteOfHost.value[h] ? [siteOfHost.value[h]] : [])),
  ]).map((x) => ({ value: x, label: x })),
])
const statusOptions = computed<Option[]>(() => (['open', 'done', 'all'] as const).map((s) => ({ value: s, label: t(`tasks.status.${s}`) })))
const priorityOptions = computed<Option[]>(() => [
  { value: '', label: t('tasks.filter.all') },
  ...(['high', 'normal', 'low'] as const).map((p) => ({ value: p, label: t(`tasks.priority.${p}`) })),
])
const dueOptions = computed<Option[]>(() => [
  { value: '', label: t('tasks.filter.all') },
  ...(['overdue', 'week', 'none'] as const).map((d) => ({ value: d, label: t(`tasks.dueFilter.${d}`) })),
])
const sortOptions = computed<Option[]>(() => (['priority', 'due', 'created'] as const).map((s) => ({ value: s, label: t(`tasks.sort.${s}`) })))

async function toggle(task: Task) {
  if (busy.value.has(task.id)) {
    return
  }
  busy.value.add(task.id)
  let failed: unknown = null
  try {
    await setDone(task, task.status !== 'done')
  } catch (e) {
    failed = e
  } finally {
    busy.value.delete(task.id)
    await load()
    // After the load, which clears the error of the list: a failed button says so.
    if (failed) {
      error.value = failed
    }
  }
}
</script>

<template>
  <section class="page tasks">
    <UiPageHeader :title="t('tasks.title')">
      {{ t('tasks.intro') }}
      <template #actions>
        <UiButton
          variant="primary"
          icon="plus"
          to="/tasks/new"
        >
          {{ t('tasks.create') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="page?.problems.length"
      tone="warn"
      :title="t('tasks.problems.title')"
    >
      {{ t('tasks.problems.intro') }}
      <ul class="problems">
        <li
          v-for="p in page.problems"
          :key="p.path"
        >
          <code>{{ p.path }}</code>: {{ p.message }}
        </li>
      </ul>
    </UiNotice>
    <template v-if="page">
      <UiFilterBar
        v-if="all.length"
        role="search"
        :aria-label="t('tasks.title')"
      >
        <UiSelectField
          v-model="filter.status"
          :label="t('tasks.filter.status')"
          :options="statusOptions"
        />
        <UiSelectField
          v-model="filter.priority"
          :label="t('tasks.filter.priority')"
          :options="priorityOptions"
        />
        <UiSelectField
          v-model="filter.due"
          :label="t('tasks.filter.due')"
          :options="dueOptions"
        />
        <UiSelectField
          v-if="siteOptions.length > 1"
          v-model="filter.site"
          :label="t('tasks.filter.site')"
          :options="siteOptions"
        />
        <UiSelectField
          v-if="hostOptions.length > 1"
          v-model="filter.host"
          :label="t('tasks.filter.host')"
          :options="hostOptions"
        />
        <UiSelectField
          v-model="sort"
          :label="t('list.sort')"
          :options="sortOptions"
        />
      </UiFilterBar>
      <UiEmpty
        v-if="!all.length"
        icon="task"
        :title="t('tasks.emptyTitle')"
      >
        {{ t('tasks.empty') }}
      </UiEmpty>
      <UiBox
        v-else
        flush
      >
        <UiTabs
          v-if="tabs.length > 1"
          :tabs="tabs"
          :label="t('tasks.tabs.label')"
        />
        <UiEmpty
          v-if="!shown.length"
          icon="task"
          :title="t('tasks.noMatch')"
        />
        <ul
          v-else
          class="task-cards"
        >
          <li
            v-for="task in shown"
            :key="task.id"
          >
            <TaskCard
              :task="task"
              :today="page.today"
              :busy="busy.has(task.id)"
              :data="data"
              @toggle="toggle"
            />
          </li>
        </ul>
      </UiBox>
      <p
        v-if="filtered && all.length"
        class="count"
      >
        {{ shown.length }} / {{ all.length }}
      </p>
    </template>
  </section>
</template>

<style scoped>
.tasks {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

/* As many cards side by side as fit, each at least as wide as a phone allows. */
.task-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 20rem), 1fr));
  gap: var(--space-3);
  margin: 0;
  padding: var(--space-3);
  list-style: none;
}

.task-cards li {
  display: flex;
  min-width: 0;
}

.task-cards li > * {
  flex: 1;
}

.problems {
  margin: var(--space-2) 0 0;
  padding-left: var(--space-5);
  overflow-wrap: anywhere;
}

.count {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
