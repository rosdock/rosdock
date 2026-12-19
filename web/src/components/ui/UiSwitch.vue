<script setup lang="ts">
// Switch for on or off: a slide with its label beside it and a hint below. It is a
// checkbox with the role of a switch, so screen readers say "on" or "off". `tip` says on hover
// and on focus what a click does, such as "Turn on the Sablier integration" (prompt 9: the
// keyboard reaches it too). The slide is drawn, because a picture would need a data: URL (CSP).
import { useId } from 'vue'
import UiTip from './UiTip.vue'

const model = defineModel<boolean>({ default: false })

withDefaults(
  defineProps<{
    label: string
    hint?: string
    /** What a click does now; shows on hover and on focus. */
    tip?: string
    disabled?: boolean
  }>(),
  { hint: undefined, tip: undefined },
)

const id = useId()
</script>

<template>
  <div class="ui-switch">
    <UiTip
      v-if="tip"
      :text="tip"
      :focusable="false"
    >
      <input
        :id="id"
        v-model="model"
        class="ui-switch-input"
        type="checkbox"
        role="switch"
        :disabled="disabled"
        :aria-describedby="hint ? `${id}-hint` : undefined"
      >
    </UiTip>
    <input
      v-else
      :id="id"
      v-model="model"
      class="ui-switch-input"
      type="checkbox"
      role="switch"
      :disabled="disabled"
      :aria-describedby="hint ? `${id}-hint` : undefined"
    >
    <label
      :for="id"
      class="ui-switch-label"
    >{{ label }}</label>
    <p
      v-if="hint"
      :id="`${id}-hint`"
      class="ui-switch-hint"
    >
      {{ hint }}
    </p>
  </div>
</template>

<style scoped>
.ui-switch {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: var(--space-1) var(--space-2);
}

/* The target is as big as a target must be; the slide inside is 2.5 by 1.4 rem. */
.ui-switch-input {
  position: relative;
  flex: none;
  width: 2.75rem;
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

.ui-switch-input::before {
  position: absolute;
  top: 50%;
  left: 50%;
  box-sizing: border-box;
  width: 2.5rem;
  height: 1.4rem;
  border: 1.5px solid var(--color-line-control);
  border-radius: var(--radius-full);
  background: var(--color-grey-tint);
  content: '';
  transform: translate(-50%, -50%);
  transition: background-color 0.15s, border-color 0.15s;
}

.ui-switch-input::after {
  position: absolute;
  top: 50%;
  left: calc(50% - 1.25rem + 0.2rem);
  width: 1rem;
  height: 1rem;
  border-radius: 50%;
  background: var(--color-grey);
  content: '';
  transform: translateY(-50%);
  transition: left 0.15s, background-color 0.15s;
}

.ui-switch-input:checked::before {
  border-color: var(--color-navy);
  background: var(--color-navy);
}

.ui-switch-input:checked::after {
  left: calc(50% + 1.25rem - 1.2rem);
  background: var(--color-surface);
}

@media (prefers-reduced-motion: reduce) {
  .ui-switch-input::before,
  .ui-switch-input::after {
    transition: none;
  }
}

.ui-switch-input:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.ui-switch-label {
  margin: 0;
  font-weight: var(--weight-normal);
  cursor: pointer;
}

.ui-switch-hint {
  grid-column: 2;
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
