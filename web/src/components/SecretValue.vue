<script setup lang="ts">
// A value that may be hidden (prompt 6.18): like a password field, an eye beside it reveals
// it with one click and hides it again with the next. The plaintext lives only in the memory
// of the page; a button copies it. The buttons are quiet icon buttons (D-106).
import { computed, onBeforeUnmount, ref } from 'vue'
import { hidden } from '../hosts'
import { useText } from '../i18n'
import UiButton from './ui/UiButton.vue'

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
    <code :class="['secret-value', { 'secret-masked': isHidden && revealed === undefined }]">{{ shown }}</code>
    <UiButton
      v-if="isHidden"
      variant="quiet"
      size="sm"
      :icon="revealed === undefined ? 'eye' : 'eyeOff'"
      :label="revealed === undefined ? t('secret.reveal', { name: label }) : t('secret.hide', { name: label })"
      :aria-pressed="revealed !== undefined"
      :disabled="busy"
      @click="emit('toggle')"
    />
    <UiButton
      v-if="revealed !== undefined"
      variant="quiet"
      size="sm"
      icon="copy"
      :label="t('secret.copy', { name: label })"
      @click="copy"
    />
    <span
      class="secret-copied"
      aria-live="polite"
    >{{ copied }}</span>
  </span>
</template>

<style scoped>
.secret {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
  max-width: 100%;
}

.secret-value {
  min-width: 0;
  overflow-wrap: anywhere;
}

.secret-masked {
  color: var(--color-text-muted);
}

.secret-copied {
  color: var(--color-green-text);
  font-size: var(--text-sm);
}
</style>
