<script setup lang="ts">
// Tabs between the views of one thing (D-106): links to sub-pages, the current one marked
// with aria-current. A count beside a tab says how much lies behind it; a state instead
// says something that needs attention, with symbol and word (such as "1 open" routes). On
// the right, room for a filter of the current view.
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import type { IconName } from '../AppIcon.vue'
import UiBadge, { type Tone } from './UiBadge.vue'

export interface Tab {
  label: string
  to: RouteLocationRaw
  count?: string
  /** A state in place of the count, never a count in disguise. */
  state?: { tone: Tone; label: string; icon?: IconName; short?: string }
}

defineProps<{
  tabs: Tab[]
  /** Name of the tab bar for screen readers. */
  label: string
}>()
</script>

<template>
  <div class="ui-tabs">
    <nav
      :aria-label="label"
      class="ui-tabs-nav"
    >
      <RouterLink
        v-for="tab in tabs"
        :key="tab.label"
        v-slot="{ href, navigate, isExactActive }"
        :to="tab.to"
        custom
      >
        <a
          :href="href"
          :class="['ui-tab', { 'ui-tab-current': isExactActive }]"
          :aria-current="isExactActive ? 'page' : undefined"
          @click="navigate"
        >
          {{ tab.label }}
          <UiBadge
            v-if="tab.state"
            :tone="tab.state.tone"
            :label="tab.state.label"
            :icon="tab.state.icon"
            :short="tab.state.short"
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

.ui-tabs-end {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-left: auto;
}
</style>
