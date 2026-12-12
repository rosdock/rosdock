<script setup lang="ts">
import { computed } from 'vue'
import AppIcon from '../components/AppIcon.vue'
import LanguageSelect from '../components/LanguageSelect.vue'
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
  <main class="login">
    <div class="card login-card">
      <h1>
        <AppIcon name="error" /> {{ t('problem.title') }}
      </h1>
      <p role="alert">
        {{ text }}
      </p>
      <button
        type="button"
        @click="retry"
      >
        {{ t('problem.retry') }}
      </button>
      <LanguageSelect />
    </div>
  </main>
</template>
