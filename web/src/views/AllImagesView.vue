<script setup lang="ts">
// All images of all hosts with their age (prompt 2.1, D-129), the oldest first: an image
// that was built long ago and has no newer one may no longer be maintained. "Long ago" is
// the setting stale_after_days on the page "Registries and updates" (0: never). An image in
// use can be checked at its registry at once (D-141).
import { computed, onMounted, ref } from 'vue'
import { formatBytes } from '../agents'
import CheckRefsButton from '../components/CheckRefsButton.vue'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import UpdateState from '../components/UpdateState.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { listHosts, shortID } from '../hosts'
import { useText } from '../i18n'
import { listAllImages, shortRef, type AllImageRow } from '../updates'
import { useList } from '../useList'
import { RouterLink } from 'vue-router'

const { t, te, locale } = useText()
const { form, page, error, go, offset, limit } = useList(listAllImages, { host: '', stale: '', orphaned: '', sort: '-age' })
const path = computed(() => [{ label: t('updates.title'), to: '/updates' }, { label: t('allImages.title') }])

const hosts = ref<string[]>([])
onMounted(async () => {
  try {
    hosts.value = (await listHosts({ limit: 500, sort: 'name' })).items.map((h) => h.name)
  } catch {
    // without the list the filter offers only "all"
  }
})

const hostOptions = computed<Option[]>(() => {
  const all = form.host && !hosts.value.includes(form.host) ? [...hosts.value, form.host] : hosts.value
  return [{ value: '', label: t('list.all') }, ...all.map((h) => ({ value: h, label: h }))]
})
const staleOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('allImages.staleOnly') },
  { value: 'false', label: t('allImages.freshOnly') },
])
const useOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('images.orphaned') },
  { value: 'false', label: t('images.used') },
])
const sortOptions = computed<Option[]>(() => [
  { value: '-age', label: t('allImages.sort.oldest') },
  { value: 'age', label: t('allImages.sort.newest') },
  { value: 'name', label: t('images.sort.name') },
  { value: '-size', label: t('images.sort.size') },
  { value: 'host', label: t('allImages.sort.host') },
])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('images.name'), mono: true, wrap: true },
  { key: 'age', label: t('allImages.age') },
  { key: 'state', label: t('updates.state'), wrap: true },
  { key: 'usedBy', label: t('images.usedBy') },
  { key: 'size', label: t('images.size'), align: 'end', mono: true },
  { key: 'actions', label: t('updates.actions'), hideLabel: true, action: true },
])

const hostLink = (host: string) => `/hosts/${encodeURIComponent(host)}`
const containerLink = (host: string, name: string) => `${hostLink(host)}/containers/${encodeURIComponent(name)}`
const ageText = (r: AllImageRow) => t('allImages.days', { count: r.age_days })
</script>

<template>
  <section class="page all-images">
    <UiPageHeader
      :title="t('allImages.title')"
      :path="path"
    >
      {{ t('allImages.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiBox flush>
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
          v-if="hostOptions.length > 2 || form.host"
          v-model="form.host"
          :label="t('allImages.host')"
          :options="hostOptions"
        />
        <UiSelectField
          v-model="form.stale"
          :label="t('allImages.stale')"
          :options="staleOptions"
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
      <template v-if="page">
        <UiEmpty
          v-if="page.total === 0"
          icon="layers"
          :title="t('images.empty')"
        />
        <UiTable
          v-else
          :columns="columns"
          :rows="page.items"
          :row-key="(i) => `${i.host}/${i.id}`"
          :caption="t('allImages.title')"
        >
          <template #cell-name="{ row }">
            <span class="lines">
              <template v-if="row.tags?.length">
                <span
                  v-for="tag in row.tags"
                  :key="tag"
                >{{ shortRef(tag) }}</span>
              </template>
              <span
                v-else
                class="quiet"
              >{{ t('images.untagged') }} · {{ shortID(row.id) }}</span>
              <RouterLink
                class="all-images-host"
                :to="`${hostLink(row.host)}/images`"
              >{{ row.host }}</RouterLink>
            </span>
          </template>
          <template #cell-age="{ row }">
            <span
              v-if="row.age_days >= 0"
              class="lines"
            >
              <span v-if="row.stale">
                <UiBadge
                  tone="warn"
                  icon="clock"
                  variant="plain"
                  :label="ageText(row)"
                />
              </span>
              <span v-else>{{ ageText(row) }}</span>
              <TimeText
                class="quiet"
                :iso="row.created"
              />
            </span>
            <span
              v-else
              class="quiet"
            >{{ t('allImages.unknownAge') }}</span>
          </template>
          <template #cell-state="{ row }">
            <UpdateState
              v-if="row.state"
              :status="{ state: row.state }"
            />
            <span v-else>–</span>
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
                :to="containerLink(row.host, c)"
              >
                {{ c }}
              </RouterLink>
            </span>
          </template>
          <template #cell-size="{ row }">
            {{ formatBytes(row.size_bytes, locale) }}
          </template>
          <template #cell-actions="{ row }">
            <CheckRefsButton
              v-if="row.ref"
              :refs="[row.ref]"
              :waiting="row.checking"
              :checked="row.checked"
              :label="t('updates.checkOne.image', { image: shortRef(row.ref) })"
            />
            <span v-else />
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
      <p
        v-else-if="!error"
        class="quiet all-images-loading"
      >
        {{ t('common.loading') }}
      </p>
    </UiBox>
  </section>
</template>

<style scoped>
.all-images {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.all-images-host {
  font-family: var(--font-sans);
  font-size: var(--text-sm);
}

.all-images-loading {
  padding: var(--space-4);
}
</style>
