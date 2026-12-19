<script setup lang="ts">
// The stacks of a host (prompt 6.3, D-150), a tab of the host page: every Compose project with
// what runs of it, where its folder is and whether its files are the same as in rosdock's
// repository.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import StackScan from '../components/StackScan.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getStacks, stackLook, type Stack, type StacksPage } from '../stacks'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<StacksPage | null>(null)
const error = ref<unknown>(null)

async function load() {
  try {
    page.value = await getStacks(host.value)
    error.value = null
  } catch (e) {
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
watch(host, () => {
  page.value = null
  void load()
})

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('stacks.name') },
  { key: 'state', label: t('stacks.state') },
  { key: 'containers', label: t('stacks.containers') },
  { key: 'dir', label: t('stacks.dir'), mono: true, wrap: true },
])
const base = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
const rowTone = (s: Stack) => (s.state === 'changed-on-host' ? 'warn' : undefined)
const key = (s: Stack) => `${s.name}/${s.dir ?? ''}`
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.stacks') }}
    </h2>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiBox part>
        <p class="stacks-intro">
          {{ t('stacks.intro') }}
        </p>
        <StackScan
          :host="host"
          :scan="page.scan"
          :stacks="page.stacks"
          @done="load"
        />
      </UiBox>
      <UiEmpty
        v-if="page.stacks.length === 0"
        icon="layers"
        :title="t('stacks.empty')"
      >
        {{ t('stacks.emptyText') }}
      </UiEmpty>
      <UiTable
        v-else
        :columns="columns"
        :rows="page.stacks"
        :row-key="key"
        :row-tone="rowTone"
        :caption="t('host.tabs.stacks')"
      >
        <template #cell-name="{ row }">
          <span class="lines">
            <span v-if="row.outside">{{ row.name }}</span>
            <RouterLink
              v-else
              :to="`${base}/stacks/${encodeURIComponent(row.name)}`"
            >
              {{ row.name }}
            </RouterLink>
            <span
              v-if="row.project"
              class="quiet"
            >{{ t('stacks.project', { project: row.project }) }}</span>
          </span>
        </template>
        <template #cell-state="{ row }">
          <UiBadge
            variant="plain"
            :tone="stackLook[row.state].tone"
            :icon="stackLook[row.state].icon"
            :label="t(`stacks.states.${row.state}`)"
          />
        </template>
        <template #cell-containers="{ row }">
          <span v-if="row.containers">{{ t('stacks.running', { running: row.running, total: row.containers }) }}</span>
          <span
            v-else
            class="quiet"
          >{{ t('stacks.noContainers') }}</span>
        </template>
        <template #cell-dir="{ row }">
          <span class="lines">
            <span>{{ row.dir ?? '–' }}</span>
            <span
              v-if="row.outside && row.dir"
              class="quiet stacks-note"
            >{{ t('stacks.outside') }}</span>
          </span>
        </template>
      </UiTable>
      <UiBox
        v-if="page.no_compose?.length"
        part
      >
        <UiDetails :summary="t('stacks.noCompose', { count: page.no_compose.length })">
          <p>{{ t('stacks.noComposeText') }}</p>
          <ul>
            <li
              v-for="c in page.no_compose"
              :key="c"
            >
              <RouterLink :to="`${base}/containers/${encodeURIComponent(c)}`">
                {{ c }}
              </RouterLink>
            </li>
          </ul>
        </UiDetails>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.stacks-intro {
  margin: 0 0 var(--space-3);
}

.stacks-note {
  font-family: var(--font-sans);
}
</style>
