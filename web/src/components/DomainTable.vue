<script setup lang="ts">
// The names of the page of the domains (D-186) and of the tab of a host: each with where it
// comes from (D-185), where it should lead, what each DNS server answers and how many agents
// agree. The details of the answers stand on the page of the container or of the host. With the
// agents that look names up, a button chooses who looks a name up too (D-186).
import { computed, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { codeText, toneOf } from '../dnscheck'
import { agentsSum, type DomainLooker, type DomainRow } from '../domains'
import { useText } from '../i18n'
import DomainAlsoFrom from './DomainAlsoFrom.vue'
import UiBadge from './ui/UiBadge.vue'
import UiIconButton from './ui/UiIconButton.vue'
import UiTable, { type Column } from './ui/UiTable.vue'
import UiTip from './ui/UiTip.vue'

/** noHost: the tab of a host, where every row has the same host. */
const props = defineProps<{ rows: DomainRow[]; caption: string; noHost?: boolean; lookers?: DomainLooker[] }>()
const emit = defineEmits<{ changed: [] }>()
const { t, te } = useText()
const alsoFrom = ref<InstanceType<typeof DomainAlsoFrom>>()
/** A name that is not asked about needs no agents. */
const choosable = (r: DomainRow) => !!props.lookers && !r.skip

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('domains.name'), wrap: true },
  ...(props.noHost ? [] : [{ key: 'host', label: t('domains.host'), wrap: true }]),
  { key: 'target', label: t('domains.target'), wrap: true },
  { key: 'servers', label: t('domains.servers'), wrap: true },
  { key: 'agents', label: t('domains.agents'), wrap: true },
])

const enc = encodeURIComponent
const hostLink = (r: DomainRow) => `/hosts/${enc(r.host)}`
/** A name by hand stands on the settings of its host, the others on the page of their container. */
const nameLink = (r: DomainRow) => (r.container ? `${hostLink(r)}/containers/${enc(r.container)}` : `${hostLink(r)}/settings`)

function sourceText(r: DomainRow): string {
  if (!r.source) {
    return t('domains.byHand')
  }
  if (r.source === 'dnsweaver') {
    return t('dnsCheck.result.sourceDNSWeaver')
  }
  return t('dnsCheck.result.sourceRoute', { proxy: te(`routes.kinds.${r.source}`) ? t(`routes.kinds.${r.source}`) : r.source })
}
const stateText = (r: DomainRow['results'][number]) => {
  const s = t(`dnsCheck.state.${r.state}`)
  return r.code ? `${s}: ${codeText(r, t, te)}` : s
}
/** Why there are no answers: the check is off for the host, or the name is not asked about. */
function noAnswers(r: DomainRow): string {
  if (r.skip) {
    return `${t('dnsCheck.state.skipped')}: ${te(`dnsCheck.code.${r.skip}`) ? t(`dnsCheck.code.${r.skip}`) : r.skip}`
  }
  return r.checked ? t('dnsCheck.state.pending') : t('domains.checkOff')
}
</script>

<template>
  <UiTable
    :columns="columns"
    :rows="rows"
    :row-key="(r) => `${r.host}|${r.container ?? ''}|${r.name}|${r.type ?? ''}|${r.target ?? ''}`"
    :caption="caption"
  >
    <template #cell-name="{ row }">
      <code>{{ row.name }}</code>
      <span class="domain-note">
        {{ sourceText(row) }} ·
        <RouterLink :to="nameLink(row)">{{ row.container || t('domains.hostSettings') }}</RouterLink>
      </span>
    </template>
    <template #cell-host="{ row }">
      <RouterLink :to="hostLink(row)">
        {{ row.host }}
      </RouterLink>
      <span
        v-if="row.site"
        class="domain-note"
      >{{ row.site }}</span>
    </template>
    <template #cell-target="{ row }">
      <code v-if="row.target">{{ row.target }}</code>
      <UiTip
        v-else
        :text="t('domains.anyTargetTip')"
      >
        <span class="quiet">{{ t('domains.anyTarget') }}</span>
      </UiTip>
    </template>
    <template #cell-servers="{ row }">
      <span
        v-if="row.results.length"
        class="domain-lines"
      >
        <span
          v-for="r in row.results"
          :key="r.server"
        >
          {{ r.server }}:
          <UiBadge
            variant="plain"
            :tone="toneOf(r)"
            :label="stateText(r)"
          />
        </span>
      </span>
      <span
        v-else
        class="quiet"
      >{{ noAnswers(row) }}</span>
    </template>
    <template #cell-agents="{ row }">
      <span class="domain-agents">
        <span
          v-if="agentsSum(row.agents)"
          class="domain-lines"
        >
          <span>{{ t('domains.agentsOK', { ok: row.agents.ok, total: agentsSum(row.agents) }) }}</span>
          <span
            v-if="row.agents.problems.length"
            class="domain-problem"
          >{{ t('domains.agentsProblem', { hosts: row.agents.problems.join(', '), more: row.agents.more ? 'yes' : 'no' }) }}</span>
        </span>
        <span
          v-else
          class="quiet"
        >{{ t('domains.noAgents') }}</span>
        <span
          v-if="row.also_from.length"
          class="domain-also"
        >{{ t('domains.alsoFrom.list', { agents: row.also_from.join(', ') }) }}</span>
        <UiIconButton
          v-if="choosable(row)"
          icon="plus"
          :label="t('domains.alsoFrom.buttonFor', { name: row.name, host: row.host })"
          @click="alsoFrom?.open(row)"
        />
      </span>
    </template>
  </UiTable>
  <DomainAlsoFrom
    v-if="lookers"
    ref="alsoFrom"
    :lookers="lookers"
    @saved="emit('changed')"
  />
</template>

<style scoped>
.domain-note {
  display: block;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.domain-lines {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  overflow-wrap: anywhere;
}

.domain-problem {
  color: var(--color-amber-text);
}

/* The button stands below the text, flush with it, not stretched over the cell. */
.domain-agents {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-1);
}

.domain-also {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
