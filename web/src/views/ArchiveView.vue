<script setup lang="ts">
// The archive (B2.4, D-189): the stacks that were removed from their host into the archive of the
// repository, the newest first. Each leads to its files, which can be read there, and from where
// an entry is deleted for good.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { debounce } from '../agents'
import TimeText from '../components/TimeText.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { archivePath, getArchive, type ArchiveList } from '../remove'

const { t, te, locale } = useText()
const route = useRoute()
const list = ref<ArchiveList | null>(null)
const error = ref<unknown>(null)
/** The entry deleted on its page just before, named on the way back here. */
const deleted = computed(() => (typeof route.query.deleted === 'string' ? route.query.deleted : ''))

async function load() {
  try {
    list.value = await getArchive()
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  // A remove that ends, or a commit from elsewhere, changes the archive.
  off = on('repo', () => later())
})
onBeforeUnmount(() => off?.())

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('archive.name'), wrap: true },
  { key: 'host', label: t('archive.host') },
  { key: 'archived', label: t('archive.archived') },
  { key: 'actor', label: t('archive.actor') },
  { key: 'files', label: t('archive.files'), align: 'end', mono: true },
])
</script>

<template>
  <section class="page archive">
    <UiPageHeader
      :title="t('archive.title')"
      icon="archive"
    />
    <UiNotice
      v-if="deleted"
      tone="ok"
      role="status"
    >
      {{ t('archive.deletedDone', { name: deleted }) }}
    </UiNotice>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <p class="quiet archive-intro">
      {{ t('archive.intro') }}
    </p>
    <template v-if="list">
      <UiEmpty
        v-if="!list.items.length"
        icon="archive"
        :title="t('archive.empty')"
      >
        {{ t('archive.emptyText') }}
      </UiEmpty>
      <UiBox
        v-else
        flush
        :title="t('archive.entries')"
      >
        <UiTable
          :columns="columns"
          :rows="list.items"
          :row-key="(e) => `${e.host}/${e.name}`"
          :caption="t('archive.entries')"
        >
          <template #cell-name="{ row }">
            <span class="lines">
              <RouterLink :to="archivePath(row.host, row.name)">{{ row.name }}</RouterLink>
              <UiBadge
                v-if="row.without_volumes"
                variant="plain"
                tone="warn"
                :label="t('archive.withoutVolumes')"
              />
            </span>
          </template>
          <template #cell-archived="{ row }">
            <TimeText :iso="row.archived" />
          </template>
        </UiTable>
        <UiBox
          v-if="list.truncated"
          part
        >
          <p class="quiet archive-note">
            {{ t('archive.truncated') }}
          </p>
        </UiBox>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.archive {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.archive-intro,
.archive-note {
  margin: 0;
}
</style>
