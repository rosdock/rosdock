<script setup lang="ts">
// Checkbox or radio with its label (D-106): the box at the start, the label beside it, a hint
// below, tied to the control for screen readers. A checkbox with `value` takes a list as its
// model (one of several), without one a yes or no; a radio takes the value of the chosen one.
// `hideLabel` keeps the label for screen readers only, for a box in a row that names itself.
// A checkbox always shows the model: if the page keeps the old value (a change that waits for
// the server), the box goes back to it. (A radio cannot: the browser has already cleared the
// one chosen before.)
import { computed, nextTick, useId } from 'vue'

const model = defineModel<unknown>()

const props = withDefaults(
  defineProps<{
    label: string
    type?: 'checkbox' | 'radio'
    value?: string
    hint?: string
    name?: string
    disabled?: boolean
    hideLabel?: boolean
  }>(),
  { type: 'checkbox', value: undefined, hint: undefined, name: undefined },
)

const id = useId()
const checked = computed(() => {
  const m = model.value
  if (props.type === 'radio') {
    return m === props.value
  }
  return Array.isArray(m) ? m.includes(props.value) : !!m
})

function change(e: Event) {
  const box = e.target as HTMLInputElement
  const on = box.checked
  if (props.type === 'checkbox') {
    void nextTick(() => {
      box.checked = checked.value
    })
  }
  if (props.type === 'radio') {
    if (on) {
      model.value = props.value
    }
    return
  }
  const m = model.value
  if (Array.isArray(m)) {
    model.value = on ? [...m.filter((v) => v !== props.value), props.value] : m.filter((v) => v !== props.value)
    return
  }
  model.value = on
}
</script>

<template>
  <!-- A box without a visible label and without a hint may stand in a line of text (a cell of
       a table): then it is a span, as a div is not allowed there. -->
  <component
    :is="hideLabel && !hint ? 'span' : 'div'"
    class="ui-check"
  >
    <input
      :id="id"
      class="ui-check-input"
      :type="type"
      :name="name"
      :value="value"
      :checked="checked"
      :disabled="disabled"
      :aria-describedby="hint ? `${id}-hint` : undefined"
      @change="change"
    >
    <label
      :for="id"
      :class="['ui-check-label', { 'visually-hidden': hideLabel }]"
    >{{ label }}</label>
    <p
      v-if="hint"
      :id="`${id}-hint`"
      class="ui-check-hint"
    >
      {{ hint }}
    </p>
  </component>
</template>

<style scoped>
.ui-check {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 0 var(--space-1);
}

/* The control is as big as a target must be (24 px with a mouse, 44 px by touch); the box
   inside is drawn, because a picture of a tick would need a data: URL (CSP). */
.ui-check-input {
  position: relative;
  flex: none;
  width: var(--control-min);
  min-width: var(--control-min);
  height: var(--control-min);
  min-height: 0;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  appearance: none;
  cursor: pointer;
}

.ui-check-input::before {
  position: absolute;
  top: 50%;
  left: 50%;
  box-sizing: border-box;
  width: 1.125rem;
  height: 1.125rem;
  border: 1.5px solid var(--color-line-control);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
  content: '';
  transform: translate(-50%, -50%);
}

.ui-check-input[type='radio']::before {
  border-radius: 50%;
}

.ui-check-input:checked::before {
  border-color: var(--color-navy);
  background: var(--color-navy);
}

.ui-check-input[type='checkbox']:checked::after {
  position: absolute;
  top: 50%;
  left: 50%;
  width: 0.3rem;
  height: 0.6rem;
  border: solid var(--color-surface);
  border-width: 0 2px 2px 0;
  content: '';
  transform: translate(-50%, -60%) rotate(45deg);
}

.ui-check-input[type='radio']:checked::after {
  position: absolute;
  top: 50%;
  left: 50%;
  width: 0.45rem;
  height: 0.45rem;
  border-radius: 50%;
  background: var(--color-surface);
  content: '';
  transform: translate(-50%, -50%);
}

.ui-check-input:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.ui-check-label {
  margin: 0;
  font-weight: var(--weight-normal);
  cursor: pointer;
}

.ui-check-hint {
  grid-column: 2;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
