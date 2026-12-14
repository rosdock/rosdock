<script setup lang="ts">
// The page for a start that failed (the session could not be read): the reason and a way to
// try again, in the frame of the sign-in.
import { computed } from 'vue'
import AuthFrame from '../components/AuthFrame.vue'
import UiButton from '../components/ui/UiButton.vue'
import { errorText } from '../format'
import { useText } from '../i18n'

const props = defineProps<{ error: unknown }>()
const { t, te, locale } = useText()
const text = computed(() => errorText(props.error, t, te, locale.value))

function retry() {
  window.location.reload()
}
</script>

<template>
  <AuthFrame
    :title="t('problem.title')"
    icon="error"
  >
    <p
      class="problem-text"
      role="alert"
    >
      {{ text }}
    </p>
    <UiButton
      variant="primary"
      icon="refresh"
      @click="retry"
    >
      {{ t('problem.retry') }}
    </UiButton>
  </AuthFrame>
</template>

<style scoped>
.problem-text {
  margin: 0;
  text-align: center;
}
</style>
