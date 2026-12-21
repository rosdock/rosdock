<script setup lang="ts">
// Button in four kinds (D-106): primary (the one main action of a view), secondary, quiet
// (next to others, in tables) and danger (destroys or locks out). With `to` it is a link that
// looks like a button; disabled or busy it stays a button, so it cannot be followed. Without
// text, `label` names it for screen readers and as a tooltip; a button with text keeps its text
// as its name.
import { computed, useSlots } from 'vue'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import AppIcon, { type IconName } from '../AppIcon.vue'

const props = withDefaults(
  defineProps<{
    variant?: 'primary' | 'secondary' | 'quiet' | 'danger'
    size?: 'md' | 'sm'
    icon?: IconName
    to?: RouteLocationRaw
    type?: 'button' | 'submit'
    disabled?: boolean
    /** Running: disabled and announced as busy; its symbol turns. */
    busy?: boolean
    /** Name for a button without text; ignored when it has text. */
    label?: string
    /** No tooltip of the browser: the page shows the name itself (UiIconButton). */
    noTitle?: boolean
  }>(),
  { variant: 'secondary', size: 'md', type: 'button' },
)

const slots = useSlots()
/** Name of a button without text, or undefined when its text names it. */
const name = computed(() => (slots.default ? undefined : props.label))
const title = computed(() => (props.noTitle ? undefined : name.value))
/** Running, the symbol is the turning arrow, whatever the button does (D-143). */
const symbol = computed(() => (props.icon && props.busy ? 'refresh' : props.icon))
const classes = computed(() => ['ui-button', `ui-button-${props.variant}`, `ui-button-${props.size}`, { 'ui-button-icon-only': name.value }])
</script>

<template>
  <RouterLink
    v-if="to && !disabled && !busy"
    :to="to"
    :class="classes"
    :aria-label="name"
    :title="title"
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
    :aria-label="name"
    :title="title"
  >
    <AppIcon
      v-if="symbol"
      :name="symbol"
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
  opacity: 0.8;
  cursor: progress;
}

/* Running: the symbol turns steadily, one turn a second; it stands still with less motion. */
@media (prefers-reduced-motion: no-preference) {
  .ui-button[aria-busy='true'] :deep(.icon) {
    animation: ui-button-turn 1s linear infinite;
  }
}

@keyframes ui-button-turn {
  to {
    transform: rotate(360deg);
  }
}
</style>
