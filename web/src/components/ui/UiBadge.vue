<script setup lang="ts">
// State badge (D-106): always a symbol and a word, never colour alone (prompt 9). "pill" for
// the head of a page or a card, "plain" inside tables and lists. `iconOnly` shows the symbol
// alone, for a narrow column: the word stays for screen readers, and a UiTip around the badge
// shows it on hover and on focus.
import { computed } from 'vue'
import AppIcon, { type IconName } from '../AppIcon.vue'

export type Tone = 'ok' | 'warn' | 'error' | 'info' | 'quiet'

const props = withDefaults(
  defineProps<{
    tone: Tone
    label: string
    variant?: 'pill' | 'plain'
    /** Another symbol than the one of the tone. */
    icon?: IconName
    /** The symbol alone; the word only for screen readers. */
    iconOnly?: boolean
    /** Shown in place of the label, such as the bare number "2" where the column or tab names
     * what is counted; the label stays for screen readers. */
    short?: string
  }>(),
  { variant: 'pill', icon: undefined, short: undefined },
)

const icons: Record<Tone, IconName> = { ok: 'ok', warn: 'warn', error: 'error', info: 'info', quiet: 'minus' }
const icon = computed(() => props.icon ?? icons[props.tone])
</script>

<template>
  <span :class="['ui-badge', `ui-badge-${tone}`, `ui-badge-${variant}`, { 'ui-badge-icon-only': iconOnly }]">
    <AppIcon :name="icon" /><span
      v-if="iconOnly"
      class="visually-hidden"
    >{{ label }}</span><template v-else-if="short !== undefined"><span aria-hidden="true">{{ short }}</span><span class="visually-hidden">{{ label }}</span></template><template v-else>{{ label }}</template>
  </span>
</template>

<style scoped>
.ui-badge {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--text-sm);
  font-weight: var(--weight-strong);
  line-height: 1.4;
  white-space: nowrap;
}

.ui-badge :deep(.icon) {
  width: 0.875rem;
  height: 0.875rem;
  stroke-width: 2.6;
}

.ui-badge-pill {
  padding: 0.125rem var(--space-3) 0.125rem var(--space-2);
  border-radius: var(--radius-full);
}

.ui-badge-plain {
  font-weight: var(--weight-medium);
}

.ui-badge-pill.ui-badge-icon-only {
  padding: 0.25rem;
}

.ui-badge-icon-only :deep(.icon) {
  width: 1rem;
  height: 1rem;
}

.ui-badge-ok {
  color: var(--color-green-text);
}

.ui-badge-warn {
  color: var(--color-amber-text);
}

.ui-badge-error {
  color: var(--color-red-text);
}

.ui-badge-info {
  color: var(--color-blue-text);
}

.ui-badge-quiet {
  color: var(--color-grey-text);
}

.ui-badge-pill.ui-badge-ok {
  background: var(--color-green-tint);
}

.ui-badge-pill.ui-badge-warn {
  background: var(--color-amber-tint);
}

.ui-badge-pill.ui-badge-error {
  background: var(--color-red-tint);
}

.ui-badge-pill.ui-badge-info {
  background: var(--color-blue-tint);
}

.ui-badge-pill.ui-badge-quiet {
  background: var(--color-grey-tint);
}

.ui-badge-plain.ui-badge-warn,
.ui-badge-plain.ui-badge-error {
  font-weight: var(--weight-strong);
}
</style>
