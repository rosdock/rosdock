<script setup lang="ts">
// Machines (6.24, D-98): physical computers with their guests, filtered and sorted on the
// server. A new machine goes into the global settings file, as a commit.
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import MachineForm from '../components/MachineForm.vue'
import MachineTable from '../components/MachineTable.vue'
import PageNav from '../components/PageNav.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { useList } from '../useList'
import { listMachines, listSites, NONE } from '../view'

const { t, te, locale } = useText()
const router = useRouter()
const { form, page, error, go, offset, limit } = useList(listMachines, { sort: 'site', site: '' })
const sites = ref<string[]>([])
const creating = ref(false)
onMounted(async () => {
  try {
    sites.value = (await listSites()).items.map((c) => c.name)
  } catch {
    // without the list the filter and the suggestions stay empty
  }
})

const sortOptions = computed<Option[]>(() => [
  { value: 'site', label: t('machines.sort.site') },
  { value: 'name', label: t('machines.sort.name') },
  { value: '-guests', label: t('machines.sort.guests') },
])
const siteOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...sites.value.map((s) => ({ value: s, label: s })),
  { value: NONE, label: t('sites.without') },
])

async function created(name: string) {
  creating.value = false
  await router.push(`/machines/${encodeURIComponent(name)}`)
}
</script>

<template>
  <section class="page machines">
    <UiPageHeader :title="t('machines.title')">
      {{ t('machines.intro') }}
      <template #actions>
        <UiButton
          v-if="!creating"
          variant="primary"
          icon="plus"
          @click="creating = true"
        >
          {{ t('machines.create') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiBox
      v-if="creating"
      :title="t('machines.create')"
    >
      <MachineForm
        :sites="sites"
        @saved="created"
        @cancel="creating = false"
      />
    </UiBox>
    <UiFilterBar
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
        v-model="form.sort"
        :label="t('list.sort')"
        :options="sortOptions"
      />
      <UiSelectField
        v-if="sites.length"
        v-model="form.site"
        :label="t('hosts.site')"
        :options="siteOptions"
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
        icon="machine"
        :title="form.q || form.site ? t('machines.noMatch') : t('machines.emptyTitle')"
      >
        <template v-if="!form.q && !form.site">
          {{ t('machines.empty') }}
        </template>
      </UiEmpty>
      <UiBox
        v-else
        flush
      >
        <MachineTable
          :machines="page.items"
          show-site
          :caption="t('machines.title')"
        />
      </UiBox>
      <PageNav
        v-if="page.total > 0"
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
    </template>
  </section>
</template>

<style scoped>
.machines {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
