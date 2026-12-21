<script setup lang="ts">
// IP plan of a host (prompt 2.1, D-95, D-96): the hub networks by service number, the
// purposes, a planner for the networks of a new service, the grid of the stack range, the way
// away from the old flat network and the forbidden ranges, as parts of the box below the tabs
// (D-106). The checks of the plan are findings (D-68): a network with an error or a warning
// shows it in its cell, with a link to the findings of the host (D-122).
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { debounce } from '../agents'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiCheckGroup from '../components/ui/UiCheckGroup.vue'
import UiChip from '../components/ui/UiChip.vue'
import UiCode from '../components/ui/UiCode.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiLegend, { type LegendItem } from '../components/ui/UiLegend.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { useText } from '../i18n'
import { getHostFindings, worst, type Level } from '../findings'
import { ALIAS, aliasSnippet, composeSnippet, connectCommands, numberFor, plan, proxyNetwork, randomULA, SERVICE, stackPlan, traefikNetwork } from '../ipplan'
import { getIPPlan, type IPPlanPage, type PurposeInfo } from '../view'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const page = ref<IPPlanPage | null>(null)
const error = ref<unknown>(null)
/** Per network the highest level of its shown findings: errors and warnings colour a cell. */
const marks = ref(new Map<string, Level>())

async function load() {
  try {
    const [p, f] = await Promise.all([getIPPlan(host.value), getHostFindings(host.value).catch(() => null)])
    page.value = p
    marks.value = f ? worst(f.findings, 'network') : new Map()
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  const changed = (d: unknown) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  }
  offs.push(on('host', changed), on('findings', changed))
})
onBeforeUnmount(() => offs.forEach((off) => off()))
watch(host, () => {
  page.value = null
  void load()
})

const empty = computed(() => {
  const p = page.value
  return !!p && p.purposes.length === 0 && !p.stack && !p.legacy && p.forbidden_cidrs.length === 0
})
const purposeOf = (name: string): PurposeInfo | undefined => page.value?.purposes.find((p) => p.name === name)
const nameOf = (p: Pick<PurposeInfo, 'label' | 'name'>) => p.label || p.name
const cellsOf = (row: Pick<IPPlanPage['rows'][number], 'cells'>, purpose: string) => row.cells.filter((c) => c.purpose === purpose)
const findingsLink = computed(() => `/hosts/${encodeURIComponent(host.value)}/findings`)
/** markOf: "error" or "warning" if the network has such a finding; hints colour nothing. */
function markOf(network: string): 'error' | 'warning' | undefined {
  const l = marks.value.get(network)
  return l === 'error' || l === 'warning' ? l : undefined
}

// Hub networks by number: number, service, then one column per purpose.
const rowColumns = computed<Column[]>(() => [
  { key: 'number', label: t('ipPlan.number') },
  { key: 'service', label: t('ipPlan.service') },
  ...(page.value?.purposes ?? []).map((p) => ({ key: `p-${p.name}`, label: nameOf(p) })),
])
const rows = computed(() => (page.value?.rows ?? []).map((r) => ({ ...r, service: r.service || null })))

const purposeColumns = computed<Column[]>(() => [
  { key: 'name', label: t('ipPlan.purpose') },
  { key: 'cidr', label: t('ipPlan.range'), mono: true },
  { key: 'pattern', label: t('ipPlan.patternCol'), mono: true },
  { key: 'hub', label: t('ipPlan.hubCol'), mono: true },
])
const purposes = computed(() => (page.value?.purposes ?? []).map((p) => ({ ...p, hub: p.hub || null })))

