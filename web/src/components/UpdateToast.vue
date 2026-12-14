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
        class="toast-close"
        :aria-label="t('common.close')"
        @click="shown = false"
      >
        <AppIcon name="close" />
      </button>
    </p>
  </div>
</template>

<style scoped>
/* The message after an update: dark at the foot of the page, above the bar of phones. */
.toast-region {
  position: fixed;
  inset: auto var(--space-4) 5rem;
  z-index: 30;
  display: flex;
  justify-content: center;
  pointer-events: none;
}

.toast {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  margin: 0;
  padding: var(--space-2) var(--space-2) var(--space-2) var(--space-4);
  border-radius: var(--radius);
  background: var(--color-text);
  color: var(--color-page);
  box-shadow: var(--shadow-overlay);
  pointer-events: auto;
}

.toast-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: var(--control-height);
  min-height: var(--control-height);
  margin: 0;
  padding: 0;
  border: 1px solid transparent;
  border-radius: var(--radius);
  background: transparent;
  color: inherit;
  cursor: pointer;
}

.toast-close:hover {
  border-color: currentcolor;
}

@media (min-width: 640px) {
  .toast-region {
    inset: auto var(--space-6) var(--space-6) auto;
  }
}

@media (prefers-reduced-motion: no-preference) {
  .toast {
    animation: rise 0.2s ease-out;
  }

  @keyframes rise {
    from {
      transform: translateY(0.5rem);
      opacity: 0;
    }
  }
}
</style>
