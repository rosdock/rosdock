<script setup lang="ts">
// Hosts (prompt 9: a small setup starts with the list of hosts): every agent and the
// server's own host, problems first, filtered and cut into pages on the server. The columns
// site and machine appear only when there are any (D-99); names sort like a DNS tree. A host
// that never sent data shows a dash instead of a ring (D-110). Narrow columns: the
// containers and the updates as a ring with the number in the middle (in words only on
// phones), Docker and the system only on the page of the host, the date above the time. The
// state, the server and the kind of the machine as a symbol or a small pill, with the words
// in a hint. A box before each name chooses hosts for the export (6.17, D-140); the
// choice stays while paging. Two columns show what the containers use of the CPUs and the
// memory, as a line of 24 hours and the share now; the list sorts by them and keeps only
// hosts above a share (D-174, step 5b).
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { debounce, muted, tone } from '../agents'
import { on } from '../events'
import type { IconName } from '../components/AppIcon.vue'
import ExportDialog, { type ExportHandle } from '../components/ExportDialog.vue'
import HostUsage from '../components/HostUsage.vue'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCheck from '../components/ui/UiCheck.vue'
import UiIconButton from '../components/ui/UiIconButton.vue'
import UiRing, { type RingPart } from '../components/ui/UiRing.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import UiTip from '../components/ui/UiTip.vue'
import { errorText, formatNumber } from '../format'
import { containerParts, listHosts, zoneOf, type HostRow, type ListQuery } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'
import { listMachines, listSites, NONE } from '../view'
import { RouterLink } from 'vue-router'

/** site fixes the site of the list (the page of a site); "" is the hosts without one. */
const props = defineProps<{ site?: string }>()
const fixed = computed(() => props.site !== undefined)

const { t, te, locale } = useText()
const { form, page, error, go, offset, limit, load } = useList(
  (q: ListQuery) => listHosts(fixed.value ? { ...q, site: props.site || NONE } : q),
  { sort: 'problems', site: '', machine: '', usage: '' },
)
// The time of the data of a quiet host moved (D-172): only this list shows it.
const offFresh = on('fresh', debounce(() => void load()))
onBeforeUnmount(offFresh)

const chosen = ref<string[]>([])
const exporter = ref<ExportHandle>()

const sites = ref<string[]>([])
const machines = ref<string[]>([])
onMounted(async () => {
  try {
    const [s, m] = await Promise.all([fixed.value ? null : listSites(), listMachines({ limit: 500 })])
    sites.value = s?.items.map((c) => c.name) ?? []
    machines.value = m.items.map((r) => r.name)
  } catch {
    // the filters stay without choices; the list itself shows its own error
  }
})

const sortOptions = computed<Option[]>(() => [
  { value: 'problems', label: t('hosts.sort.problems') },
  { value: 'findings', label: t('hosts.sort.findings') },
  { value: 'name', label: t('hosts.sort.name') },
  ...(sites.value.length ? [{ value: 'site', label: t('hosts.sort.site') }] : []),
  ...(machines.value.length ? [{ value: 'machine', label: t('hosts.sort.machine') }] : []),
  { value: '-containers', label: t('hosts.sort.containers') },
  { value: '-cpu', label: t('hosts.sort.cpu') },
  { value: '-memory', label: t('hosts.sort.memory') },
])
const usageOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...(['cpu', 'memory'] as const).flatMap((k) => [50, 80].map((p) => ({ value: `${k}-${p}`, label: t(`hosts.usage.above.${k}`, { percent: p }) }))),
])
const siteOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...sites.value.map((s) => ({ value: s, label: s })),
  { value: NONE, label: t('sites.without') },
])
const machineOptions = computed<Option[]>(() => [
  { value: '', label: t('list.all') },
  ...machines.value.map((m) => ({ value: m, label: m })),
  { value: NONE, label: t('machines.without') },
])

