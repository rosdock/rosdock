<script setup lang="ts">
// Code block (D-106): text to paste somewhere else, a Compose snippet or commands for a
// shell, in the monospace font with its own scroll bar, and a button that copies it. The
// button says so for two seconds once it copied; where the browser does not allow the
// clipboard, the text can still be selected. The block takes the focus, so that it scrolls
// with the keyboard too.
import { onBeforeUnmount, ref } from 'vue'
import UiButton from './UiButton.vue'

defineProps<{
  code: string
  /** Text of the button: "Copy snippet". */
  copyLabel: string
  /** Text after copying: "Copied". */
  copiedLabel: string
  /** The one main action of the view (the commands of an invite). */
  primary?: boolean
}>()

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
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <div class="ui-code">
    <pre
      class="ui-code-block"
      tabindex="0"
    ><code>{{ code }}</code></pre>
    <div class="ui-code-actions">
      <UiButton
        :variant="primary ? 'primary' : 'secondary'"
        size="sm"
        icon="copy"
        @click="copy(code)"
      >
        {{ done ? copiedLabel : copyLabel }}
      </UiButton>
      <slot name="actions" />
      <span
        class="visually-hidden"
        aria-live="polite"
      >{{ done ? copiedLabel : '' }}</span>
    </div>
  </div>
</template>

<style scoped>
.ui-code {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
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

.ui-code-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
