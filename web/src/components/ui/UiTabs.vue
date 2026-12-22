<script setup lang="ts">
// Tabs between the views of one thing (D-106): links to sub-pages, the current one marked
// with aria-current. A count beside a tab says how much lies behind it; a state instead
// says something that needs attention, with symbol and word (such as "1 open" routes); a state
// with a bare number looks like a count, tinted and with its symbol (findings). On the right,
// room for a filter of the current view.
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import AppIcon, { type IconName } from '../AppIcon.vue'
import UiBadge, { type Tone } from './UiBadge.vue'

export interface Tab {
  label: string
  to: RouteLocationRaw
  count?: string
  /** A state in place of the count, never a count in disguise. */
  state?: { tone: Tone; label: string; icon?: IconName; short?: string }
  /** Whether the tab is the current one, for tabs that differ only in the query (a filter). */
  current?: boolean
  /** Tells the tabs apart where two labels can be the same, such as a tag named like "All". */
  key?: string
}

defineProps<{
  tabs: Tab[]
  /** Name of the tab bar for screen readers. */
  label: string
}>()

const icons: Record<Tone, IconName> = { ok: 'ok', warn: 'warn', error: 'error', info: 'info', quiet: 'minus' }
</script>

<template>
  <div class="ui-tabs">
    <nav
      :aria-label="label"
      class="ui-tabs-nav"
    >
      <RouterLink
        v-for="tab in tabs"
        :key="tab.key ?? tab.label"
        v-slot="{ href, navigate, isExactActive }"
        :to="tab.to"
        custom
      >
        <a
          :href="href"
          :class="['ui-tab', { 'ui-tab-current': tab.current ?? isExactActive }]"
          :aria-current="tab.current ?? isExactActive ? 'page' : undefined"
          @click="navigate"
        >
          {{ tab.label }}
          <span
            v-if="tab.state?.short !== undefined"
            :class="['ui-tab-count', `ui-tab-count-${tab.state.tone}`]"
          ><AppIcon :name="tab.state.icon ?? icons[tab.state.tone]" /><span aria-hidden="true">{{ tab.state.short }}</span><span
            class="visually-hidden"
          >{{ tab.state.label }}</span></span>
          <UiBadge
            v-else-if="tab.state"
            :tone="tab.state.tone"
            :label="tab.state.label"
            :icon="tab.state.icon"
            variant="plain"
          />
          <span
            v-else-if="tab.count"
            class="ui-tab-count"
          >{{ tab.count }}</span>
        </a>
      </RouterLink>
    </nav>
    <div
      v-if="$slots.end"
      class="ui-tabs-end"
    >
      <slot name="end" />
    </div>
  </div>
</template>

<style scoped>
.ui-tabs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2);
  border-bottom: 1px solid var(--color-line);
}

.ui-tabs-nav {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.ui-tab {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-height: var(--control-height);
  padding: 0 var(--space-3);
  border-radius: var(--radius);
  color: var(--color-text-muted);
  font-weight: var(--weight-medium);
  text-decoration: none;
  white-space: nowrap;
}

.ui-tab:hover {
  background: var(--color-grey-tint);
  color: var(--color-navy);
}

.ui-tab-current,
.ui-tab-current:hover {
  background: var(--color-navy-selected);
  color: var(--color-navy);
  font-weight: var(--weight-strong);
}

.ui-tab-count {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-full);
  background: var(--color-grey-tint);
  color: var(--color-text-muted);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
}

.ui-tab-current .ui-tab-count {
  background: var(--color-surface);
}

.ui-tab-count :deep(.icon) {
  width: 0.75rem;
  height: 0.75rem;
  stroke-width: 2.8;
}

.ui-tab-count-error,
.ui-tab-current .ui-tab-count-error {
  background: var(--color-red-tint);
  color: var(--color-red-text);
}

.ui-tab-count-warn,
.ui-tab-current .ui-tab-count-warn {
  background: var(--color-amber-tint);
  color: var(--color-amber-text);
}

.ui-tab-count-info,
.ui-tab-current .ui-tab-count-info {
  background: var(--color-blue-tint);
  color: var(--color-blue-text);
}

.ui-tab-count-ok,
.ui-tab-current .ui-tab-count-ok {
  background: var(--color-green-tint);
  color: var(--color-green-text);
}

.ui-tabs-end {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-left: auto;
}
</style>
