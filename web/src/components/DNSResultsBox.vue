<script setup lang="ts">
// The results of the DNS check (D-162) for some names: at a container those of its labels, at a
// host those entered by hand. Each name once per DNS server, with its answers and a hint at
// split DNS when the DNS servers answer differently.
import { computed } from 'vue'
import { recordKey, splitAnswers, toneOf, type DNSResult } from '../dnscheck'
import { formatAgo } from '../format'
import { useText } from '../i18n'
import UiBadge from './ui/UiBadge.vue'
import UiBox from './ui/UiBox.vue'
import UiTable, { type Column } from './ui/UiTable.vue'

const props = defineProps<{ results: DNSResult[]; intro: string }>()
const { t, locale } = useText()

/** The records that the DNS servers answer differently: a hint at split DNS, no finding. */
const split = computed(() => splitAnswers(props.results))
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('container.dns.name'), mono: true, wrap: true },
  { key: 'server', label: t('dnsCheck.result.server') },
  { key: 'state', label: t('dnsCheck.result.state'), wrap: true },
  { key: 'answers', label: t('dnsCheck.result.answers'), wrap: true },
  { key: 'at', label: t('dnsCheck.result.at') },
])
function stateText(r: DNSResult): string {
  const s = t(`dnsCheck.state.${r.state}`)
  return r.code ? `${s}: ${t(`dnsCheck.code.${r.code}`)}` : s
}
</script>

<template>
  <UiBox
    flush
    :title="t('dnsCheck.result.title')"
  >
    <template #intro>
      {{ intro }}
    </template>
    <UiTable
      :columns="columns"
      :rows="results"
      :row-key="(r) => `${r.name}|${r.type ?? ''}|${r.target ?? ''}|${r.server}`"
      :caption="t('dnsCheck.result.title')"
    >
      <template #cell-server="{ row }">
        {{ row.server }}
        <span
          v-if="row.quiet"
          class="dns-result-note"
        >{{ t('dnsCheck.result.quiet') }}</span>
      </template>
      <template #cell-state="{ row }">
        <UiBadge
          variant="plain"
          :tone="toneOf(row)"
          :label="stateText(row)"
        />
        <span
          v-if="split.has(recordKey(row))"
          class="dns-result-note"
        >{{ t('dnsCheck.result.split') }}</span>
      </template>
      <template #cell-answers="{ row }">
        <span
          v-if="row.answers?.length"
          class="dns-result-lines"
        >
          <code
            v-for="(a, i) in row.answers"
            :key="i"
          >{{ a }}</code>
          <span v-if="row.more">{{ t('dnsCheck.result.more') }}</span>
        </span>
        <span
          v-if="row.expect || row.target"
          class="dns-result-note"
        >{{ t('dnsCheck.result.expect', { target: row.expect || row.target }) }}</span>
      </template>
      <template #cell-at="{ row }">
        {{ row.at ? formatAgo(row.at, Date.now(), locale) : '' }}
      </template>
    </UiTable>
  </UiBox>
</template>

<style scoped>
.dns-result-note {
  display: block;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.dns-result-lines {
  display: flex;
  flex-direction: column;
  overflow-wrap: anywhere;
}
</style>
