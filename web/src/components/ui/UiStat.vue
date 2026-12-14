<script setup lang="ts">
// Number tile (D-106): a symbol, a large number, optionally "of" a total, and what it counts.
// With `to` the whole tile is a link to the list behind the number.
import type { RouteLocationRaw } from 'vue-router'
import AppIcon, { type IconName } from '../AppIcon.vue'

withDefaults(
  defineProps<{
    icon: IconName
    value: string
    /** The total, shown smaller after the number: "14 / 15". */
    of?: string
    label: string
    tone?: 'navy' | 'blue' | 'green' | 'amber' | 'red' | 'grey'
    to?: RouteLocationRaw
  }>(),
  { of: undefined, tone: 'navy', to: undefined },
)
</script>

<template>
  <component
    :is="to ? 'RouterLink' : 'div'"
    :to="to"
    :class="['ui-stat', `ui-stat-${tone}`]"
  >
    <span class="ui-stat-icon"><AppIcon :name="icon" /></span>
    <span class="ui-stat-text">
      <span class="ui-stat-value">{{ value }}<span
        v-if="of"
        class="ui-stat-of"
      > / {{ of }}</span></span>
      <span class="ui-stat-label">{{ label }}</span>
    </span>
  </component>
</template>

<style scoped>
.ui-stat {
  display: flex;
  flex: 1 1 10.5rem;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  color: var(--color-text);
  text-decoration: none;
}

a.ui-stat:hover {
  border-color: var(--color-line-control);
}

.ui-stat-icon {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 2.125rem;
  height: 2.125rem;
  border-radius: 9px;
}

.ui-stat-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.ui-stat-value {
  font-family: var(--font-display);
  font-size: var(--text-xl);
  font-weight: var(--weight-strong);
  line-height: var(--leading-tight);
}

.ui-stat-of {
  font-size: var(--text-lg);
  font-weight: var(--weight-medium);
  color: var(--color-text-muted);
}

.ui-stat-label {
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.ui-stat-navy .ui-stat-icon {
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.ui-stat-blue .ui-stat-icon {
  background: var(--color-blue-tint);
  color: var(--color-blue-text);
}

.ui-stat-green .ui-stat-icon {
  background: var(--color-green-tint);
  color: var(--color-green-text);
}

.ui-stat-amber .ui-stat-icon {
  background: var(--color-amber-tint);
  color: var(--color-amber-text);
}

.ui-stat-red .ui-stat-icon {
  background: var(--color-red-tint);
  color: var(--color-red-text);
}

.ui-stat-grey .ui-stat-icon {
  background: var(--color-grey-tint);
  color: var(--color-grey-text);
}
</style>
