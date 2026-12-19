<script setup lang="ts">
// Button with only a symbol (D-142), for actions beside a row or in the head of a stack. Its
// text is its name for screen readers and shows as a hint on hover and on focus, so the
// keyboard and a tap reach it too (prompt 9: nothing by hover only).
import type { IconName } from '../AppIcon.vue'
import UiButton from './UiButton.vue'
import UiTip from './UiTip.vue'

defineProps<{
  icon: IconName
  label: string
  disabled?: boolean
  /** Running: disabled and announced as busy. */
  busy?: boolean
}>()

defineEmits<{ click: [] }>()
</script>

<template>
  <UiTip
    :text="label"
    :focusable="false"
    align="end"
  >
    <UiButton
      size="sm"
      :icon="icon"
      :label="label"
      no-title
      :disabled="disabled"
      :busy="busy"
      @click="$emit('click')"
    />
  </UiTip>
</template>