// Planner
const planner = reactive({ service: '', chosen: [] as string[], alias: '' })
watch(
  () => page.value?.purposes,
  (ps) => {
    if (ps && planner.chosen.length === 0) {
      planner.chosen = ps.map((p) => p.name)
    }
  },
)
const invalid = computed(() => !!planner.service && !SERVICE.test(planner.service))
const planned = computed(() => (page.value && planner.service ? plan(page.value, planner.service, planner.chosen) : []))
const plannedNumber = computed(() => (page.value && planner.service ? numberFor(page.value, planner.service) : 0))
// A new random IPv6 ULA for every service typed in (D-95).
const ula = ref(randomULA())
watch(
  () => planner.service,
  () => (ula.value = randomULA()),
)
const stack = computed(() => (page.value && plannedNumber.value > 0 ? stackPlan(page.value, planner.service, ula.value) : null))
const traefikNet = computed(() => traefikNetwork(planned.value, page.value?.traefik ?? []))
const snippet = computed(() => composeSnippet(planner.service, planned.value, stack.value, traefikNet.value?.name))
// A name for the reverse proxy in the network it shares with the service (D-124): containers in
// internal networks reach the proxy by it.
const proxyNet = computed(() => proxyNetwork(planned.value, page.value?.proxies ?? []))
const aliasInvalid = computed(() => !!planner.alias && !ALIAS.test(planner.alias))
const alias = computed(() => (proxyNet.value && planner.alias && !aliasInvalid.value ? { network: proxyNet.value.name, name: planner.alias } : undefined))
const proxySnippet = computed(() => (proxyNet.value && alias.value ? aliasSnippet(proxyNet.value, alias.value.name) : ''))
const commands = computed(() => connectCommands(planned.value, alias.value))

// Stack grid: one cell per /24.
const gridCells = computed(() => {
  const g = page.value?.stack
  if (!g) {
    return []
  }
  const used = new Map(g.used.map((u) => [u.index, u]))
  const reserved = new Set(g.reserved)
  return Array.from({ length: g.cells }, (_, i) => {
    const u = used.get(i)
    const nets = u?.networks ?? []
    const more = u?.more ? [t('ipPlan.moreNetworks', { count: u.more })] : []
    const state = reserved.has(i) ? t('ipPlan.reserved') : t('ipPlan.free')
    const count = nets.length + (u?.more ?? 0)
    const mark = nets.some((n) => markOf(n.name) === 'error') ? 'error' : nets.some((n) => markOf(n.name) === 'warning') ? 'warning' : undefined
    const note = (name: string) => (markOf(name) ? ` (${t(`findings.levels.${markOf(name)}`)})` : '')
    return {
      index: i,
      kind: count > 1 ? 'clash' : mark ? `finding-${mark}` : count ? 'used' : reserved.has(i) ? 'reserved' : 'free',
      title: [...nets.map((n) => `${n.name} ${n.subnet}${note(n.name)}`), ...more].join('\n') || state,
      text: [...nets.map((n) => `${n.name}${note(n.name)}`), ...more].join(', ') || state,
    }
  })
})
const stackMeta = computed(() => {
  const g = page.value?.stack
  if (!g) {
    return ''
  }
  const used = t('ipPlan.stackHint', { used: formatNumber(g.used.length, locale.value), cells: formatNumber(g.cells, locale.value) })
  return g.next_free ? `${used} ${t('ipPlan.nextFree', { cidr: g.next_free })}` : used
})
const legend = computed<LegendItem[]>(() => [
  { key: 'used', label: t('ipPlan.used') },
  { key: 'reserved', label: t('ipPlan.reserved') },
  { key: 'clash', label: t('ipPlan.clash') },
  { key: 'finding-error', label: t('ipPlan.findingError') },
  { key: 'finding-warning', label: t('ipPlan.findingWarning') },
  { key: 'free', label: t('ipPlan.free') },
])
</script>

