<script setup lang="ts">
// Hint text (issue #60): a short text that explains a symbol, a pill or a button without a
// word. It shows on hover and on focus, so the keyboard and a tap reach it too (prompt 9:
// nothing by hover only). Screen readers read the text in its place; the bubble itself is
// hidden from them. With `focusable` false the slot holds a control of its own, such as a
// button with the text as its name: the bubble then follows the control's focus and adds
// nothing for screen readers.
withDefaults(
  defineProps<{
    text: string
    /** The bubble starts at the left edge of the content, or ends at its right edge. */
    align?: 'start' | 'end'
    /** The content is no control: the hint itself takes the focus. */
    focusable?: boolean
  }>(),
  { align: 'start', focusable: true },
)
</script>

<template>
  <span
    :class="['ui-tip', { 'ui-tip-focusable': focusable }]"
    :tabindex="focusable ? 0 : undefined"
  >
    <slot />
    <span
      v-if="focusable"
      class="visually-hidden"
    >{{ text }}</span>
    <span
      :class="['ui-tip-bubble', `ui-tip-${align}`]"
      aria-hidden="true"
    >{{ text }}</span>
  </span>
</template>

<style scoped>
.ui-tip {
  position: relative;
  display: inline-flex;
  align-items: center;
  vertical-align: middle;
}

.ui-tip-focusable {
  cursor: help;
}

/* Not only invisible: a hidden bubble near the right edge would still widen the page. */
.ui-tip-bubble {
  position: absolute;
  z-index: 10;
  top: calc(100% + var(--space-1));
  display: none;
  width: max-content;
  max-width: min(20rem, 80vw);
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-sm);
  background: var(--color-text);
  color: var(--color-surface);
  font-size: var(--text-sm);
  font-weight: var(--weight-normal);
  line-height: 1.4;
  text-align: start;
  white-space: normal;
}

.ui-tip-start {
  left: 0;
}

.ui-tip-end {
  right: 0;
}

.ui-tip:hover .ui-tip-bubble,
.ui-tip:focus-within .ui-tip-bubble {
  display: block;
}
</style>
