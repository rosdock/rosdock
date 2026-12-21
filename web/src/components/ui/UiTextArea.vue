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
    /** As wide as its place (UiField). */
    wide?: boolean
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
    :wide="wide"
  >
    <!-- Tools between the label and the field, such as the Markdown buttons of a task. -->
    <slot name="tools" />
    <!-- In place of the text, how it will look; the page decides when. -->
    <div
      v-if="$slots.preview"
      class="ui-text-area-preview"
      :style="{ minHeight: `calc(${rows} * 1.5em + 2 * var(--space-2))` }"
    >
      <slot name="preview" />
    </div>
    <textarea
      v-else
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
.ui-text-area-preview {
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface);
  overflow-wrap: anywhere;
}

.ui-text-area {
  width: 100%;
  height: auto;
  min-height: var(--control-height);
  padding: var(--space-2) var(--space-3);
  resize: vertical;
}
</style>
