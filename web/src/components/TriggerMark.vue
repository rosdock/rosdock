<script setup lang="ts">
// Who or what started an action (D-143), the same on the pages "Audit log" and "Updates": by
// hand, through the API with a token, or by rosdock itself. Always as a word with a symbol;
// the slot says more, such as the name or the reason.
import type { Trigger } from '../format'
import { useText } from '../i18n'
import type { IconName } from './AppIcon.vue'
import UiBadge from './ui/UiBadge.vue'

defineProps<{ trigger: Trigger }>()
const { t } = useText()

const icons: Record<Trigger, IconName> = { person: 'user', api: 'key', auto: 'clock' }
</script>

<template>
  <span class="trigger">
    <UiBadge
      variant="plain"
      tone="quiet"
      :icon="icons[trigger]"
      :label="t(`audit.triggers.${trigger}`)"
    />
    <span
      v-if="$slots.default"
      class="quiet"
    ><slot /></span>
  </span>
</template>

<style scoped>
.trigger {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0 var(--space-2);
}
</style>
