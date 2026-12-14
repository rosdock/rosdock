<script setup lang="ts">
// Button in four kinds (D-106): primary (the one main action of a view), secondary, quiet
// (next to others, in tables) and danger (destroys or locks out). With `to` it is a link that
// looks like a button; disabled or busy it stays a button, so it cannot be followed. Without
// text, `label` names it for screen readers and as a tooltip.
import { computed } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import AppIcon, { type IconName } from '../AppIcon.vue'

const props = withDefaults(
  defineProps<{
    variant?: 'primary' | 'secondary' | 'quiet' | 'danger'
    size?: 'md' | 'sm'
    icon?: IconName
    to?: RouteLocationRaw
    type?: 'button' | 'submit'
    disabled?: boolean
    /** Running: disabled and announced as busy. */
    busy?: boolean
    /** Name for a button without text. */
    label?: string
  }>(),
  { variant: 'secondary', size: 'md', type: 'button' },
)

const classes = computed(() => ['ui-button', `ui-button-${props.variant}`, `ui-button-${props.size}`, { 'ui-button-icon-only': props.label }])
</script>

<template>
  <RouterLink
    v-if="to && !disabled && !busy"
    :to="to"
    :class="classes"
    :aria-label="label"
    :title="label"
  >
    <AppIcon
      v-if="icon"
      :name="icon"
    />
    <slot />
  </RouterLink>
  <button
    v-else
    :type="type"
    :class="classes"
    :disabled="disabled || busy"
    :aria-busy="busy || undefined"
    :aria-label="label"
    :title="label"
  >
    <AppIcon
      v-if="icon"
      :name="icon"
    />
    <slot />
  </button>
</template>

<style scoped>
.ui-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  min-width: var(--control-min);
  min-height: var(--control-height);
  margin: 0;
  padding: 0 var(--space-4);
  border: 1px solid transparent;
  border-radius: var(--radius);
  font: inherit;
  font-size: var(--text-md);
  font-weight: var(--weight-strong);
  line-height: 1.2;
  text-decoration: none;
  white-space: nowrap;
  cursor: pointer;
}

.ui-button-sm {
  min-height: var(--control-height-sm);
  padding: 0 var(--space-3);
  font-size: var(--text-sm);
}

.ui-button-icon-only {
  padding: 0;
  width: var(--control-height);
}

.ui-button-sm.ui-button-icon-only {
  width: var(--control-height-sm);
}

.ui-button-primary {
  background: var(--color-navy);
  color: var(--color-text-on-fill);
}

.ui-button-primary:hover:not(:disabled) {
  background: var(--color-navy-dark);
  color: var(--color-text-on-fill);
}

.ui-button-secondary {
  border-color: var(--color-line-control);
  background: var(--color-surface);
  color: var(--color-navy);
}

.ui-button-secondary:hover:not(:disabled) {
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.ui-button-quiet {
  background: transparent;
  color: var(--color-navy);
}

.ui-button-quiet:hover:not(:disabled) {
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.ui-button-danger {
  border-color: var(--color-red-line);
  background: var(--color-surface);
  color: var(--color-red-text);
}

.ui-button-danger:hover:not(:disabled) {
  background: var(--color-red-text);
  color: var(--color-text-on-fill);
}

.ui-button:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}

.ui-button[aria-busy='true'] {
  cursor: progress;
}
</style>
