<script setup lang="ts">
// Buttons for Markdown above a text field (D-167): bold, a list, a step to check off and a
// link, at the selection of the field, so that nobody has to know the signs. The field is the
// textarea inside the element that field returns.
import { nextTick } from 'vue'
import { useText } from '../i18n'
import { format, type Format } from '../mdedit'
import UiButton from './ui/UiButton.vue'

const model = defineModel<string>({ default: '' })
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
</script>

<template>
  <div
    class="md-tools"
    role="group"
    :aria-label="t('tasks.form.md.label')"
  >
    <UiButton
      variant="quiet"
      size="sm"
      @mousedown.prevent
      @click="apply('bold')"
    >
      {{ t('tasks.form.md.bold') }}
    </UiButton>
    <UiButton
      variant="quiet"
      size="sm"
      @mousedown.prevent
      @click="apply('list')"
    >
      {{ t('tasks.form.md.list') }}
    </UiButton>
    <UiButton
      variant="quiet"
      size="sm"
      @mousedown.prevent
      @click="apply('step')"
    >
      {{ t('tasks.form.md.step') }}
    </UiButton>
    <UiButton
      variant="quiet"
      size="sm"
      @mousedown.prevent
      @click="apply('link')"
    >
      {{ t('tasks.form.md.link') }}
    </UiButton>
  </div>
</template>

<style scoped>
.md-tools {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}
</style>
