<script setup lang="ts">
// The domains of one host (D-186): the names its routes, its labels of dnsweaver and its
// settings name, with what the DNS servers and the agents answer. A tab of the host page; the
// page Domains shows those of all hosts.
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import DomainTable from '../components/DomainTable.vue'
import PageNav from '../components/PageNav.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { listDomains } from '../domains'
import { errorText } from '../format'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit, load } = useList((q) => listDomains({ ...q, host: host.value }), { problem: '', sort: 'name' }, host)
const problemOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('domains.problemOnly') },
  { value: 'false', label: t('domains.problemNone') },
])
/** Without the check on for this host there are no answers: say where to switch it on. */
const unchecked = computed(() => page.value?.items.length && page.value.items.every((r) => !r.checked))
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.domains') }}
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
        v-model="form.problem"
        :label="t('domains.problem')"
        :options="problemOptions"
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
        v-if="unchecked"
        tone="info"
      >
        {{ t('domains.hostCheckOff') }}
        <RouterLink :to="`/hosts/${encodeURIComponent(host)}/settings`">
          {{ t('domains.toHostSettings') }}
        </RouterLink>
      </UiNotice>
      <UiEmpty
        v-if="page.total === 0"
        icon="globe"
        :title="t('domains.empty')"
      />
      <DomainTable
        v-else
        :rows="page.items"
        :caption="t('host.tabs.domains')"
        :lookers="page.lookers"
        no-host
        @changed="load"
      />
      <PageNav
        inset
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
      <p class="host-domains-all">
        <RouterLink :to="`/domains?host=${encodeURIComponent(host)}`">
          {{ t('domains.allHosts') }}
        </RouterLink>
      </p>
    </template>
  </section>
</template>

<style scoped>
/* At the bottom of the box of the tabs, which has no padding of its own, like the page count. */
.host-domains-all {
  margin: 0;
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-line-soft);
}
</style>
