<script setup lang="ts">
// Form field (D-106): label, the control, a hint and an error, tied together for screen
// readers. The slot gets the id and the ids of hint and error for the control.
import { computed, useId } from 'vue'

const props = withDefaults(
  defineProps<{
    label: string
    hint?: string
    error?: string
    /** Label beside the control (filters), instead of above it. */
    inline?: boolean
    /** Label only for screen readers (a search field with a placeholder). */
    hideLabel?: boolean
  }>(),
  { hint: undefined, error: undefined },
)

const id = useId()
const describedBy = computed(() => [props.hint && `${id}-hint`, props.error && `${id}-error`].filter(Boolean).join(' ') || undefined)
</script>

<template>
  <div :class="['ui-field', { 'ui-field-inline': inline }]">
    <label
      :for="id"
      :class="['ui-field-label', { 'visually-hidden': hideLabel }]"
    >{{ label }}</label>
    <slot
      :id="id"
      :described-by="describedBy"
      :invalid="!!error"
    />
    <p
      v-if="hint"
      :id="`${id}-hint`"
      class="ui-field-hint"
    >
      {{ hint }}
    </p>
    <p
      v-if="error"
      :id="`${id}-error`"
      class="ui-field-error"
    >
      {{ error }}
    </p>
  </div>
</template>

<style scoped>
.ui-field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;
}

.ui-field-inline {
  flex-direction: row;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

/* The margin is reset, because the old global label rule of styles.css would add space above. */
.ui-field-label {
  margin: 0;
  font-size: var(--text-sm);
  font-weight: var(--weight-medium);
  color: var(--color-text);
}

.ui-field-inline .ui-field-label {
  font-weight: var(--weight-normal);
  color: var(--color-text-muted);
}

.ui-field-hint {
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.ui-field-error {
  font-size: var(--text-sm);
  font-weight: var(--weight-medium);
  color: var(--color-red-text);
}
</style>
