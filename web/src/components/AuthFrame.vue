<script setup lang="ts">
// Frame of the pages outside the shell (prompt 5.2): the sign-in and the page for a start that
// failed. One card in the middle of the page with the signet and a title, the choice of the
// language in the top right corner, where it is inside too (issue #60); the pages hold no data
// (D-11).
import signet from '../assets/signet.svg'
import AppIcon, { type IconName } from './AppIcon.vue'
import LanguageSelect from './LanguageSelect.vue'

defineProps<{
  title: string
  /** A symbol in place of the signet: a failed start shows "error". */
  icon?: IconName
}>()
</script>

<template>
  <main class="auth-frame">
    <div class="auth-frame-lang">
      <LanguageSelect />
    </div>
    <div class="auth-frame-card">
      <span
        v-if="icon"
        class="auth-frame-icon"
      ><AppIcon :name="icon" /></span>
      <img
        v-else
        :src="signet"
        alt=""
        width="96"
        height="96"
        class="auth-frame-signet"
      >
      <h1 class="auth-frame-title">
        {{ title }}
      </h1>
      <slot />
    </div>
  </main>
</template>

<style scoped>
.auth-frame {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-4);
  min-height: 100vh;
  min-height: 100dvh;
  padding: var(--space-4);
}

/* The corner stays free of the card: the card takes the middle of the room below it. */
.auth-frame-lang {
  align-self: flex-end;
}

.auth-frame-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  width: min(100%, 26rem);
  margin-block: auto;
  padding: var(--space-6);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.auth-frame-signet,
.auth-frame-icon {
  align-self: center;
}

.auth-frame-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 3rem;
  height: 3rem;
  border-radius: var(--radius-full);
  background: var(--color-red-tint);
  color: var(--color-red-text);
}

.auth-frame-icon :deep(.icon) {
  width: 1.5rem;
  height: 1.5rem;
}

.auth-frame-title {
  margin: 0;
  text-align: center;
}

@media (max-width: 639.98px) {
  .auth-frame-card {
    padding: var(--space-5) var(--space-4);
  }
}
</style>