<template>
  <div class="ip-plan">
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="page">
      <UiEmpty
        v-if="empty"
        icon="network"
        :title="t('ipPlan.emptyTitle')"
      >
        {{ t('ipPlan.empty') }}
        <template #action>
          <UiButton
            variant="primary"
            to="/settings/ip-plan"
          >
            {{ t('ipPlan.setUp') }}
          </UiButton>
        </template>
      </UiEmpty>

      <template v-if="page.purposes.length">
        <UiBox
          part
          flush
          :title="t('ipPlan.hubTitle')"
          :meta="t('ipPlan.numbers', { next: page.next_number || '–', max: page.max_number })"
        >
          <template #intro>
            {{ t('ipPlan.hubHint') }}
          </template>
          <UiTable
            :columns="rowColumns"
            :rows="rows"
            :row-key="(r) => String(r.number)"
            :caption="t('ipPlan.rowsCaption')"
            :empty="t('ipPlan.noRows')"
          >
            <template
              v-for="p in page.purposes"
              #[`cell-p-${p.name}`]="{ row }"
              :key="p.name"
            >
              <span
                v-if="cellsOf(row, p.name).length === 0"
                class="quiet"
              >–</span>
              <span
                v-else
                class="ip-plan-cells"
              >
                <span
                  v-for="c in cellsOf(row, p.name)"
                  :key="c.network"
                  :class="['ip-plan-net', markOf(c.network) && `ip-plan-net-${markOf(c.network)}`]"
                >
                  <UiChip
                    :label="c.network"
                    :color="p.color"
                    :text-color="p.text_color"
                  />
                  <code>{{ c.subnet }}</code>
                  <UiBadge
                    v-if="!c.service"
                    tone="warn"
                    variant="plain"
                    :label="t('ipPlan.offPattern')"
                  />
                  <RouterLink
                    v-if="markOf(c.network)"
                    :to="findingsLink"
                  >
                    <UiBadge
                      :tone="markOf(c.network) === 'error' ? 'error' : 'warn'"
                      variant="plain"
                      :label="t(`findings.levels.${markOf(c.network)}`)"
                    />
                  </RouterLink>
                </span>
              </span>
            </template>
          </UiTable>
        </UiBox>

        <UiBox
          part
          flush
          :title="t('ipPlan.purposesCaption')"
        >
          <template #intro>
            {{ t('ipPlan.purposesHint') }}
          </template>
          <UiTable
            :columns="purposeColumns"
            :rows="purposes"
            :row-key="(p) => p.name"
            :caption="t('ipPlan.purposesCaption')"
          >
            <template #cell-name="{ row }">
              <UiChip
                :label="nameOf(row)"
                :color="row.color"
                :text-color="row.text_color"
              />
            </template>
          </UiTable>
        </UiBox>

        <UiBox
          part
          :title="t('ipPlan.plannerTitle')"
        >
          <template #intro>
            {{ t('ipPlan.plannerHint') }}
          </template>
          <div class="ip-plan-form">
            <UiTextField
              v-model.trim="planner.service"
              :label="t('ipPlan.service')"
              :placeholder="t('ipPlan.serviceExample')"
              :error="invalid ? t('ipPlan.serviceInvalid') : undefined"
              autocomplete="off"
              spellcheck="false"
              width="20rem"
            />
            <UiCheckGroup
              :label="t('ipPlan.purposes')"
              inline
            >
              <UiCheck
                v-for="p in page.purposes"
                :key="p.name"
                v-model="planner.chosen"
                :value="p.name"
                :label="nameOf(p)"
              />
            </UiCheckGroup>
          </div>
          <template v-if="planned.length">
            <p>
              {{ page.service_numbers[planner.service] ? t('ipPlan.hasNumber', { number: plannedNumber }) : t('ipPlan.newNumber', { number: plannedNumber }) }}
            </p>
            <ul class="ip-plan-planned">
              <li
                v-for="n in planned"
                :key="n.name"
              >
                <UiChip
                  :label="n.name"
                  :planned="!n.exists"
                  :color="purposeOf(n.purpose)?.color"
                  :text-color="purposeOf(n.purpose)?.text_color"
                />
                <code v-if="n.subnet">{{ n.subnet }}</code>
                <span
                  v-if="n.exists"
                  class="quiet"
                >· {{ t('ipPlan.exists') }}</span>
                <UiBadge
                  v-else-if="!n.subnet"
                  tone="warn"
                  variant="plain"
                  :label="t('ipPlan.noRoom')"
                />
              </li>
              <li v-if="stack">
                <UiChip
                  :label="`${planner.service}_default`"
                  planned
                />
                <code>{{ stack.subnet }}</code>
                <code>{{ stack.ula }}</code>
                <span class="quiet">· {{ t('ipPlan.stackNetwork') }}</span>
              </li>
            </ul>
            <UiCode
              v-if="snippet"
              :code="snippet"
              :copy-label="t('ipPlan.copy')"
              :copied-label="t('ipPlan.copied')"
              primary
            />
            <p
              v-if="snippet && traefikNet"
              class="quiet"
            >
              {{ t('ipPlan.traefikHint', { network: traefikNet.name }) }}
              <template v-if="traefikNet.subnet">
                {{ t('ipPlan.traefikTrusted', { subnet: traefikNet.subnet }) }}
              </template>
            </p>
            <template v-if="proxyNet">
              <UiTextField
                v-model.trim="planner.alias"
                :label="t('ipPlan.aliasLabel', { proxy: proxyNet.hub })"
                :hint="t('ipPlan.aliasHint', { network: proxyNet.name })"
                :placeholder="t('ipPlan.aliasExample')"
                :error="aliasInvalid ? t('ipPlan.aliasInvalid') : undefined"
                autocomplete="off"
                spellcheck="false"
                width="20rem"
              />
              <template v-if="proxySnippet">
                <h3 class="ip-plan-subtitle">
                  {{ t('ipPlan.aliasTitle', { proxy: proxyNet.hub }) }}
                </h3>
                <p class="quiet">
                  {{ t('ipPlan.aliasSnippetHint', { proxy: proxyNet.hub }) }}
                </p>
                <UiCode
                  :code="proxySnippet"
                  :copy-label="t('ipPlan.copy')"
                  :copied-label="t('ipPlan.copied')"
                />
              </template>
            </template>
            <template v-if="commands">
              <h3 class="ip-plan-subtitle">
                {{ t('ipPlan.commandsTitle') }}
              </h3>
              <p class="quiet">
                {{ t('ipPlan.commandsHint') }}
              </p>
              <UiCode
                :code="commands"
                :copy-label="t('ipPlan.copyCommands')"
                :copied-label="t('ipPlan.copied')"
              />
            </template>
          </template>
          <UiNotice
            v-else-if="planner.service && !invalid && plannedNumber < 1"
            tone="warn"
          >
            {{ t('ipPlan.full') }}
          </UiNotice>
        </UiBox>
      </template>

      <UiBox
        v-if="page.stack"
        part
        :title="t('ipPlan.stackTitle', { cidr: page.stack.cidr })"
        :meta="stackMeta"
      >
        <template #intro>
          {{ t('ipPlan.stackIntro') }}
        </template>
        <ol
          class="ip-plan-grid"
          :aria-label="t('ipPlan.stackTitle', { cidr: page.stack.cidr })"
        >
          <li
            v-for="c in gridCells"
            :key="c.index"
            :class="['ip-plan-square', `ip-plan-${c.kind}`]"
            :title="c.title"
          >
            <span class="visually-hidden">{{ c.index }}: {{ c.text }}</span>
          </li>
        </ol>
        <UiLegend :items="legend">
          <template #swatch="{ item }">
            <span :class="['ip-plan-square', `ip-plan-${item.key}`]" />
          </template>
        </UiLegend>
      </UiBox>

      <UiBox
        v-if="page.legacy"
        part
        :title="t('ipPlan.legacyTitle', { network: page.legacy.network })"
      >
        <template #intro>
          {{ t('ipPlan.legacyHint') }}
        </template>
        <p>{{ t('ipPlan.legacyProgress', { percent: page.legacy.percent, done: page.legacy.done.length, total: page.legacy.done.length + page.legacy.open.length }) }}</p>
        <progress
          class="ip-plan-progress"
          max="100"
          :value="page.legacy.percent"
          :aria-label="t('ipPlan.legacyTitle', { network: page.legacy.network })"
        />
        <UiDetails
          v-if="page.legacy.open.length"
          :summary="t('ipPlan.legacyOpen', { count: page.legacy.open.length })"
        >
          <ul class="ip-plan-names">
            <li
              v-for="c in page.legacy.open"
              :key="c"
            >
              {{ c }}
            </li>
          </ul>
        </UiDetails>
        <UiDetails
          v-if="page.legacy.done.length"
          :summary="t('ipPlan.legacyDone', { count: page.legacy.done.length })"
        >
          <ul class="ip-plan-names">
            <li
              v-for="c in page.legacy.done"
              :key="c"
            >
              {{ c }}
            </li>
          </ul>
        </UiDetails>
      </UiBox>

      <UiBox
        v-if="page.forbidden_cidrs.length"
        part
        :title="t('ipPlan.forbiddenTitle')"
      >
        <template #intro>
          {{ t('ipPlan.forbiddenHint') }}
        </template>
        <ul class="ip-plan-codes">
          <li
            v-for="f in page.forbidden_cidrs"
            :key="f"
          >
            <code>{{ f }}</code>
          </li>
        </ul>
      </UiBox>
    </template>
  </div>