const showSite = computed(() => !fixed.value && (page.value?.items.some((h) => h.site) ?? false))
const showMachine = computed(() => page.value?.items.some((h) => h.machine) ?? false)

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('hosts.name') },
  { key: 'state', label: t('agents.status') },
  ...(showSite.value ? [{ key: 'site', label: t('hosts.site') }] : []),
  ...(showMachine.value ? [{ key: 'machine', label: t('hosts.machine') }] : []),
  { key: 'containers', label: t('hosts.containers') },
  { key: 'cpu', label: t('hosts.usage.cpu') },
  { key: 'memory', label: t('hosts.usage.memory') },
  { key: 'routes', label: t('hosts.openRoutes') },
  { key: 'findings', label: t('hosts.findings') },
  { key: 'updates', label: t('hosts.updates') },
  { key: 'collected', label: t('host.collected') },
])

const tones: Record<ReturnType<typeof tone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }

function state(h: HostRow): string {
  return muted(h) && h.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${h.reach}`)
}

function rowTone(h: HostRow): 'warn' | 'error' | undefined {
  const tn = tone(h)
  return tn === 'error' || tn === 'warn' ? tn : undefined
}

const n = (v: number) => formatNumber(v, locale.value)

/** The symbol of how the host runs, alone in the pill; the words are in its hint. */
function kindIcon(m: NonNullable<HostRow['machine']>): IconName {
  return m.kind === 'lxc' ? 'box' : m.kind === 'vm' ? 'layers' : 'machine'
}

/** "LXC 101": the name of the pill; screen readers hear the hint of kindTip instead. */
function kindLabel(m: NonNullable<HostRow['machine']>): string {
  return [m.kind ? t(`machines.kindShort.${m.kind}`) : '', m.vmid ?? ''].filter(Boolean).join(' ')
}

/** The same in words for the hint, such as "A LXC container on pve, number 101". */
function kindTip(m: NonNullable<HostRow['machine']>): string {
  const how = m.kind ? t(`hosts.kindTip.${m.kind}`, { machine: m.name }) : ''
  return [how, m.vmid ? t('hosts.vmidTip', { vmid: String(m.vmid) }) : ''].filter(Boolean).join(' ')
}

/** The parts of the ring: running, unhealthy, sleeping with Sablier, not running (D-123). */
function ringParts(h: HostRow): RingPart[] {
  const c = containerParts(h.counts)
  return [
    { key: 'running', value: c.running, tone: 'ok' },
    { key: 'unhealthy', value: c.unhealthy, tone: 'error' },
    { key: 'sleeping', value: c.sleeping, tone: 'info' },
    { key: 'stopped', value: c.stopped, tone: 'quiet' },
  ]
}

/**
 * The update ring (D-139): containers with an update or a pulled image, with an upgrade, and
 * the rest. The three counts come from one state per container (updates.Count), where an
 * update or a pulled image wins over a higher tag, so a container is never counted twice.
 */
function updateParts(h: HostRow): { update: number; upgrade: number; rest: number } {
  const update = (h.counts.updates ?? 0) + (h.counts.pulled ?? 0)
  const upgrade = h.counts.upgrades ?? 0
  return { update, upgrade, rest: Math.max(0, h.counts.containers - update - upgrade) }
}

function updateRing(h: HostRow): RingPart[] {
  const u = updateParts(h)
  return [
    { key: 'update', value: u.update, tone: 'warn' },
    { key: 'upgrade', value: u.upgrade, tone: 'info' },
    { key: 'rest', value: u.rest, tone: 'ok' },
  ]
}

function updateText(h: HostRow): string {
  const u = updateParts(h)
  return [
    u.update && t('updates.count.update', { count: u.update }),
    u.upgrade && t('updates.count.newer', { count: u.upgrade }),
    u.rest && t('hosts.updateRing.rest', { count: u.rest }),
  ]
    .filter(Boolean)
    .join(' · ')
}

/** The parts in words, such as "23 running · 1 unhealthy · 1 stopped"; parts of 0 are left out. */
function ringText(h: HostRow): string {
  const c = containerParts(h.counts)
  const parts = [
    c.running && t('hosts.ring.running', { count: c.running }),
    c.unhealthy && t('hosts.ring.unhealthy', { count: c.unhealthy }),
    c.sleeping && t('hosts.ring.sleeping', { count: c.sleeping }),
    c.stopped && t('hosts.ring.stopped', { count: c.stopped }),
  ].filter(Boolean)
  return parts.length ? parts.join(' · ') : t('hosts.ring.none')
}
</script>

<template>
  <section :class="['hosts', { page: !fixed }]">
    <UiPageHeader
      v-if="!fixed"
      :title="t('hosts.title')"
    >
      {{ t('hosts.intro') }}
      <RouterLink to="/domains">
        {{ t('domains.fromHosts') }}
      </RouterLink>
    </UiPageHeader>
    <UiFilterBar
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
        v-model="form.sort"
        :label="t('list.sort')"
        :options="sortOptions"
      />
      <UiSelectField
        v-if="sites.length"
        v-model="form.site"
        :label="t('hosts.site')"
        :options="siteOptions"
      />
      <UiSelectField
        v-if="machines.length"
        v-model="form.machine"
        :label="t('hosts.machine')"
        :options="machineOptions"
      />
      <UiSelectField
        v-model="form.usage"
        :label="t('hosts.usage.filter')"
        :options="usageOptions"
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
        icon="box"
        :title="t('hosts.empty')"
      />
      <UiBox
        v-else
        flush
        :title="fixed ? t('sites.hostsTitle') : undefined"
        :level="2"
      >
        <template #actions>
          <UiButton
            v-if="chosen.length"
            variant="quiet"
            size="sm"
            @click="chosen = []"
          >
            {{ t('export.clear', { count: chosen.length }) }}
          </UiButton>
          <UiIconButton
            icon="download"
            :label="t('export.button')"
            @click="exporter?.open()"
          />
        </template>
        <UiTable
          :columns="columns"
          :rows="page.items"
          :row-key="(h) => h.name"
          :row-tone="rowTone"
          :caption="fixed ? t('sites.hostsTitle') : t('hosts.title')"
        >
          <template #cell-name="{ row: h }">
            <span class="hosts-name">
              <UiCheck
                v-model="chosen"
                :value="h.name"
                :label="t('export.choose', { host: h.name })"
                hide-label
              />
              <RouterLink :to="`/hosts/${encodeURIComponent(h.name)}`">
                {{ h.name }}
              </RouterLink>
              <UiTip
                v-if="h.own"
                :text="t('host.ownHint')"
              >
                <UiBadge
                  tone="info"
                  icon="server"
                  :label="t('host.own')"
                  icon-only
                />
              </UiTip>
            </span>
          </template>
          <template #cell-state="{ row: h }">
            <UiTip :text="state(h)">
              <UiBadge
                :tone="tones[tone(h)]"
                variant="plain"
                :label="state(h)"
                icon-only
                aria-hidden="true"
              />
            </UiTip>
          </template>
          <template #cell-site="{ row: h }">
            <RouterLink
              v-if="h.site"
              :to="`/sites/${encodeURIComponent(h.site)}`"
            >
              {{ h.site }}
            </RouterLink>
            <span v-else>–</span>
          </template>
          <template #cell-machine="{ row: h }">
            <template v-if="h.machine">
              <RouterLink :to="`/machines/${encodeURIComponent(h.machine.name)}`">
                {{ h.machine.name }}
              </RouterLink>
              <UiTip
                v-if="h.machine.kind || h.machine.vmid"
                class="hosts-kind"
                :text="kindTip(h.machine)"
              >
                <UiBadge
                  tone="quiet"
                  :icon="kindIcon(h.machine)"
                  :label="kindLabel(h.machine)"
                  icon-only
                  aria-hidden="true"
                />
              </UiTip>
            </template>
            <span v-else>–</span>
          </template>
          <template #cell-containers="{ row: h }">
            <span
              v-if="h.collected"
              class="hosts-ring"
            >
              <UiTip :text="t('hosts.ring.tip', { count: h.counts.containers, parts: ringText(h) })">
                <UiRing
                  :parts="ringParts(h)"
                  :center="n(h.counts.containers)"
                />
              </UiTip>
              <span
                class="hosts-ring-text"
                aria-hidden="true"
              >{{ ringText(h) }}</span>
            </span>
            <span v-else>–</span>
          </template>
          <template #cell-cpu="{ row: h }">
            <HostUsage
              kind="cpu"
              :now="h.usage?.cpu"
              :day="h.usage?.cpu_24h"
              :stale="h.usage?.stale"
              :at="h.usage?.at"
              :zone="zoneOf(h)"
            />
          </template>
          <template #cell-memory="{ row: h }">
            <HostUsage
              kind="memory"
              :now="h.usage?.memory"
              :day="h.usage?.memory_24h"
              :stale="h.usage?.stale"
              :at="h.usage?.at"
              :zone="zoneOf(h)"
            />
          </template>
          <template #cell-routes="{ row: h }">
            <RouterLink
              v-if="h.counts.open_routes"
              :to="`/hosts/${encodeURIComponent(h.name)}/routes`"
            >
              <UiBadge
                tone="error"
                icon="unlock"
                variant="plain"
                :label="t('hosts.openCount', { count: h.counts.open_routes })"
              />
            </RouterLink>
            <span
              v-else-if="h.collected"
              class="hosts-muted"
            >{{ n(0) }}</span>
            <span v-else>–</span>
          </template>
          <template #cell-findings="{ row: h }">
            <RouterLink
              v-if="h.counts.errors || h.counts.warnings"
              :to="`/hosts/${encodeURIComponent(h.name)}/findings`"
            >
              <UiBadge
                v-if="h.counts.errors"
                tone="error"
                variant="plain"
                :label="t('findings.count.errors', { count: h.counts.errors })"
                :short="n(h.counts.errors)"
              />
              <UiBadge
                v-else
                tone="warn"
                variant="plain"
                :label="t('findings.count.warnings', { count: h.counts.warnings ?? 0 })"
                :short="n(h.counts.warnings ?? 0)"
              />
            </RouterLink>
            <span
              v-else-if="h.collected"
              class="hosts-muted"
            >{{ n(0) }}</span>
            <span v-else>–</span>
          </template>
          <template #cell-updates="{ row: h }">
            <RouterLink
              v-if="h.counts.updates || h.counts.upgrades || h.counts.pulled"
              class="hosts-ring"
              :to="{ path: '/updates', query: { host: h.name } }"
              :aria-label="t('hosts.updateRing.tip', { count: h.counts.containers, parts: updateText(h) })"
            >
              <UiTip
                :text="t('hosts.updateRing.tip', { count: h.counts.containers, parts: updateText(h) })"
                :focusable="false"
              >
                <UiRing
                  :parts="updateRing(h)"
                  :center="n(updateParts(h).update + updateParts(h).upgrade)"
                />
              </UiTip>
              <span
                class="hosts-ring-text hosts-update-text"
                aria-hidden="true"
              >
                <UiBadge
                  v-if="updateParts(h).update"
                  tone="warn"
                  icon="refresh"
                  variant="plain"
                  :label="t('updates.count.update', { count: updateParts(h).update })"
                />
                <UiBadge
                  v-if="h.counts.upgrades"
                  tone="info"
                  icon="arrowRight"
                  variant="plain"
                  :label="t('updates.count.newer', { count: h.counts.upgrades })"
                />
              </span>
            </RouterLink>
            <span
              v-else-if="h.collected"
              class="hosts-muted"
            >{{ n(0) }}</span>
            <span v-else>–</span>
          </template>
          <template #cell-collected="{ row: h }">
            <TimeText
              :iso="h.collected"
              :host="zoneOf(h)"
              stacked
            />
          </template>
        </UiTable>
      </UiBox>
      <PageNav
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
    </template>
    <ExportDialog
      ref="exporter"
      :selected="chosen"
      table
    />
  </section>
</template>

<style scoped>
.hosts {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.hosts-name {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
}

.hosts-kind {
  margin-inline-start: var(--space-2);
}

.hosts-ring {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
}

/* The parts in words only on phones: there the row is a card with room, and there is no hover. */
.hosts-ring-text {
  display: none;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

/* The badges of the updates one below the other, with room between them. */
.hosts-update-text {
  flex-direction: column;
  gap: var(--space-1);
}

@media (max-width: 639.98px) {
  .hosts-ring-text {
    display: inline;
  }

  .hosts-update-text {
    display: inline-flex;
  }
}

.hosts-muted {
  color: var(--color-text-muted);
}
</style>
