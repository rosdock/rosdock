<script setup lang="ts">
// Button with only a symbol (D-142), for actions beside a row or in the head of a stack. Its
// text is its name for screen readers and shows as a hint on hover and on focus, so the
// keyboard and a tap reach it too (prompt 9: nothing by hover only).
import type { RouteLocationRaw } from 'vue-router'
import type { IconName } from '../AppIcon.vue'
import UiButton from './UiButton.vue'
import UiTip from './UiTip.vue'

withDefaults(
  defineProps<{
  icon: IconName
  label: string
  disabled?: boolean
  /** Running: disabled and announced as busy. */
  busy?: boolean
  /** A switch such as "full screen": announced as pressed while it is on. */
  pressed?: boolean
  /** md beside fields of the same height, as in a toolbar. */
  size?: 'md' | 'sm'
  /** A link that looks like the button, such as the gear to the settings of a host. */
  to?: RouteLocationRaw
}>(),
  // Not false: a button that is no switch must not be announced as "not pressed".
  { pressed: undefined, size: 'sm', to: undefined },
)

defineEmits<{ click: [] }>()
</script>

<template>
  <UiTip
    :text="label"
    :focusable="false"
    align="end"
  >
    <UiButton
      :size="size"
      :icon="icon"
      :to="to"
      :aria-pressed="pressed"
      :label="label"
      no-title
      :disabled="disabled"
      :busy="busy"
      @click="$emit('click')"
    />
  </UiTip>
</template>