</template>

<style scoped>
.ip-plan-cells {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.ip-plan-net,
.ip-plan-planned li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-2);
}

.ip-plan-form {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--space-3) var(--space-6);
}

.ip-plan-planned,
.ip-plan-names,
.ip-plan-codes {
  margin: 0;
  padding: 0;
  list-style: none;
}

.ip-plan-planned {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.ip-plan-codes {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-4);
}

.ip-plan-subtitle {
  margin: var(--space-2) 0 0;
  font-size: var(--text-md);
}

/* The grid of the stack range: one square per /24. The squares and their borders have 3:1
   against the page (WCAG 1.4.11); a clash is red and a word in the legend, reserved ones are
   hatched. */
.ip-plan-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, 1rem);
  gap: 2px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.ip-plan-square {
  display: inline-block;
  box-sizing: border-box;
  width: 1rem;
  height: 1rem;
  border: 1px solid var(--color-line-control);
  border-radius: 2px;
  background: var(--color-surface);
}

.ip-plan-used {
  border-color: var(--color-blue);
  background: var(--color-blue);
}

.ip-plan-reserved {
  background: repeating-linear-gradient(45deg, var(--color-grey) 0 2px, var(--color-surface) 2px 4px);
}

.ip-plan-clash {
  border-color: var(--color-red-text);
  background: var(--color-red-text);
}

/* A network with a finding: the colour of its level, with a darker border; the words stand in
   the legend and in the text of the square. */
.ip-plan-finding-error {
  border: 2px solid var(--color-red-text);
  background: var(--color-red-tint);
}

.ip-plan-finding-warning {
  border: 2px solid var(--color-amber-text);
  background: var(--color-amber);
}

.ip-plan-net-error,
.ip-plan-net-warning {
  margin: 0 calc(-1 * var(--space-1));
  padding: 0 var(--space-1);
  border-radius: var(--radius-sm);
}

.ip-plan-net-error {
  background: var(--color-red-row);
}

.ip-plan-net-warning {
  background: var(--color-amber-row);
}

.ip-plan-progress {
  width: min(100%, 24rem);
  height: 0.5rem;
  border: 0;
  border-radius: var(--radius-full);
  background: var(--color-grey-tint);
  overflow: hidden;
  appearance: none;
}

.ip-plan-progress::-webkit-progress-bar {
  background: var(--color-grey-tint);
}

.ip-plan-progress::-webkit-progress-value {
  background: var(--color-green);
}

.ip-plan-progress::-moz-progress-bar {
  background: var(--color-green);
}
</style>
