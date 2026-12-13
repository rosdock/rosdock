<script setup lang="ts">
// Machines with the number and state of their guests (6.24, D-99). No sum of the Docker
// values of the guests: they do not add up.
import { formatNumber } from '../format'
import { useText } from '../i18n'
import type { MachineRow } from '../view'

defineProps<{ machines: MachineRow[]; showSite?: boolean }>()
const { t, locale } = useText()
const n = (v: number) => formatNumber(v, locale.value)
</script>

<template>
  <table class="table agents-table">
    <thead>
      <tr>
        <th scope="col">
          {{ t('machines.name') }}
        </th>
        <th
          v-if="showSite"
          scope="col"
        >
          {{ t('hosts.site') }}
        </th>
        <th scope="col">
          {{ t('machines.guests') }}
        </th>
        <th scope="col">
          {{ t('machines.state') }}
        </th>
      </tr>
    </thead>
    <tbody>
      <tr
        v-for="m in machines"
        :key="m.name"
        :class="{ 'reach-error': m.unreachable > 0 }"
      >
        <th
          scope="row"
          :data-label="t('machines.name')"
        >
          <RouterLink :to="`/machines/${encodeURIComponent(m.name)}`">
            {{ m.name }}
          </RouterLink>
        </th>
        <td
          v-if="showSite"
          :data-label="t('hosts.site')"
        >
          <RouterLink
            v-if="m.site"
            :to="`/sites/${encodeURIComponent(m.site)}`"
          >
            {{ m.site }}
          </RouterLink>
          <span v-else>–</span>
        </td>
        <td :data-label="t('machines.guests')">
          {{ t('machines.guestCount', { count: m.guests.length, hosts: n(m.hosts) }) }}
        </td>
        <td :data-label="t('machines.state')">
          <span
            v-if="m.unreachable"
            class="tag tag-error"
          >{{ t('machines.unreachable', { count: m.unreachable }) }}</span>
          <span
            v-else-if="m.hosts"
            class="tag tag-ok"
          >{{ t('machines.allReachable') }}</span>
          <span
            v-else
            class="tag tag-muted"
          >{{ t('machines.noAgents') }}</span>
        </td>
      </tr>
    </tbody>
  </table>
</template>
