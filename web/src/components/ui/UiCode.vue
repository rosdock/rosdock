<script setup lang="ts">
// Code block (D-106): text to paste somewhere else, a Compose snippet or commands for a
// shell, in the monospace font with its own scroll bar, and a button that copies it: a symbol
// in the corner with its name as a hint, so that the block stays light; with text only where
// copying is the one main action of the view. The button says so for two seconds once it
// copied; where the browser does not allow the clipboard, the text can still be selected. The
// block takes the focus, so that it scrolls with the keyboard too.
import { onBeforeUnmount, ref, useSlots } from 'vue'
import UiButton from './UiButton.vue'
import UiIconButton from './UiIconButton.vue'

const props = defineProps<{
  code: string
  /** Text of the button: "Copy snippet". */
  copyLabel: string
  /** Text after copying: "Copied". */
  copiedLabel: string
  /** The one main action of the view (the commands of an invite). */
  primary?: boolean
}>()

const slots = useSlots()
const done = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    done.value = true
    clearTimeout(timer)
    timer = setTimeout(() => (done.value = false), 2000)
  } catch {
    done.value = false
  }
}
/** The symbol in the corner: the same, its own name for the check of the buttons. */
const copyCode = () => copy(props.code)
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <div class="ui-code">
    <div :class="['ui-code-frame', { 'ui-code-frame-copy': !primary }]">
      <pre
        class="ui-code-block"
        tabindex="0"
      ><code>{{ code }}</code></pre>
      <div
        v-if="!primary"
        class="ui-code-copy"
      >
        <UiIconButton
          :icon="done ? 'ok' : 'copy'"
          :label="done ? copiedLabel : copyLabel"
          @click="copyCode"
        />
      </div>
    </div>
    <div
      v-if="primary || slots.actions"
      class="ui-code-actions"
    >
      <UiButton
        v-if="primary"
        variant="primary"
        size="sm"
        icon="copy"
        @click="copy(code)"
      >
        {{ done ? copiedLabel : copyLabel }}
      </UiButton>
      <slot name="actions" />
    </div>
    <span
      class="visually-hidden"
      aria-live="polite"
    >{{ done ? copiedLabel : '' }}</span>
  </div>
</template>

<style scoped>
.ui-code {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
}

.ui-code-frame {
  position: relative;
  min-width: 0;
}

.ui-code-copy {
  position: absolute;
  inset-block-start: var(--space-2);
  inset-inline-end: var(--space-2);
}

.ui-code-block {
  max-height: 20rem;
  margin: 0;
  overflow: auto;
  padding: var(--space-3);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface-sunken);
  font-family: var(--font-mono);
  font-size: var(--text-mono);
  white-space: pre;
}

/* Room for the symbol in the corner, so that it does not cover the first line. */
.ui-code-frame-copy .ui-code-block {
  padding-inline-end: calc(var(--space-3) + var(--space-8));
}

.ui-code-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
