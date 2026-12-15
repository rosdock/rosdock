<script setup lang="ts">
// The globe of a container in the graph and its legend (D-66, D-74): green for its own way to
// the internet, amber with an arrow for the way only through a proxy, grey and struck through
// for none. 16 × 16 SVG units, drawn into an <svg> of the page; the word stands beside it in the
// legend and in the title of the card (prompt 9: never colour alone).
defineProps<{ mode: 'direct' | 'proxy' | 'none' }>()
</script>

<template>
  <g :class="['graph-globe', `graph-globe-${mode}`]">
    <circle
      cx="8"
      cy="8"
      r="6.4"
      class="graph-globe-face"
    />
    <ellipse
      cx="8"
      cy="8"
      rx="2.7"
      ry="6.4"
      class="graph-globe-line"
    />
    <path
      d="M1.8 8h12.4M2.9 4.8h10.2M2.9 11.2h10.2"
      class="graph-globe-line"
    />
    <template v-if="mode === 'none'">
      <path
        d="M2.6 13.4 13.4 2.6"
        class="graph-globe-gap"
      />
      <path
        d="M2.6 13.4 13.4 2.6"
        class="graph-globe-strike"
      />
    </template>
    <template v-if="mode === 'proxy'">
      <circle
        cx="12.2"
        cy="12.2"
        r="3.9"
        class="graph-globe-badge"
      />
      <path
        d="M12.2 14.3V10.3M10.6 11.8l1.6-1.6 1.6 1.6"
        class="graph-globe-arrow"
      />
    </template>
  </g>
</template>

<style scoped>
.graph-globe-face {
  stroke-width: 1.3;
}

.graph-globe-line {
  fill: none;
  stroke-width: 1;
}

.graph-globe-direct {
  color: var(--color-green-text);
}

.graph-globe-proxy {
  color: var(--color-amber-text);
}

.graph-globe-none {
  color: var(--color-grey-text);
}

.graph-globe-face,
.graph-globe-line {
  stroke: currentColor;
}

.graph-globe-direct .graph-globe-face {
  fill: var(--color-green-tint);
}

.graph-globe-proxy .graph-globe-face {
  fill: var(--color-amber-tint);
}

.graph-globe-none .graph-globe-face {
  fill: var(--color-grey-tint);
}

.graph-globe-gap {
  stroke: var(--color-surface);
  stroke-width: 3.6;
  stroke-linecap: round;
}

.graph-globe-strike {
  stroke: var(--color-red-text);
  stroke-width: 1.8;
  stroke-linecap: round;
}

.graph-globe-badge {
  fill: currentColor;
  stroke: var(--color-surface);
  stroke-width: 1;
}

.graph-globe-arrow {
  fill: none;
  stroke: var(--color-surface);
  stroke-width: 1.2;
  stroke-linecap: round;
  stroke-linejoin: round;
}
</style>
