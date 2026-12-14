<script setup lang="ts">
// Details to open (D-106): a line in the colour of a link that shows what lies behind it, for
// things most people do not need every time (technical details, long lists).
defineProps<{ summary: string }>()
</script>

<template>
  <details class="ui-details">
    <summary class="ui-details-summary">
      {{ summary }}
    </summary>
    <div class="ui-details-body">
      <slot />
    </div>
  </details>
</template>

<style scoped>
.ui-details {
  margin: 0;
}

.ui-details-summary {
  width: fit-content;
  min-height: var(--control-min);
  padding-block: var(--space-1);
  color: var(--color-blue-text);
  font-weight: var(--weight-medium);
  cursor: pointer;
}

.ui-details-body {
  margin-top: var(--space-2);
}
</style>
