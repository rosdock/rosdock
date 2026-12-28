<script setup lang="ts">
// The routes of a host or a container (prompt 6.15, D-123): address, target, from where it is
// reached, protection with colour, symbol and word, and where rosdock read it. Used by the tab
// "Routes" of a host and by the page of a container. An address with a plain host name is a
// link to open the page (D-139).
import { computed } from 'vue'
import { address, linkOf, routeOff, stateLook, stateText, targetText, type Route } from '../routes'
import { useText } from '../i18n'
import UiBadge from './ui/UiBadge.vue'
import UiExternalLink from './ui/UiExternalLink.vue'
import UiTable, { type Column } from './ui/UiTable.vue'
import UiTip from './ui/UiTip.vue'
import { RouterLink } from 'vue-router'

const props = withDefaults(
  defineProps<{
    host: string
    routes: Route[]
    caption: string
    /** Leave out the column of the proxy, on the page of a container that is no proxy. */
    noProxy?: boolean
  }>(),
  { noProxy: false },
)

const { t, te } = useText()
const stateWord = (s: string) => (te(`containers.states.${s}`) ? t(`containers.states.${s}`) : s)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(props.host)}/containers/${encodeURIComponent(name)}`

const columns = computed<Column[]>(() => [
  { key: 'address', label: t('routes.address'), mono: true, wrap: true },
  { key: 'target', label: t('routes.target') },
  { key: 'exposure', label: t('routes.exposure') },
  { key: 'state', label: t('routes.protection') },
  ...(props.noProxy ? [] : [{ key: 'proxy', label: t('routes.proxy') }]),
  { key: 'source', label: t('routes.source') },
])

const rowKey = (r: Route) => `${r.proxy}|${r.proto}|${r.name ?? ''}|${address(r).join(',')}|${targetText(r)}`
// Open from the internet is an error, open elsewhere a warning (D-119 judges it in A4.3.2).
const rowTone = (r: Route) => (r.state === 'open' ? (r.exposure === 'internet' ? 'error' : 'warn') : undefined)
</script>

<template>
  <UiTable
    :columns="columns"
    :rows="routes"
    :row-key="rowKey"
    :row-tone="rowTone"
    :caption="caption"
    :empty="t('routes.none')"
  >
    <template #cell-address="{ row }">
      <span class="lines">
        <span
          v-for="a in address(row)"
          :key="a"
        ><UiExternalLink
          v-if="linkOf(row, a)"
          :href="linkOf(row, a) ?? ''"
          :new-tab="t('common.newTab')"
        >{{ a }}</UiExternalLink><template v-else>{{ a }}</template></span>
      </span>
      <UiTip
        v-if="row.dns"
        class="route-dns"
        :text="t('routes.dns.tip')"
      >
        <UiBadge
          tone="quiet"
          variant="plain"
          icon="network"
          :label="t('routes.dns.label', { name: 'dnsweaver' })"
        />
      </UiTip>
      <span
        v-if="row.proto !== 'http'"
        class="quiet"
      > · {{ row.proto.toUpperCase() }}</span>
    </template>
    <template #cell-target="{ row }">
      <RouterLink
        v-if="row.target.container"
        :to="containerLink(row.target.container)"
      >
        {{ targetText(row) }}
      </RouterLink>
      <code v-else>{{ targetText(row) }}</code>
      <UiBadge
        v-if="row.sleeping"
        tone="quiet"
        variant="plain"
        icon="moon"
        :label="t('routes.sleeping')"
      />
      <span
        v-else-if="row.target.state && row.target.state !== 'running'"
        class="quiet"
      > · {{ stateWord(row.target.state) }}</span>
    </template>
    <template #cell-exposure="{ row }">
      <UiTip
        v-if="row.listeners?.length"
        :text="t('routes.listeners', { list: row.listeners.join(', ') })"
      >
        {{ t(`routes.exp.${row.exposure}`) }}
      </UiTip>
      <template v-else>
        {{ t(`routes.exp.${row.exposure}`) }}
      </template>
      <span
        v-if="row.listener_exposure"
        class="quiet block"
      >{{ t('routes.ipFilter.narrowed', { listener: t(`routes.exp.${row.listener_exposure}`) }) }}</span>
      <span
        v-if="row.listener_exposure"
        class="quiet block"
      >{{ t('routes.ipFilter.unseen') }}</span>
      <span
        v-if="row.missing_entrypoints?.length"
        class="block"
      ><UiBadge
        tone="warn"
        variant="plain"
        :label="t(routeOff(row) ? 'routes.missingEntrypoints.off' : 'routes.missingEntrypoints.part', { list: row.missing_entrypoints.join(', ') })"
      /></span>
      <span
        v-if="row.missing_entrypoints?.length && row.missing_like?.length"
        class="quiet block"
      >{{ t('routes.missingEntrypoints.like', { list: row.missing_like.join(', ') }) }}</span>
    </template>
    <template #cell-state="{ row }">
      <UiBadge
        :tone="stateLook[row.state as Route['state']].tone"
        :icon="stateLook[row.state as Route['state']].icon"
        variant="plain"
        :label="stateText(row, t)"
      />
      <span
        v-if="row.health_only"
        class="quiet"
      > · {{ t('routes.health') }}</span>
      <span
        v-if="row.state === 'open' && row.app_login_known"
        class="quiet block"
      >{{ t('routes.appLoginKnown') }}</span>
      <template
        v-for="(p, i) in row.protection ?? []"
        :key="i"
      >
        <span
          v-if="p.kind === 'ip-allowlist' && p.ranges"
          class="quiet block"
        >{{ t('routes.ipFilter.ranges', { ranges: p.ranges.split(',').join(', ') }) }}</span>
        <span
          v-if="p.kind === 'ip-allowlist' && p.note"
          class="quiet block"
        >{{ t(`routes.ipFilter.note.${p.note}`) }}</span>
      </template>
    </template>
    <template #cell-proxy="{ row }">
      <RouterLink :to="containerLink(row.proxy)">
        {{ row.proxy }}
      </RouterLink>
      <span
        v-if="row.name"
        class="quiet"
      > · <code>{{ row.name }}</code></span>
    </template>
    <template #cell-source="{ row }">
      <UiTip
        v-if="row.file"
        :text="row.file"
        align="end"
      >
        {{ t('routes.from.file') }}
      </UiTip>
      <template v-else>
        {{ t(`routes.from.${row.source}`) }}
      </template>
    </template>
  </UiTable>
</template>

<style scoped>
.lines {
  display: inline-flex;
  flex-direction: column;
}

.route-dns {
  display: block;
  font-family: var(--font-sans);
}

.quiet {
  color: var(--color-text-muted);
}

.block {
  display: block;
  font-size: var(--text-sm);
}
</style>
