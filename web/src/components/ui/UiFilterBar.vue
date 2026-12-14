<script setup lang="ts">
// Row of filters above a list (D-106): compact fields side by side that wrap on narrow
// screens, and room for "Reset" at the end. Replaces the rows of large fields of A2 to A4.2.
// "inset": at the top of a box without padding (below the tabs of a host), with its own space.

defineProps<{ inset?: boolean }>()
</script>

<template>
  <div :class="['ui-filter-bar', { 'ui-filter-bar-inset': inset }]">
    <slot />
    <div
      v-if="$slots.end"
      class="ui-filter-bar-end"
    >
      <slot name="end" />
    </div>
  </div>
</template>

<style scoped>
.ui-filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-2) var(--space-3);
}

.ui-filter-bar > :deep(*) {
  flex: 0 1 12rem;
}

.ui-filter-bar-inset {
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-line-soft);
}

.ui-filter-bar-end {
  display: flex;
  flex: none !important;
  gap: var(--space-2);
  margin-left: auto;
}

@media (max-width: 639.98px) {
  .ui-filter-bar > :deep(*) {
    flex: 1 1 100%;
  }
}
</style>
