<script setup lang="ts">
// The result of an action on the page "Encryption", at the box it belongs to: the error, what
// was done, and the files that rosdock could not encrypt again (D-154). Whoever could open
// those before still can, so they are named, never left out.
import { errorText } from '../format'
import { useText } from '../i18n'
import UiNotice from './ui/UiNotice.vue'

defineProps<{
  error: unknown
  done: string
  skipped: string[]
}>()

const { t, te, locale } = useText()
</script>

<template>
  <UiNotice
    v-if="error"
    tone="error"
    role="alert"
  >
    {{ errorText(error, t, te, locale) }}
  </UiNotice>
  <UiNotice
    v-if="done"
    tone="ok"
    role="status"
  >
    {{ done }}
  </UiNotice>
  <UiNotice
    v-if="done && skipped.length"
    tone="warn"
    :title="t('encryption.skipped.title')"
  >
    {{ t('encryption.skipped.text') }}
    <template
      v-for="(p, i) in skipped"
      :key="p"
    >
      {{ i ? ', ' : ' ' }}<code class="enc-result-file">{{ p }}</code>
    </template>
  </UiNotice>
</template>

<style scoped>
.enc-result-file {
  overflow-wrap: anywhere;
}
</style>
