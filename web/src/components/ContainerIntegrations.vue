<script setup lang="ts">
// What other services do with a container, from its labels (D-147): when Sablier stops and
// wakes it (D-148), the DNS records dnsweaver should create for it (D-149), and what the DNS
// check found for them (D-162). Nothing is shown for a container without such labels.
import { computed } from 'vue'
import { recordKey, splitAnswers, toneOf, type DNSResult } from '../dnscheck'
import { formatAgo } from '../format'
import { useText } from '../i18n'
import { weekdays } from '../integrations'
import { address, type RoutesPage, type Sleeper } from '../routes'
import UiBadge from './ui/UiBadge.vue'
import UiBox from './ui/UiBox.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTable, { type Column } from './ui/UiTable.vue'

const props = defineProps<{ host: string; sleeper?: Sleeper; dns?: RoutesPage['dns']; dnsCheck?: DNSResult[] | null }>()
const { t, locale } = useText()

const facts = computed<Fact[]>(() => {
  const s = props.sleeper
  if (!s) {
    return []
  }
  const sessions = [...new Set((s.wakes ?? []).map((w) => w.session || t('container.sablier.sessionDefault')))]
  return [
    { key: 'groups', label: t('container.sablier.groups'), value: s.groups?.join(', ') },
    {
      key: 'hours',
      label: t('container.sablier.hours'),
      value: s.running_hours && t('container.sablier.hoursText', { days: s.running_days ? weekdays(s.running_days, locale.value) : 'all', hours: s.running_hours }),
    },
    { key: 'session', label: t('container.sablier.session'), value: sessions.join(', ') },
    { key: 'wakes', label: t('container.sablier.wakes'), value: t('container.sablier.noWakes') },
  ]
})
const wakes = computed(() => [...new Set((props.sleeper?.wakes ?? []).flatMap((w) => address(w)))])

const records = computed(() => props.dns?.records ?? [])
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('container.dns.name'), mono: true, wrap: true },
  { key: 'type', label: t('container.dns.type') },
  { key: 'target', label: t('container.dns.target'), wrap: true },
])

const checked = computed(() => props.dnsCheck ?? [])
/** The records that the DNS servers answer differently: a hint at split DNS, no finding. */
const split = computed(() => splitAnswers(checked.value))
const checkColumns = computed<Column[]>(() => [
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
    v-if="sleeper"
    :title="t('container.sablier.title')"
  >
    <div class="integration">
      <p class="integration-text">
        {{ t('container.sablier.intro') }}
      </p>
      <UiFacts :facts="facts">
        <template
          v-if="wakes.length"
          #wakes
        >
          <span class="integration-lines">
            <code
              v-for="a in wakes"
              :key="a"
            >{{ a }}</code>
          </span>
        </template>
      </UiFacts>
      <UiNotice
        v-for="label in sleeper.invalid ?? []"
        :key="label"
        tone="warn"
      >
        {{ t('container.sablier.invalid', { label }) }}
      </UiNotice>
    </div>
  </UiBox>
  <UiBox
    v-if="records.length"
    flush
    :title="t('container.dns.title')"
  >
    <template #intro>
      {{ dns?.container ? t('container.dns.intro') : t('container.dns.none') }}
    </template>
    <UiTable
      :columns="columns"
      :rows="records"
      :row-key="(r) => `${r.name}|${r.type ?? ''}|${r.target ?? ''}`"
      :caption="t('container.dns.title')"
    >
      <template #cell-type="{ row }">
        {{ row.type || t('container.dns.default') }}
      </template>
      <template #cell-target="{ row }">
        <code v-if="row.target">{{ row.target }}</code>
        <template v-else>
          {{ t('container.dns.default') }}
        </template>
      </template>
    </UiTable>
  </UiBox>
  <UiBox
    v-if="checked.length"
    flush
    :title="t('dnsCheck.result.title')"
  >
    <template #intro>
      {{ t('dnsCheck.result.intro') }}
    </template>
    <UiTable
      :columns="checkColumns"
      :rows="checked"
      :row-key="(r) => `${r.name}|${r.type ?? ''}|${r.target ?? ''}|${r.server}`"
      :caption="t('dnsCheck.result.title')"
    >
      <template #cell-server="{ row }">
        {{ row.server }}
        <span
          v-if="row.quiet"
          class="integration-note"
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
          class="integration-note"
        >{{ t('dnsCheck.result.split') }}</span>
      </template>
      <template #cell-answers="{ row }">
        <span
          v-if="row.answers?.length"
          class="integration-lines"
        >
          <code
            v-for="(a, i) in row.answers"
            :key="i"
          >{{ a }}</code>
          <span v-if="row.more">{{ t('dnsCheck.result.more') }}</span>
        </span>
        <span
          v-if="row.expect"
          class="integration-note"
        >{{ t('dnsCheck.result.expect', { target: row.expect }) }}</span>
      </template>
      <template #cell-at="{ row }">
        {{ row.at ? formatAgo(row.at, Date.now(), locale) : '' }}
      </template>
    </UiTable>
  </UiBox>
</template>

<style scoped>
.integration-note {
  display: block;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.integration {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.integration-text {
  margin: 0;
  color: var(--color-text-muted);
}

.integration-lines {
  display: flex;
  flex-direction: column;
  overflow-wrap: anywhere;
}
</style>
