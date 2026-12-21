<script setup lang="ts">
// Field for several lines (UiField), for lists with one entry per line (addresses, ranges):
// label, hint and error tied to it like a text field, in the monospace font with `mono`.
import { computed, useAttrs } from 'vue'
import UiField from './UiField.vue'

// class and style go to the field, every other attribute to the textarea itself.
defineOptions({ inheritAttrs: false })

const model = defineModel<string>({ default: '' })

withDefaults(
  defineProps<{
    label: string
    hint?: string
    error?: string
    rows?: number
    required?: boolean
    /** Technical values (addresses, ranges) in the monospace font. */
    mono?: boolean
  }>(),
  { hint: undefined, error: undefined, rows: 3 },
)

const attrs = useAttrs()
const outer = computed(() => ({ class: attrs.class, style: attrs.style }))
const inner = computed(() => Object.fromEntries(Object.entries(attrs).filter(([k]) => k !== 'class' && k !== 'style')))
</script>

<template>
  <UiField
    v-slot="{ id, describedBy, invalid }"
    v-bind="outer"
    :label="label"
    :hint="hint"
    :error="error"
  >
    <!-- Tools between the label and the field, such as the Markdown buttons of a task. -->
    <slot name="tools" />
    <textarea
      v-bind="inner"
      :id="id"
      v-model="model"
      :rows="rows"
      :class="['ui-control', 'ui-text-area', { mono }]"
      :required="required"
      :aria-describedby="describedBy"
      :aria-invalid="invalid || undefined"
    />
  </UiField>
</template>

<style scoped>
.ui-text-area {
  width: 100%;
  height: auto;
  min-height: var(--control-height);
  padding: var(--space-2) var(--space-3);
  resize: vertical;
}
</style>
