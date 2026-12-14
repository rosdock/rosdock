<script setup lang="ts">
// Field for a one-time code (issue #60): a row of boxes, one per digit, as wide as the other
// fields of the form. Underneath it is one input and not six, so that pasting, the browser's
// autofill and password managers keep working and screen readers find one field with one
// label (UiField). Anything but digits is dropped while typing. There is no maxlength: the
// browser would cut a pasted "123 456" to "123 45" before the spaces are gone; the input
// handler keeps the first digits instead.
import { computed, ref, useAttrs } from 'vue'
import UiField from './UiField.vue'

// class and style go to the field, every other attribute (autofocus, listeners) to the input.
defineOptions({ inheritAttrs: false })

const model = defineModel<string>({ default: '' })

const props = withDefaults(
  defineProps<{
    label: string
    hint?: string
    error?: string
    /** Number of digits. */
    length?: number
  }>(),
  { hint: undefined, error: undefined, length: 6 },
)

const attrs = useAttrs()
const outer = computed(() => ({ class: attrs.class, style: attrs.style }))
const inner = computed(() => Object.fromEntries(Object.entries(attrs).filter(([k]) => k !== 'class' && k !== 'style')))

const focused = ref(false)
const boxes = computed(() => Array.from({ length: props.length }, (_, i) => model.value[i] ?? ''))
/** The box the next digit goes into; the last one when the code is complete. */
const next = computed(() => Math.min(model.value.length, props.length - 1))

function input(e: Event) {
  const el = e.target as HTMLInputElement
  const digits = el.value.replace(/\D/g, '').slice(0, props.length)
  if (el.value !== digits) {
    el.value = digits
  }
  model.value = digits
}

/** A click on a box goes to the end: the digits are typed and deleted from there. */
function toEnd(e: Event) {
  const el = e.target as HTMLInputElement
  el.setSelectionRange(el.value.length, el.value.length)
}
</script>

<template>
  <UiField
    v-slot="{ id, describedBy, invalid }"
    v-bind="outer"
    :label="label"
    :hint="hint"
    :error="error"
  >
    <span :class="['ui-code-field', { 'ui-code-field-invalid': invalid }]">
      <span
        class="ui-code-field-boxes"
        :style="{ gridTemplateColumns: `repeat(${length}, minmax(0, 1fr))` }"
        aria-hidden="true"
      >
        <span
          v-for="(digit, i) in boxes"
          :key="i"
          :class="['ui-code-field-box', { 'ui-code-field-next': focused && i === next }]"
        >{{ digit }}</span>
      </span>
      <input
        v-bind="inner"
        :id="id"
        :value="model"
        class="ui-code-field-input"
        type="text"
        inputmode="numeric"
        autocomplete="one-time-code"
        :pattern="`[0-9]{${length}}`"
        :aria-describedby="describedBy"
        :aria-invalid="invalid || undefined"
        @input="input"
        @click="toEnd"
        @focus="focused = true"
        @blur="focused = false"
      >
    </span>
  </UiField>
</template>

<style scoped>
.ui-code-field {
  position: relative;
  display: block;
}

.ui-code-field-boxes {
  display: grid;
  gap: var(--space-2);
}

.ui-code-field-box {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 2.75rem;
  border: 1px solid var(--color-line-control);
  border-radius: var(--radius);
  background: var(--color-surface);
  color: var(--color-text);
  font-size: var(--text-xl);
  font-weight: var(--weight-medium);
  font-variant-numeric: tabular-nums;
}

.ui-code-field-next {
  border-color: var(--color-focus);
  box-shadow: inset 0 0 0 1px var(--color-focus);
}

.ui-code-field-invalid .ui-code-field-box {
  border-color: var(--color-red-text);
}

/* The input lies over the boxes, takes every tap and keystroke and shows nothing itself; the
   focus ring of the page goes round the whole row. */
.ui-code-field-input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: var(--radius);
  background: transparent;
  color: transparent;
  caret-color: transparent;
  font: inherit;
  -webkit-text-fill-color: transparent;
}

.ui-code-field-input::selection {
  background: transparent;
}

/* Autofill of the browser would paint the input over the boxes. */
.ui-code-field-input:-webkit-autofill {
  transition: background-color 0s 600000s;
}
</style>
