<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { update } from '../update'
import AppIcon from './AppIcon.vue'

const { t } = useI18n()
const shown = ref(false)

onMounted(() => {
  shown.value = update.justUpdated
  if (shown.value) {
    setTimeout(() => (shown.value = false), 15000)
  }
})
</script>

<template>
  <div
    class="toast-region"
    role="status"
    aria-live="polite"
  >
    <p
      v-if="shown"
      class="toast"
    >
      <AppIcon name="info" />
      <span>{{ t('update.done') }}</span>
      <button
        type="button"
        class="icon-button"
        :aria-label="t('common.close')"
        @click="shown = false"
      >
        <AppIcon name="close" />
      </button>
    </p>
  </div>
</template>
