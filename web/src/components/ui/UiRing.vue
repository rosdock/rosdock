<script setup lang="ts">
// Small ring (issue #60): how a whole splits into a few parts, read at a glance, with the
// whole as a number in the middle; for the containers of a host in a table. The parts are
// states, so they take the colours of the states (D-106); "quiet" is the grey of a track, for
// what is not running. Colour is never alone: the ring stands in a UiTip or beside a text
// that names every part with its number, and the drawing is hidden from screen readers.
// Between two parts lies a gap of the surface; a part that is not zero stays visible however
// small it is.
import { computed } from 'vue'

export type RingTone = 'ok' | 'warn' | 'error' | 'info' | 'quiet'

export interface RingPart {
  key: string
  value: number
  tone: RingTone
}

const props = defineProps<{
  parts: RingPart[]
  /** The text in the middle, usually the whole as a number. */
  center: string
}>()

/** The circumference in units of the drawing: a radius of 100/2π makes it 100. */
const R = 100 / (2 * Math.PI)
/** The gap between two parts and the least length of a part, in the same units. */
const GAP = 3
const MIN = 5

interface Arc {
  key: string
  tone: RingTone
  length: number
  offset: number
}

const arcs = computed<Arc[]>(() => {
  const parts = props.parts.filter((p) => p.value > 0)
  const total = parts.reduce((s, p) => s + p.value, 0)
  if (total === 0) {
    return []
  }
  if (parts.length === 1) {
    const [p] = parts
    return p ? [{ key: p.key, tone: p.tone, length: 100, offset: 0 }] : []
  }
  // Each part its share of what is left after the gaps, but at least min: a part that would be
  // shorter gets min, and the others share the rest by their values, until none is too short.
  // min is never more than an equal share, so the parts always fill the room.
  const room = Math.max(0, 100 - GAP * parts.length)
  const min = Math.min(MIN, room / parts.length)
  const raised = new Set<number>()
  let lengths: number[] = []
  for (;;) {
    const rest = room - raised.size * min
    const values = parts.reduce((s, p, i) => (raised.has(i) ? s : s + p.value), 0)
    lengths = parts.map((p, i) => (raised.has(i) ? min : (p.value / values) * rest))
    const short = lengths.flatMap((l, i) => (!raised.has(i) && l < min ? [i] : []))
    if (!short.length) {
      break
    }
    short.forEach((i) => raised.add(i))
  }
  let start = 0
  return parts.map((p, i) => {
    const length = lengths[i] ?? 0
    const arc = { key: p.key, tone: p.tone, length, offset: start }
    start += length + GAP
    return arc
  })
})
</script>

<template>
  <span
    class="ui-ring"
    aria-hidden="true"
  >
    <svg
      class="ui-ring-svg"
      viewBox="0 0 40 40"
      focusable="false"
    >
      <circle
        v-if="!arcs.length"
        class="ui-ring-arc ui-ring-quiet"
        cx="20"
        cy="20"
        :r="R"
      />
      <circle
        v-for="a in arcs"
        :key="a.key"
        :class="['ui-ring-arc', `ui-ring-${a.tone}`]"
        cx="20"
        cy="20"
        :r="R"
        :stroke-dasharray="`${a.length} ${100 - a.length}`"
        :stroke-dashoffset="25 - a.offset"
      />
    </svg>
    <span :class="['ui-ring-center', { 'ui-ring-center-long': center.length > 2 }]">{{ center }}</span>
  </span>
</template>

<style scoped>
.ui-ring {
  position: relative;
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
}

.ui-ring-svg {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}

/* Starts at the top and runs clockwise: an offset of 25 moves the start from the right to the
   top. */
.ui-ring-arc {
  fill: none;
  stroke-width: 4.5;
}

.ui-ring-ok {
  stroke: var(--color-green);
}

.ui-ring-warn {
  stroke: var(--color-amber);
}

.ui-ring-error {
  stroke: var(--color-red);
}

.ui-ring-info {
  stroke: var(--color-blue);
}

.ui-ring-quiet {
  stroke: var(--color-grey-track);
}

.ui-ring-center {
  position: relative;
  color: var(--color-text);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  font-variant-numeric: tabular-nums;
  line-height: 1;
}

.ui-ring-center-long {
  font-size: 0.625rem;
}
</style>
