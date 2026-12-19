<script setup lang="ts">
// The head of a Compose stack in a table grouped by stack (D-142), the same on every page:
// its name, what belongs to it (host, state, counts) and its actions at the end of the line.
// It stands in the heading row of UiTable, beside the button that folds the block.
defineProps<{ name: string }>()
</script>

<template>
  <span class="stack-head">
    <strong class="stack-head-name">{{ name }}</strong>
    <span class="stack-head-facts"><slot /></span>
    <span
      v-if="$slots.actions"
      class="stack-head-actions"
    ><slot name="actions" /></span>
  </span>
</template>

<style scoped>
.stack-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-4);
}

.stack-head-name {
  color: var(--color-navy-dark);
  font-family: var(--font-display);
  font-size: var(--text-lg);
  overflow-wrap: anywhere;
}

.stack-head-facts {
  display: flex;
  flex: 1 1 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-4);
  min-width: min(100%, 12rem);
}

/* Phones: the name and the actions on the first line, the rest below. */
@media (max-width: 639.98px) {
  .stack-head-name {
    flex: 1 1 0;
    min-width: 0;
  }

  .stack-head-facts {
    flex: 1 1 100%;
    flex-direction: column;
    align-items: flex-start;
    order: 1;
  }
}
</style>
