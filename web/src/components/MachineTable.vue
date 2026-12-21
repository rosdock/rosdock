<script setup lang="ts">
// Machines with the number and state of their guests (6.24, D-99). No sum of the Docker
// values of the guests: they do not add up.
import { computed } from 'vue'
import { formatNumber } from '../format'
import { useText } from '../i18n'
import type { MachineRow } from '../view'
import UiBadge from './ui/UiBadge.vue'
import UiTable, { type Column } from './ui/UiTable.vue'
import { RouterLink } from 'vue-router'

const props = defineProps<{ machines: MachineRow[]; showSite?: boolean; caption: string }>()
const { t, locale } = useText()
const n = (v: number) => formatNumber(v, locale.value)

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('machines.name') },
  ...(props.showSite ? [{ key: 'site', label: t('hosts.site') }] : []),
  { key: 'guests', label: t('machines.guests') },
  { key: 'state', label: t('machines.state') },
])
</script>

<template>
  <UiTable
    :columns="columns"
    :rows="machines"
    :row-key="(m) => m.name"
    :row-tone="(m) => (m.unreachable > 0 ? 'error' : undefined)"
    :caption="caption"
  >
    <template #cell-name="{ row: m }">
      <RouterLink :to="`/machines/${encodeURIComponent(m.name)}`">
        {{ m.name }}
      </RouterLink>
    </template>
    <template #cell-site="{ row: m }">
      <RouterLink
        v-if="m.site"
        :to="`/sites/${encodeURIComponent(m.site)}`"
      >
        {{ m.site }}
      </RouterLink>
      <span v-else>–</span>
    </template>
    <template #cell-guests="{ row: m }">
      {{ t('machines.guestCount', { count: m.guests.length, hosts: n(m.hosts) }) }}
    </template>
    <template #cell-state="{ row: m }">
      <UiBadge
        v-if="m.unreachable"
        tone="error"
        variant="plain"
        :label="t('machines.unreachable', { count: m.unreachable })"
      />
      <UiBadge
        v-else-if="m.hosts"
        tone="ok"
        variant="plain"
        :label="t('machines.allReachable')"
      />
      <UiBadge
        v-else
        tone="quiet"
        variant="plain"
        :label="t('machines.noAgents')"
      />
    </template>
  </UiTable>
</template>
