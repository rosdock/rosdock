<script setup lang="ts">
// The two actions of a stack or an image on the page "Updates" (D-142): its command, only
// with an update, and its check. Each keeps its place, so that the symbols of the rows stand
// below those of their stack, also where one is missing.
import CheckRefsButton from './CheckRefsButton.vue'
import UiIconButton from './ui/UiIconButton.vue'

defineProps<{
  /** Name of the button for the command; without it there is none. */
  run?: string
  /** The references to check; none: no button. */
  refs: string[]
  waiting?: boolean
  check: string
  /** When the references were checked last. */
  checked?: string
}>()

defineEmits<{ run: [] }>()
</script>

<template>
  <span class="row-actions">
    <UiIconButton
      v-if="run"
      class="row-actions-run"
      icon="terminal"
      :label="run"
      @click="$emit('run')"
    />
    <CheckRefsButton
      v-if="refs.length"
      class="row-actions-check"
      :refs="refs"
      :waiting="waiting"
      :label="check"
      :checked="checked"
    />
  </span>
</template>

<style scoped>
.row-actions {
  display: inline-grid;
  grid-template-columns: repeat(2, minmax(var(--control-height-sm), auto));
  gap: var(--space-2);
  place-items: start end;
}

.row-actions-run {
  grid-column: 1;
}

.row-actions-check {
  grid-column: 2;
}
</style>
