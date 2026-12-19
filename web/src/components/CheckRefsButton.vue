<script setup lang="ts">
// "Check now" for one stack or one image (D-141): its references go to the head of the queue
// of the update check. Only a symbol (D-142): its hint says what it checks and when that was
// checked last, or that it waits; references checked a moment ago are not asked again, and a
// text beside the button says that.
import { computed, onBeforeUnmount, ref } from 'vue'
import { errorText, formatAgo } from '../format'
import { useText } from '../i18n'
import { checkRefs } from '../updates'
import UiIconButton from './ui/UiIconButton.vue'

const props = defineProps<{
  refs: string[]
  /** The references wait for their check (meta.asked, or checking of an image). */
  waiting?: boolean
  /** What the button checks: its name. */
  label: string
  /** When the references were checked last. */
  checked?: string
}>()

const { t, te, locale } = useText()
const busy = ref(false)
const note = ref('')
/** The time of the hint: that of the moment it opens. */
const now = ref(Date.now())
const hint = computed(() => {
  if (props.waiting) {
    return t('updates.checkOne.waiting')
  }
  return props.checked ? t('updates.checkOne.last', { label: props.label, ago: formatAgo(props.checked, now.value, locale.value) }) : props.label
})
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
  <span
    class="check-refs"
    @mouseenter="now = Date.now()"
    @focusin="now = Date.now()"
  >
    <UiIconButton
      icon="refresh"
      :busy="busy || waiting"
      :disabled="!refs.length"
      :label="hint"
      @click="check"
    />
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
  justify-content: flex-end;
  gap: var(--space-1) var(--space-2);
}

.check-refs-note {
  font-size: var(--text-sm);
}

.check-refs-note:empty {
  display: none;
}
</style>
