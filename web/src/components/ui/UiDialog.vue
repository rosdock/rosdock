<script setup lang="ts">
// Dialog (D-106): a native modal dialog with its title and a close button in the head, the
// content, and the actions at the foot, the main one last. Escape and the close button send
// `close`; the page decides whether it closes. A form in the dialog names its id in the
// `form` attribute of its submit button, so the button may stand in the foot.
import { ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import UiButton from './UiButton.vue'

/** What a page may call on its dialog through a template ref. */
export interface DialogHandle {
  open: () => void
  close: () => void
}

withDefaults(
  defineProps<{
    title: string
    /** Room for a table or a block of code. */
    wide?: boolean
  }>(),
  { wide: false },
)
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const id = useId()
const el = ref<HTMLDialogElement | null>(null)

defineExpose<DialogHandle>({
  open: () => el.value?.showModal(),
  close: () => el.value?.close(),
})
</script>

<template>
  <dialog
    ref="el"
    :class="['ui-dialog', { 'ui-dialog-wide': wide }]"
    :aria-labelledby="`${id}-title`"
    @cancel.prevent="emit('close')"
  >
    <!-- div rather than header and footer: inside a dialog those would be landmarks of the whole page -->
    <div class="ui-dialog-head">
      <h2
        :id="`${id}-title`"
        class="ui-dialog-title"
      >
        {{ title }}
      </h2>
      <UiButton
        variant="quiet"
        size="sm"
        icon="close"
        :label="t('common.close')"
        @click="emit('close')"
      />
    </div>
    <div class="ui-dialog-body">
      <slot />
    </div>
    <div
      v-if="$slots.actions"
      class="ui-dialog-actions"
    >
      <slot name="actions" />
    </div>
  </dialog>
</template>

<style scoped>
.ui-dialog {
  width: min(100% - 2rem, 30rem);
  max-height: calc(100% - 2rem);
  padding: 0;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  color: var(--color-text);
  box-shadow: var(--shadow-overlay);
}

.ui-dialog-wide {
  width: min(100% - 2rem, 46rem);
}

/* Only the body scrolls, so the title and the buttons stay in sight on small screens. The
   display is set for the open dialog only: a closed dialog stays hidden. */
.ui-dialog[open] {
  display: flex;
  flex-direction: column;
}

/* The page behind darkens in the dark navy of the logo; browsers that do not pass variables to
   the backdrop take the fixed value. */
.ui-dialog::backdrop {
  background: rgb(18 52 75 / 50%);
  background: color-mix(in srgb, var(--color-navy-dark) 50%, transparent);
}

.ui-dialog-head {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-3) var(--space-2) var(--space-5);
}

.ui-dialog-title {
  flex: 1;
  margin: 0;
  font-size: var(--text-lg);
}

.ui-dialog-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-height: 0;
  overflow-y: auto;
  padding: 0 var(--space-5) var(--space-4);
}

.ui-dialog-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-5);
  border-top: 1px solid var(--color-line);
  background: var(--color-surface-sunken);
}
</style>
