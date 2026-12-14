<script setup lang="ts">
// Empty state (D-106): what would be here, why it is empty and the first step, for people
// who open rosdock for the first time (glossary, "Für wen wir schreiben").
import AppIcon, { type IconName } from '../AppIcon.vue'

withDefaults(
  defineProps<{
    icon: IconName
    title: string
    /** 1 when the empty state is the whole page ("not found"), so the page has its h1. */
    level?: 1 | 2
  }>(),
  { level: 2 },
)
</script>

<template>
  <div class="ui-empty">
    <span class="ui-empty-icon"><AppIcon :name="icon" /></span>
    <component
      :is="`h${level}`"
      class="ui-empty-title"
    >
      {{ title }}
    </component>
    <div
      v-if="$slots.default"
      class="ui-empty-text"
    >
      <slot />
    </div>
    <div
      v-if="$slots.action"
      class="ui-empty-action"
    >
      <slot name="action" />
    </div>
  </div>
</template>

<style scoped>
.ui-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-8) var(--space-4);
  text-align: center;
}

.ui-empty-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 3rem;
  height: 3rem;
  margin-bottom: var(--space-1);
  border-radius: var(--radius-full);
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.ui-empty-icon :deep(.icon) {
  width: 1.5rem;
  height: 1.5rem;
}

.ui-empty-title {
  margin: 0;
  font-size: var(--text-lg);
}

.ui-empty-text {
  max-width: 34rem;
  color: var(--color-text-muted);
}

.ui-empty-action {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--space-2);
  margin-top: var(--space-2);
}
</style>
