<script setup lang="ts">
// Hint text: a short text that explains a symbol, a pill or a button without a
// word. It shows on hover and on focus, so the keyboard and a tap reach it too (prompt 9:
// nothing by hover only). Screen readers read the text in its place; the bubble itself is
// hidden from them. With `focusable` false the slot holds a control of its own, such as a
// button with the text as its name: the bubble then follows the control's focus and adds
// nothing for screen readers. The bubble is placed against the window, not the content, so
// that a table or a box that scrolls or clips does not cut it off; where there is no room
// below, it opens above.
import { onBeforeUnmount, ref } from 'vue'

const props = withDefaults(
  defineProps<{
    text: string
    /** The bubble starts at the left edge of the content, or ends at its right edge. */
    align?: 'start' | 'end'
    /** The content is no control: the hint itself takes the focus. */
    focusable?: boolean
  }>(),
  { align: 'start', focusable: true },
)

const root = ref<HTMLElement | null>(null)
const bubble = ref<HTMLElement | null>(null)
const pos = ref<{ top: string; left: string } | undefined>(undefined)
const GAP = 4
const EDGE = 8

function place() {
  const r = root.value?.getBoundingClientRect()
  const b = bubble.value
  if (!r || !b) {
    return
  }
  const w = b.offsetWidth
  const h = b.offsetHeight
  let top = r.bottom + GAP
  if (top + h > window.innerHeight - EDGE && r.top - GAP - h >= EDGE) {
    top = r.top - GAP - h
  }
  const start = props.align === 'end' ? r.right - w : r.left
  const left = Math.max(EDGE, Math.min(start, window.innerWidth - w - EDGE))
  pos.value = { top: `${top}px`, left: `${left}px` }
}

let shown = false
function show() {
  if (!shown) {
    shown = true
    window.addEventListener('scroll', place, { capture: true, passive: true })
    window.addEventListener('resize', place, { passive: true })
  }
  place()
  requestAnimationFrame(place)
}
function hide() {
  if (shown && !root.value?.matches(':hover, :focus-within')) {
    shown = false
    window.removeEventListener('scroll', place, { capture: true })
    window.removeEventListener('resize', place)
  }
}
onBeforeUnmount(() => {
  window.removeEventListener('scroll', place, { capture: true })
  window.removeEventListener('resize', place)
})
</script>

<template>
  <span
    ref="root"
    :class="['ui-tip', { 'ui-tip-focusable': focusable }]"
    :tabindex="focusable ? 0 : undefined"
    @mouseenter="show"
    @focusin="show"
    @mouseleave="hide"
    @focusout="hide"
  >
    <slot />
    <span
      v-if="focusable"
      class="visually-hidden"
    >{{ text }}</span>
    <span
      ref="bubble"
      :class="['ui-tip-bubble', `ui-tip-${align}`]"
      :style="pos"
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

/* Not only invisible: a hidden bubble near the right edge would still widen the page. Fixed:
   placed against the window by place(), above everything that clips. */
.ui-tip-bubble {
  position: fixed;
  z-index: 50;
  top: 0;
  left: 0;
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

.ui-tip:hover .ui-tip-bubble,
.ui-tip:focus-within .ui-tip-bubble {
  display: block;
}
</style>
