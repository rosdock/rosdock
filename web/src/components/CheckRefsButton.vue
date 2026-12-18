<script setup lang="ts">
// "Check now" for one stack or one image (D-141): its references go to the head of the queue
// of the update check. While they wait the button says so; references checked a moment ago
// are not asked again, and the button says that instead.
import { onBeforeUnmount, ref } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { checkRefs } from '../updates'
import UiButton from './ui/UiButton.vue'

const props = defineProps<{
  refs: string[]
  /** The references wait for their check (meta.asked, or checking of an image). */
  waiting?: boolean
  /** Text of the button; without it only the symbol shows, with label as its name. */
  text?: string
  label?: string
}>()

const { t, te, locale } = useText()
const busy = ref(false)
const note = ref('')
let timer: ReturnType<typeof setTimeout> | undefined

function say(text: string) {
  note.value = text
  clearTimeout(timer)
  timer = setTimeout(() => (note.value = ''), 4000)
}

async function check() {
  busy.value = true
  try {
    const { queued } = await checkRefs(props.refs)
    if (queued === 0) {
      say(t('updates.checkOne.recent'))
    }
  } catch (e) {
    say(errorText(e, t, te, locale.value))
  } finally {
    busy.value = false
  }
}
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <span class="check-refs">
    <UiButton
      v-if="text"
      variant="secondary"
      size="sm"
      icon="refresh"
      :busy="busy || waiting"
      :disabled="!refs.length"
      @click="check"
    >
      {{ waiting ? t('updates.checkOne.waiting') : text }}
    </UiButton>
    <UiButton
      v-else
      variant="quiet"
      size="sm"
      icon="refresh"
      :busy="busy || waiting"
      :disabled="!refs.length"
      :label="label"
      @click="check"
    />
    <span
      v-if="!text && waiting"
      class="quiet check-refs-note"
    >{{ t('updates.checkOne.waiting') }}</span>
    <span
      class="quiet check-refs-note"
      role="status"
    >{{ note }}</span>
  </span>
</template>

<style scoped>
.check-refs {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-2);
}

.check-refs-note {
  font-size: var(--text-sm);
}

.check-refs-note:empty {
  display: none;
}
</style>
