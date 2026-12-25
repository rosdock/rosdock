<script setup lang="ts">
// The images of a host (prompt 6.18): tags, size, age and the containers that use them; a
// filter shows the orphaned ones. A tab of the host page (D-106). Each image also says what its
// containers wait for, an update or a higher tag, with a link to the updates of the host (D-129).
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
import UpdateState from '../components/UpdateState.vue'
import { errorText } from '../format'
import { listImages, shortID } from '../hosts'
import { useText } from '../i18n'
import { needsAction } from '../updates'
import { useList } from '../useList'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listImages(host.value, q), { orphaned: '', sort: 'name' }, host)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`
const updatesLink = computed(() => ({ path: '/updates', query: { host: host.value } }))

const useOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('images.orphaned') },
  { value: 'false', label: t('images.used') },
])
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('images.sort.name') },
  { value: '-size', label: t('images.sort.size') },
  { value: 'created', label: t('images.sort.created') },
])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('images.name'), mono: true, wrap: true },
  { key: 'update', label: t('images.update'), wrap: true },
  { key: 'size', label: t('images.size'), align: 'end', mono: true },
  { key: 'usedBy', label: t('images.usedBy') },
  { key: 'created', label: t('images.created') },
])
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.images') }}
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
        :label="t('images.use')"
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
      <UiEmpty
        v-if="page.total === 0"
        icon="layers"
        :title="t('images.empty')"
      />
      <p
        v-if="page.total"
        class="quiet images-hint"
      >
        {{ t('images.builtHint') }}
      </p>
      <UiTable
        v-if="page.total"
        :columns="columns"
        :rows="page.items"
        :row-key="(i) => i.id"
        :caption="t('host.tabs.images')"
      >
        <template #cell-name="{ row }">
          <span
            v-if="row.tags?.length"
            class="lines"
          >
            <span
              v-for="tag in row.tags"
              :key="tag"
            >{{ tag }}</span>
          </span>
          <span
            v-else
            class="quiet"
          >{{ t('images.untagged') }}</span>
          <span class="quiet"> · {{ shortID(row.id) }}</span>
        </template>
        <template #cell-update="{ row }">
          <span
            v-if="row.update"
            class="lines"
          >
            <UpdateState :status="{ state: row.update, newer: row.newer }" />
            <RouterLink
              v-if="needsAction(row.update)"
              :to="updatesLink"
            >{{ t('images.toUpdates') }}</RouterLink>
          </span>
          <span
            v-else
            class="quiet"
          >–</span>
        </template>
        <template #cell-size="{ row }">
          {{ formatBytes(row.size_bytes, locale) }}
        </template>
        <template #cell-usedBy="{ row }">
          <UiBadge
            v-if="row.orphaned"
            tone="warn"
            variant="plain"
            :label="t('images.orphanedTag')"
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
.images-hint {
  margin: 0;
  padding: var(--space-3) var(--space-4);
  font-size: var(--text-sm);
}
</style>
