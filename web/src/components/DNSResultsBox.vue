<script setup lang="ts">
// The results of the DNS check (D-162) for some names: at a container those of its labels and of
// the routes of every proxy, each with where it comes from (D-185), at a host those entered by hand. Each name once per DNS server, with its answers and a hint at
// split DNS when the DNS servers answer differently. The agents that look the names up at the
// DNS server of their own system (D-171) stand as "View of <host>".
import { computed } from 'vue'
import { codeText, recordKey, rowKey, splitAnswers, toneOf, type DNSResult } from '../dnscheck'
import { formatAgo } from '../format'
import { useText } from '../i18n'
import UiBadge from './ui/UiBadge.vue'
import UiBox from './ui/UiBox.vue'
import UiTable, { type Column } from './ui/UiTable.vue'

const props = defineProps<{ results: DNSResult[]; intro: string }>()
const { t, te, locale } = useText()

/** The records that the DNS servers answer differently: a hint at split DNS, no finding. */
const split = computed(() => splitAnswers(props.results))
/** The hint stands at the answers that differ, not at a row without an answer. */
const splitAt = (r: DNSResult) => split.value.has(recordKey(r)) && (r.state === 'ok' || r.state === 'missing' || r.state === 'other-target')
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('container.dns.name'), wrap: true },
  { key: 'server', label: t('dnsCheck.result.server') },
  { key: 'state', label: t('dnsCheck.result.state'), wrap: true },
  { key: 'answers', label: t('dnsCheck.result.answers'), wrap: true },
  { key: 'at', label: t('dnsCheck.result.at') },
])
/** Where a name comes from: dnsweaver or the route of a proxy (D-185); nothing for one by hand. */
function sourceText(r: DNSResult): string {
  if (!r.source) {
    return ''
  }
  if (r.source === 'dnsweaver') {
    return t('dnsCheck.result.sourceDNSWeaver')
  }
  return t('dnsCheck.result.sourceRoute', { proxy: te(`routes.kinds.${r.source}`) ? t(`routes.kinds.${r.source}`) : r.source })
}
function stateText(r: DNSResult): string {
  const s = t(`dnsCheck.state.${r.state}`)
  return r.code ? `${s}: ${codeText(r, t, te)}` : s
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
      :row-key="rowKey"
      :caption="t('dnsCheck.result.title')"
    >
      <template #cell-name="{ row }">
        <code>{{ row.name }}</code>
        <span
          v-if="row.source"
          class="dns-result-note"
        >{{ sourceText(row) }}</span>
      </template>
      <template #cell-server="{ row }">
        <template v-if="row.view">
          {{ t('dnsCheck.result.view', { host: row.view }) }}
          <span
            v-if="row.server"
            class="dns-result-note"
          >{{ t('dnsCheck.result.viewServer', { address: row.server }) }}</span>
        </template>
        <template v-else>
          {{ row.server }}
        </template>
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
          v-if="splitAt(row)"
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
