<script setup lang="ts">
// Select with label, hint and error (UiField). The arrow is a symbol of its own: the CSP
// forbids data: URLs for a background image.
import { computed, useAttrs } from 'vue'
import AppIcon from '../AppIcon.vue'
import UiField from './UiField.vue'

// class and style go to the field, every other attribute (disabled, listeners) to the select.
defineOptions({ inheritAttrs: false })

export interface Option {
  value: string
  label: string
  /** The language of the label when it is not the page's, such as a language named in itself. */
  lang?: string
}

const model = defineModel<string>({ default: '' })

withDefaults(
  defineProps<{
    label: string
    options: Option[]
    hint?: string
    error?: string
    inline?: boolean
    hideLabel?: boolean
    width?: string
  }>(),
  { hint: undefined, error: undefined, width: undefined },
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
    :inline="inline"
    :hide-label="hideLabel"
  >
    <span
      class="ui-select-field"
      :style="width ? { width } : undefined"
    >
      <select
        v-bind="inner"
        :id="id"
        v-model="model"
        class="ui-control"
        :aria-describedby="describedBy"
        :aria-invalid="invalid || undefined"
      >
        <option
          v-for="o in options"
          :key="o.value"
          :value="o.value"
          :lang="o.lang"
        >
          {{ o.label }}
        </option>
      </select>
      <AppIcon
        name="chevronDown"
        class="ui-select-field-icon"
      />
    </span>
  </UiField>
</template>

<style scoped>
.ui-select-field {
  position: relative;
  display: flex;
  min-width: 0;
  max-width: 100%;
}

.ui-select-field .ui-control {
  width: 100%;
}

.ui-select-field-icon {
  position: absolute;
  top: 50%;
  right: var(--space-2);
  width: 1rem;
  height: 1rem;
  color: var(--color-text-muted);
  transform: translateY(-50%);
  pointer-events: none;
}
</style>
