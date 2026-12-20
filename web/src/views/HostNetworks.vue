<script setup lang="ts">
// The networks of a host (prompt 6.18): driver, ranges and members, empty networks too. A
// tab of the host page (D-106).
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import PageNav from '../components/PageNav.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { listNetworks, type NetworkRow } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listNetworks(host.value, q), { empty: '', sort: 'name' }, host)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`

/** Docker makes three networks itself on every host, and nobody can remove them: people ask
 *  why they are there and often have no members. No other network may have these names. */
const builtin = computed<Record<string, string>>(() => ({
  none: t('networks.builtin.none'),
  host: t('networks.builtin.host'),
  bridge: t('networks.builtin.bridge'),
}))
function hint(n: NetworkRow): string {
  const text = Object.hasOwn(builtin.value, n.name) ? builtin.value[n.name] : undefined
  return text && n.empty ? `${text} ${t('networks.builtin.empty')}` : (text ?? '')
}

const memberOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  { value: 'true', label: t('networks.emptyOnly') },
  { value: 'false', label: t('networks.withMembers') },
])
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('networks.sort.name') },
  { value: 'driver', label: t('networks.sort.driver') },
  { value: '-members', label: t('networks.sort.members') },
])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('networks.name'), mono: true, wrap: true },
  { key: 'driver', label: t('networks.driver') },
  { key: 'subnets', label: t('networks.subnets') },
  { key: 'members', label: t('networks.members') },
])
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.networks') }}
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
        v-model="form.empty"
        :label="t('networks.members')"
        :options="memberOptions"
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
        icon="network"
        :title="t('networks.empty')"
      />
      <UiTable
        v-else
        :columns="columns"
        :rows="page.items"
        :row-key="(n) => n.id"
        :caption="t('host.tabs.networks')"
      >
        <template #cell-name="{ row }">
          {{ row.name }}
          <UiBadge
            v-if="row.internal"
            tone="quiet"
            variant="plain"
            icon="network"
            :label="t('networks.internal')"
          />
          <span
            v-if="hint(row)"
            class="quiet networks-hint"
          >{{ hint(row) }}</span>
        </template>
        <template #cell-driver="{ row }">
          {{ row.driver }}<span
            v-if="row.scope && row.scope !== 'local'"
            class="quiet"
          > · {{ row.scope }}</span>
        </template>
        <template #cell-subnets="{ row }">
          <span
            v-if="row.subnets?.length"
            class="lines"
          >
            <span
              v-for="s in row.subnets"
              :key="s.subnet"
            ><code>{{ s.subnet }}</code><span
              v-if="s.gateway"
              class="quiet"
            > · {{ t('networks.gateway', { gateway: s.gateway }) }}</span></span>
          </span>
          <span v-else>–</span>
        </template>
        <template #cell-members="{ row }">
          <UiBadge
            v-if="row.empty"
            tone="quiet"
            variant="plain"
            :label="t('networks.emptyTag')"
          />
          <span
            v-else
            class="lines"
          >
            <span
              v-for="m in row.members"
              :key="m.container"
            >
              <RouterLink :to="containerLink(m.container)">{{ m.container }}</RouterLink><span
                v-for="ip in [m.ipv4, m.ipv6].filter(Boolean)"
                :key="ip"
                class="quiet"
              > · <code>{{ ip }}</code></span>
            </span>
          </span>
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
.networks-hint {
  display: block;
  max-width: 48ch;
  font-family: var(--font-sans);
  font-size: var(--text-sm);
  font-weight: var(--weight-normal);
}
</style>
