<script setup lang="ts">
// The volumes of a host (prompt 6.18): with their size from system/df and the containers
// that use them; a filter shows the orphaned ones. A tab of the host page (D-106).
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { formatBytes } from '../agents'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { findingsOf } from '../findings'
import { errorText } from '../format'
import { listVolumes, unnamed } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listVolumes(host.value, q), { orphaned: '', sort: 'name' }, host)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`

/** Volumes of this page without a name of their own: a notice leads to the findings, which say why that is risky (D-159). */
const unnamedCount = computed(() => (page.value?.items ?? []).filter(unnamed).length)

const useOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('volumes.orphaned') },
  { value: 'false', label: t('volumes.used') },
])
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('volumes.sort.name') },
  { value: '-size', label: t('volumes.sort.size') },
  { value: '-created', label: t('volumes.sort.created') },
])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('volumes.name'), mono: true, wrap: true },
  { key: 'size', label: t('volumes.size'), align: 'end', mono: true },
  { key: 'usedBy', label: t('volumes.usedBy') },
  { key: 'created', label: t('volumes.created') },
])
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.volumes') }}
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
        v-model="form.orphaned"
        :label="t('volumes.use')"
        :options="useOptions"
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
      <UiNotice
        v-if="unnamedCount"
        tone="warn"
      >
        {{ t('volumes.unnamed', { count: unnamedCount }) }}
        <RouterLink :to="findingsOf(host, 'volume.*')">
          {{ t('volumes.toFindings') }}
        </RouterLink>
      </UiNotice>
      <UiEmpty
        v-if="page.total === 0"
        icon="database"
        :title="t('volumes.empty')"
      />
      <UiTable
        v-else
        :columns="columns"
        :rows="page.items"
        :row-key="(v) => v.name"
        :caption="t('host.tabs.volumes')"
      >
        <template #cell-name="{ row }">
          <span :class="{ 'volumes-number': unnamed(row) }">{{ row.name }}</span>
          <UiBadge
            v-if="unnamed(row)"
            class="volumes-unnamed"
            tone="warn"
            variant="plain"
            :label="t('volumes.unnamedTag')"
          />
          <span
            v-if="row.project"
            class="quiet"
          > · {{ row.project }}</span>
          <span
            v-if="row.driver !== 'local'"
            class="quiet"
          > · {{ row.driver }}</span>
        </template>
        <template #cell-size="{ row }">
          {{ row.size_bytes >= 0 ? formatBytes(row.size_bytes, locale) : '–' }}
        </template>
        <template #cell-usedBy="{ row }">
          <UiBadge
            v-if="row.orphaned"
            tone="warn"
            variant="plain"
            :label="t('volumes.orphanedTag')"
          />
          <span
            v-else
            class="lines"
          >
            <RouterLink
              v-for="c in row.used_by"
              :key="c"
              :to="containerLink(c)"
            >
              {{ c }}
            </RouterLink>
          </span>
        </template>
        <template #cell-created="{ row }">
          <TimeText :iso="row.created" />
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
/* A number of 64 digits breaks anywhere, but keeps a width that can be read. */
.volumes-number {
  display: inline-block;
  min-width: 16ch;
  overflow-wrap: anywhere;
}

.volumes-unnamed {
  font-family: var(--font-sans);
}
</style>
