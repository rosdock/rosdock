<script setup lang="ts">
// Buttons for Markdown above a text field (D-167): bold, a list to check off, bullets and a
// link, at the selection of the field, so that nobody has to know the signs. The field is the
// textarea inside the element that field returns. On the right the switch between writing
// and a preview of how the text will look; while the preview shows, the buttons rest.
import { nextTick } from 'vue'
import { useText } from '../i18n'
import { format, type Format } from '../mdedit'
import UiButton from './ui/UiButton.vue'

const model = defineModel<string>({ default: '' })
const preview = defineModel<boolean>('preview', { default: false })
const props = defineProps<{ field: () => HTMLElement | null | undefined }>()
const { t } = useText()

async function apply(f: Format) {
  const area = props.field()?.querySelector('textarea')
  const start = area?.selectionStart ?? model.value.length
  const end = area?.selectionEnd ?? model.value.length
  const out = format(f, model.value, start, end)
  model.value = out.text
  await nextTick()
  area?.focus()
  area?.setSelectionRange(out.start, out.end)
}

async function write() {
  preview.value = false
  await nextTick()
  props.field()?.querySelector('textarea')?.focus()
}
</script>

<template>
  <div class="md-tools">
    <div
      class="md-tools-group"
      role="group"
      :aria-label="t('tasks.form.md.label')"
    >
      <UiButton
        variant="quiet"
        size="sm"
        :disabled="preview"
        @mousedown.prevent
        @click="apply('bold')"
      >
        {{ t('tasks.form.md.bold') }}
      </UiButton>
      <UiButton
        variant="quiet"
        size="sm"
        :disabled="preview"
        @mousedown.prevent
        @click="apply('step')"
      >
        {{ t('tasks.form.md.step') }}
      </UiButton>
      <UiButton
        variant="quiet"
        size="sm"
        :disabled="preview"
        @mousedown.prevent
        @click="apply('list')"
      >
        {{ t('tasks.form.md.list') }}
      </UiButton>
      <UiButton
        variant="quiet"
        size="sm"
        :disabled="preview"
        @mousedown.prevent
        @click="apply('link')"
      >
        {{ t('tasks.form.md.link') }}
      </UiButton>
    </div>
    <div
      class="md-tools-group md-tools-view"
      role="group"
      :aria-label="t('tasks.form.md.view')"
    >
      <UiButton
        variant="quiet"
        size="sm"
        :aria-pressed="!preview"
        @click="write"
      >
        {{ t('tasks.form.md.write') }}
      </UiButton>
      <UiButton
        variant="quiet"
        size="sm"
        :aria-pressed="preview"
        @click="preview = true"
      >
        {{ t('tasks.form.md.preview') }}
      </UiButton>
    </div>
  </div>
</template>

<style scoped>
.md-tools {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-3);
  align-items: center;
  justify-content: space-between;
}

.md-tools-group {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

/* The view that shows is marked, like a tab. */
.md-tools-view :deep([aria-pressed='true']) {
  box-shadow: inset 0 -2px 0 var(--color-navy);
}
</style>
