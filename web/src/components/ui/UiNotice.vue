<script setup lang="ts">
// Notice (D-106, from draft C): a box of its own about one thing, with what happened in
// plain words and the next step as an action. Errors and warnings get a filled symbol. The text
// is a div, not a p: it may hold blocks, such as the output of a command in a pre.
import { computed } from 'vue'
import AppIcon, { type IconName } from '../AppIcon.vue'

const props = withDefaults(
  defineProps<{
    tone?: 'info' | 'ok' | 'warn' | 'error'
    /** The first sentence, in bold: what is the matter. */
    title?: string
  }>(),
  { tone: 'info', title: undefined },
)

const icons: Record<string, IconName> = { info: 'info', ok: 'ok', warn: 'warn', error: 'error' }
const icon = computed(() => icons[props.tone] ?? 'info')
</script>

<template>
  <section :class="['ui-notice', `ui-notice-${tone}`]">
    <span class="ui-notice-mark"><AppIcon :name="icon" /></span>
    <div class="ui-notice-text">
      <strong
        v-if="title"
        class="ui-notice-title"
      >{{ title }}</strong>
      <template v-if="title && $slots.default">
        {{ ' ' }}
      </template>
      <slot />
    </div>
    <div
      v-if="$slots.action"
      class="ui-notice-action"
    >
      <slot name="action" />
    </div>
  </section>
</template>

<style scoped>
.ui-notice {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3) var(--space-4);
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.ui-notice-mark {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border-radius: 9px;
}

.ui-notice-mark :deep(.icon) {
  width: 1.0625rem;
  height: 1.0625rem;
  stroke-width: 2.3;
}

.ui-notice-text {
  flex: 1 1 14rem;
  min-width: 0;
  line-height: 1.45;
}

.ui-notice-action {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.ui-notice-info {
  border-color: transparent;
  background: var(--color-blue-tint);
}

.ui-notice-info .ui-notice-mark {
  color: var(--color-blue-text);
}

.ui-notice-ok {
  background: var(--color-green-tint);
  border-color: transparent;
}

.ui-notice-ok .ui-notice-mark {
  color: var(--color-green-text);
}

.ui-notice-ok .ui-notice-title {
  color: var(--color-green-text);
}

.ui-notice-warn {
  border-color: var(--color-amber-line);
  background: var(--color-amber-tint);
}

.ui-notice-warn .ui-notice-mark {
  background: var(--color-amber);
  color: var(--color-navy-dark);
}

.ui-notice-warn .ui-notice-title {
  color: var(--color-amber-text);
}

.ui-notice-error {
  border-color: var(--color-red-line);
  background: var(--color-red-tint);
}

.ui-notice-error .ui-notice-mark {
  background: var(--color-red-text);
  color: var(--color-text-on-fill);
}

.ui-notice-error .ui-notice-title {
  color: var(--color-red-text);
}
</style>
