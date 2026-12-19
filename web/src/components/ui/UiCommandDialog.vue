<script setup lang="ts">
// Command window (D-106, D-141): a small dialog with a command for a shell, copied to the
// clipboard as it opens, and what the command does. Where the browser does not allow the
// clipboard the window says so, and the command can still be selected. A page opens it with
// open(). Where the page knows a way to the place the command runs (a link for ssh, a page with a
// terminal), the window offers it: a link cannot carry the command, so the window first copies
// the one to paste there, shows it and then opens the link (D-145).
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { IconName } from '../AppIcon.vue'
import UiButton from './UiButton.vue'
import UiCode from './UiCode.vue'
import UiDialog, { type DialogHandle } from './UiDialog.vue'
import UiNotice from './UiNotice.vue'

/** A link to the place where the command runs. */
export interface Way {
  label: string
  icon: IconName
  href: string
  /** A page, in a tab of its own; otherwise a program of the computer opens the link. */
  newTab?: boolean
}

/** How to get to where the command runs, and what to paste there. */
export interface Connect {
  intro: string
  ways: Way[]
  command: string
  /** Said once this command is on the clipboard. */
  copied: string
  hint?: string
}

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
  connect?: Connect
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
  await copy(c.command)
}

async function copy(command: string) {
  try {
    await navigator.clipboard.writeText(command)
    copied.value = true
  } catch {
    copied.value = false
  }
}

async function go(c: Connect, way: Way) {
  if (shown.value) {
    shown.value = { ...shown.value, command: c.command, copied: c.copied }
  }
  // First the clipboard: once the other window has the focus, the browser refuses it.
  await copy(c.command)
  if (way.newTab) {
    window.open(way.href, '_blank', 'noopener,noreferrer')
  } else {
    window.location.assign(way.href)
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
      <div
        v-if="shown.connect"
        class="ui-command-connect"
      >
        <p class="ui-command-text">
          {{ shown.connect.intro }}
        </p>
        <div class="ui-command-ways">
          <UiButton
            v-for="way in shown.connect.ways"
            :key="way.href"
            :icon="way.icon"
            @click="go(shown.connect, way)"
          >
            {{ way.label }}
          </UiButton>
        </div>
        <p
          v-if="shown.connect.hint"
          class="quiet ui-command-text"
        >
          {{ shown.connect.hint }}
        </p>
      </div>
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

.ui-command-connect {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.ui-command-ways {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
