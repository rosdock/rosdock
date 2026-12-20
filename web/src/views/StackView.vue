<script setup lang="ts">
// One stack of a host (prompt 6.3, D-150): its state and the files of its folder, each compared
// with rosdock's repository. Files that may hold passwords are named, but not read (D-151).
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce, formatBytes } from '../agents'
import { ApiError } from '../api'
import TaskCount from '../components/TaskCount.vue'
import StackScan from '../components/StackScan.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { fileLook, getStack, stackLook, type StackFile, type StackPage } from '../stacks'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const name = computed(() => String(route.params.stack ?? ''))
const page = ref<StackPage | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)

async function load() {
  try {
    page.value = await getStack(host.value, name.value)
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
    if (n === '' || n === host.value) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch([host, name], () => {
  page.value = null
  void load()
})

const base = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
const path = computed(() => [
  { label: t('nav.hosts'), to: '/hosts' },
  { label: host.value, to: base.value },
  { label: t('host.tabs.stacks'), to: `${base.value}/stacks` },
  { label: name.value },
])
const facts = computed<Fact[]>(() => {
  const s = page.value?.stack
  if (!s) {
    return []
  }
  const out: Fact[] = []
  if (s.dir) {
    out.push({ key: 'dir', label: t('stacks.dir'), value: s.dir, mono: true })
  }
  if (s.project) {
    out.push({ key: 'project', label: t('stacks.projectLabel'), value: s.project, mono: true })
  }
  out.push({
    key: 'containers',
    label: t('stacks.containers'),
    value: s.containers ? t('stacks.running', { running: s.running, total: s.containers }) : t('stacks.noContainers'),
  })
  return out
})

const columns = computed<Column[]>(() => [
  { key: 'path', label: t('stacks.file'), mono: true, wrap: true },
  { key: 'kind', label: t('stacks.kind') },
  { key: 'state', label: t('stacks.compared') },
  { key: 'size', label: t('stacks.size'), align: 'end', mono: true },
])
const tooLarge = (f: StackFile) => !!f.kind && f.kind !== 'secret' && !f.readable
const rowTone = (f: StackFile) => (f.state === 'differs' || f.state === 'missing' ? 'warn' : undefined)
const hasSecret = computed(() => page.value?.stack.files?.some((f) => f.kind === 'secret'))
</script>

<template>
  <section class="page stack">
    <UiPageHeader
      :title="name"
      variant="detail"
      icon="layers"
      :path="path"
    >
      <template
        v-if="page"
        #status
      >
        <UiBadge
          :tone="stackLook[page.stack.state].tone"
          :icon="stackLook[page.stack.state].icon"
          :label="t(`stacks.states.${page.stack.state}`)"
        />
      </template>
      <template #actions>
        <TaskCount :target="{ host, stack: name }" />
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.stack.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiNotice :tone="page.stack.state === 'changed-on-host' ? 'warn' : 'info'">
        {{ t(`stacks.meaning.${page.stack.state}`) }}
      </UiNotice>
      <UiBox :title="t('stacks.about')">
        <UiFacts :facts="facts" />
      </UiBox>
      <UiBox
        flush
        :title="t('stacks.files')"
      >
        <UiBox part>
          <StackScan
            :host="host"
            :scan="page.scan"
            @done="load"
          />
        </UiBox>
        <UiTable
          v-if="page.stack.files?.length"
          :columns="columns"
          :rows="page.stack.files"
          :row-key="(f) => f.path"
          :row-tone="rowTone"
          :caption="t('stacks.files')"
        >
          <template #cell-kind="{ row }">
            {{ row.kind ? t(`stacks.kinds.${row.kind}`) : '–' }}
          </template>
          <template #cell-state="{ row }">
            <span class="lines">
              <UiBadge
                variant="plain"
                :tone="fileLook[row.state].tone"
                :icon="fileLook[row.state].icon"
                :label="t(`stacks.fileStates.${row.state}`)"
              />
              <span
                v-if="tooLarge(row)"
                class="quiet"
              >{{ t('stacks.tooLarge') }}</span>
            </span>
          </template>
          <template #cell-size="{ row }">
            {{ row.kind ? formatBytes(row.size, locale) : '–' }}
          </template>
        </UiTable>
        <UiBox
          v-if="hasSecret || page.stack.truncated"
          part
        >
          <p
            v-if="hasSecret"
            class="quiet stack-note"
          >
            {{ t('stacks.secretHint') }}
          </p>
          <p
            v-if="page.stack.truncated"
            class="quiet stack-note"
          >
            {{ t('stacks.moreFiles') }}
          </p>
        </UiBox>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.stack-note {
  margin: 0;
}
</style>
