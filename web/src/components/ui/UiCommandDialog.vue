<script setup lang="ts">
// Command window (D-106, D-141): a small dialog with a command for a shell, copied to the
// clipboard as it opens, and what the command does. Where the browser does not allow the
// clipboard the window says so, and the command can still be selected. A page opens it with
// open(); further choices (such as how to run the command) go into the slot.
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import UiButton from './UiButton.vue'
import UiCode from './UiCode.vue'
import UiDialog, { type DialogHandle } from './UiDialog.vue'
import UiNotice from './UiNotice.vue'

/** What the window shows. */
export interface Command {
  title: string
  command: string
  /** Said once the command is on the clipboard: where to paste it. */
  copied: string
  /** What the command does. */
  text?: string
  /** What to check before running it, shown as a warning. */
  warning?: string
  /** A quiet note below. */
  hint?: string
}

/** What a page may call on its window through a template ref. */
export interface CommandDialogHandle {
  open: (c: Command) => Promise<void>
}

const { t } = useI18n()
// The dialog is in the page before it opens: a fixed title then gives it its name.
const dialog = ref<DialogHandle>()
const shown = ref<Command | null>(null)
const copied = ref<boolean | null>(null)

async function open(c: Command) {
  shown.value = c
  copied.value = null
  dialog.value?.open()
  try {
    await navigator.clipboard.writeText(c.command)
    copied.value = true
  } catch {
    copied.value = false
  }
}
const close = () => dialog.value?.close()

defineExpose<CommandDialogHandle>({ open })
</script>

<template>
  <UiDialog
    ref="dialog"
    :title="shown?.title ?? t('common.command')"
    wide
    @close="close"
  >
    <template v-if="shown">
      <UiNotice
        v-if="copied !== null"
        :tone="copied ? 'ok' : 'info'"
        role="status"
      >
        {{ copied ? shown.copied : t('common.copyFailed') }}
      </UiNotice>
      <UiNotice
        v-if="shown.warning"
        tone="warn"
      >
        {{ shown.warning }}
      </UiNotice>
      <UiCode
        :code="shown.command"
        :copy-label="t('common.copyCommand')"
        :copied-label="t('common.copied')"
      />
      <p
        v-if="shown.text"
        class="ui-command-text"
      >
        {{ shown.text }}
      </p>
      <slot />
      <p
        v-if="shown.hint"
        class="quiet ui-command-text"
      >
        {{ shown.hint }}
      </p>
    </template>
    <template #actions>
      <UiButton @click="close">
        {{ t('common.close') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.ui-command-text {
  margin: 0;
}
</style>
