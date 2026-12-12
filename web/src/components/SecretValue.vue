<script setup lang="ts">
// A value that may be hidden (prompt 6.18): like a password field, an eye beside it reveals
// it with one click and hides it again with the next. The plaintext lives only in the memory
// of the page; a button copies it.
import { computed, onBeforeUnmount, ref } from 'vue'
import { hidden } from '../hosts'
import { useText } from '../i18n'
import AppIcon from './AppIcon.vue'

const props = defineProps<{
  /** The value as the server has it, with *** where it is hidden. */
  text: string
  /** The plaintext after a reveal; undefined while hidden. */
  revealed?: string
  /** What the value is, for screen readers: the name of the variable or label. */
  label: string
  busy?: boolean
}>()
const emit = defineEmits<{ toggle: [] }>()
const { t } = useText()

const isHidden = computed(() => hidden(props.text))
const shown = computed(() => props.revealed ?? props.text)
const copied = ref('')
let timer: ReturnType<typeof setTimeout> | undefined

async function copy() {
  try {
    await navigator.clipboard.writeText(shown.value)
    copied.value = t('secret.copied')
  } catch {
    copied.value = t('secret.copyFailed')
  }
  clearTimeout(timer)
  timer = setTimeout(() => (copied.value = ''), 2000)
}
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <span class="secret">
    <code
      class="wrap"
      :class="{ masked: isHidden && revealed === undefined }"
    >{{ shown }}</code>
    <button
      v-if="isHidden"
      type="button"
      class="icon-button"
      :aria-pressed="revealed !== undefined"
      :aria-label="revealed === undefined ? t('secret.reveal', { name: label }) : t('secret.hide', { name: label })"
      :title="revealed === undefined ? t('secret.reveal', { name: label }) : t('secret.hide', { name: label })"
      :disabled="busy"
      @click="emit('toggle')"
    >
      <AppIcon :name="revealed === undefined ? 'eye' : 'eyeOff'" />
    </button>
    <button
      v-if="revealed !== undefined"
      type="button"
      class="icon-button"
      :aria-label="t('secret.copy', { name: label })"
      :title="t('secret.copy', { name: label })"
      @click="copy"
    >
      <AppIcon name="copy" />
    </button>
    <span
      class="copied"
      aria-live="polite"
    >{{ copied }}</span>
  </span>
</template>
