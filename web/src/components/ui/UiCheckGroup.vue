<script setup lang="ts">
// Group of checkboxes or radios (D-106): a fieldset whose legend looks like the label of a
// field, the choices below each other or, with `inline`, side by side.
defineProps<{
  label: string
  inline?: boolean
}>()
</script>

<template>
  <fieldset :class="['ui-check-group', { 'ui-check-group-inline': inline }]">
    <legend class="ui-check-group-label">
      {{ label }}
    </legend>
    <div class="ui-check-group-items">
      <slot />
    </div>
  </fieldset>
</template>

<style scoped>
.ui-check-group {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.ui-check-group-label {
  margin-bottom: var(--space-1);
  padding: 0;
  color: var(--color-text);
  font-size: var(--text-sm);
  font-weight: var(--weight-medium);
}

.ui-check-group-items {
  display: flex;
  flex-direction: column;
}

.ui-check-group-inline .ui-check-group-items {
  flex-flow: row wrap;
  gap: 0 var(--space-4);
}
</style>
