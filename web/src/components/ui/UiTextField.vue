<script setup lang="ts">
// Text field with label, hint and error (UiField). Search fields get a magnifier and can
// hide their label behind a placeholder; screen readers still read it. With suggestions the
// browser offers them while typing, and any other value can still be typed (D-167).
import { computed, useAttrs, useId } from 'vue'
import AppIcon from '../AppIcon.vue'
import UiField from './UiField.vue'

// class and style go to the field, every other attribute (list, inputmode, listeners) to the
// input itself.
defineOptions({ inheritAttrs: false })

const model = defineModel<string>({ default: '' })

const props = withDefaults(
  defineProps<{
    label: string
    type?: 'text' | 'search' | 'password' | 'number' | 'url' | 'datetime-local' | 'date' | 'time'
    placeholder?: string
    hint?: string
    error?: string
    inline?: boolean
    hideLabel?: boolean
    autocomplete?: string
    required?: boolean
    /** Width of the field, as a CSS length, at most the space there is; full width without it. */
    width?: string
    /** Values the browser offers while typing; others stay allowed. */
    suggestions?: string[]
  }>(),
  { type: 'text', placeholder: undefined, hint: undefined, error: undefined, autocomplete: undefined, width: undefined, suggestions: undefined },
)
const listId = useId()

const attrs = useAttrs()
const outer = computed(() => ({ class: attrs.class, style: attrs.style }))
const inner = computed(() => Object.fromEntries(Object.entries(attrs).filter(([k]) => k !== 'class' && k !== 'style')))
/** The list of the field: its own with suggestions, else one the page gave (list="…"). */
const list = computed(() => (props.suggestions?.length ? listId : (attrs.list as string | undefined)))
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
      class="ui-text-field"
      :style="width ? { width } : undefined"
    >
      <AppIcon
        v-if="type === 'search'"
        name="search"
        class="ui-text-field-icon"
      />
      <input
        v-bind="inner"
        :id="id"
        v-model="model"
        :type="type"
        :class="['ui-control', { 'ui-text-field-search': type === 'search' }]"
        :placeholder="placeholder"
        :autocomplete="autocomplete"
        :required="required"
        :aria-describedby="describedBy"
        :aria-invalid="invalid || undefined"
        :list="list"
      >
      <datalist
        v-if="suggestions?.length"
        :id="listId"
      >
        <option
          v-for="v in suggestions"
          :key="v"
          :value="v"
        />
      </datalist>
    </span>
  </UiField>
</template>

<style scoped>
.ui-text-field {
  position: relative;
  display: flex;
  min-width: 0;
  max-width: 100%;
}

.ui-text-field .ui-control {
  width: 100%;
}

.ui-text-field-icon {
  position: absolute;
  top: 50%;
  left: var(--space-3);
  width: 1rem;
  height: 1rem;
  color: var(--color-text-muted);
  transform: translateY(-50%);
  pointer-events: none;
}

.ui-text-field-search {
  padding-left: var(--space-8);
}
</style>
