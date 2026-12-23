<script setup lang="ts">
// The domains of all hosts (D-186): every host name of a route, every name of the labels of
// dnsweaver and every name entered by hand, by site and host, with what the DNS servers and the
// agents answer. Below the area Hosts; the tab Domains of a host shows the same for one host.
import { computed, ref } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import DomainTable from '../components/DomainTable.vue'
import PageNav from '../components/PageNav.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { type DomainAlsoFrom, listDomains, setAlsoFrom } from '../domains'
import { errorText } from '../format'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
// ?site= and ?host= open the page filtered, as the tab of a host links it.
const route = useRoute()
function first(k: string): string {
  const v = route.query[k]
  return typeof v === 'string' ? v : ''
}
const { form, page, error, go, offset, limit, load } = useList(listDomains, { site: first('site'), host: first('host'), problem: '', sort: 'name' })
const path = computed(() => [{ label: t('hosts.title'), to: '/hosts' }, { label: t('domains.title') }])

/** A value chosen before the list knows it stays selectable. */
const options = (all: string[], chosen: string): Option[] => [
  { value: '', label: t('list.all') },
  ...(chosen && !all.includes(chosen) ? [...all, chosen] : all).map((v) => ({ value: v, label: v })),
]
const siteOptions = computed(() => options(page.value?.sites ?? [], form.site))
const hostOptions = computed(() => options(page.value?.hosts ?? [], form.host))
const problemOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('domains.problemOnly') },
  { value: 'false', label: t('domains.problemNone') },
])
// Settings of names no host names any more (D-186): they count again when the name comes back.
const removing = ref('')
const removeError = ref('')
async function remove(u: DomainAlsoFrom) {
  removing.value = u.name
  removeError.value = ''
  try {
    await setAlsoFrom(u.name, [])
    await load()
  } catch (e) {
    removeError.value = errorText(e, t, te, locale.value)
  } finally {
    removing.value = ''
  }
}
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('domains.sort.name') },
  { value: 'host', label: t('domains.sort.host') },
  { value: 'site', label: t('domains.sort.site') },
])
</script>

<template>
  <section class="page domains">
    <UiPageHeader
      :title="t('domains.title')"
      :path="path"
    >
      {{ t('domains.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="page && !page.enabled"
      tone="info"
    >
      {{ t('domains.checkOffNotice') }}
      <RouterLink to="/settings/integrations">
        {{ t('domains.toSettings') }}
      </RouterLink>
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
          v-if="siteOptions.length > 2 || form.site"
          v-model="form.site"
          :label="t('domains.site')"
          :options="siteOptions"
        />
        <UiSelectField
          v-if="hostOptions.length > 2 || form.host"
          v-model="form.host"
          :label="t('domains.host')"
          :options="hostOptions"
        />
        <UiSelectField
          v-model="form.problem"
          :label="t('domains.problem')"
          :options="problemOptions"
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
          icon="globe"
          :title="t('domains.empty')"
        />
        <DomainTable
          v-else
          :rows="page.items"
          :caption="t('domains.title')"
          :lookers="page.lookers"
          @changed="load"
        />
        <PageNav
          inset
          :total="page.total"
          :offset="offset"
          :limit="limit"
          @go="go"
        />
      </template>
    </UiBox>
    <UiBox
      v-if="page?.unused?.length"
      :title="t('domains.unused.title')"
    >
      <template #intro>
        {{ t('domains.unused.intro') }}
      </template>
      <UiNotice
        v-if="removeError"
        tone="error"
        role="alert"
      >
        {{ removeError }}
      </UiNotice>
      <ul class="domains-unused">
        <li
          v-for="u in page.unused"
          :key="u.name"
        >
          <span>
            <code>{{ u.name }}</code>
            <span class="domains-unused-agents">{{ t('domains.alsoFrom.list', { agents: u.agents.join(', ') }) }}</span>
          </span>
          <UiButton
            size="sm"
            variant="secondary"
            :disabled="removing === u.name"
            :aria-label="t('domains.unused.removeFor', { name: u.name })"
            @click="remove(u)"
          >
            {{ t('domains.unused.remove') }}
          </UiButton>
        </li>
      </ul>
    </UiBox>
  </section>
</template>

<style scoped>
.domains {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.domains-unused {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.domains-unused li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.domains-unused-agents {
  display: block;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
