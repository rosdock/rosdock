<script setup lang="ts">
// Chip (D-106): the name of a network in its colour, as in the graph and the IP plan. The
// colour and the text colour come from the server, which picks a text colour with enough
// contrast (D-97). "planned" is a network that does not exist yet: dashed, without a fill.
// As a button (`button`) it is as big as a target must be and selects what it names. A word
// such as a tag (`word`) stands in the font of the text; names stay in the monospace font.
withDefaults(
  defineProps<{
    label: string
    color?: string
    textColor?: string
    planned?: boolean
    button?: boolean
    word?: boolean
  }>(),
  { color: undefined, textColor: undefined },
)
</script>

<template>
  <component
    :is="button ? 'button' : 'span'"
    :type="button ? 'button' : undefined"
    :class="['ui-chip', { 'ui-chip-planned': planned, 'ui-chip-button': button, 'ui-chip-word': word }]"
    :style="planned ? { borderColor: color } : { background: color, color: textColor }"
  >
    {{ label }}
  </component>
</template>

<style scoped>
.ui-chip {
  display: inline-flex;
  align-items: center;
  max-width: 100%;
  min-height: 1.5rem;
  margin: 0;
  padding: 0 var(--space-2);
  border: 2px solid transparent;
  border-radius: var(--radius-full);
  background: var(--color-grey-tint);
  color: var(--color-text);
  font-family: var(--font-mono);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  overflow-wrap: anywhere;
}

.ui-chip-word {
  font-family: inherit;
  font-weight: var(--weight-medium);
}

.ui-chip-planned {
  border-style: dashed;
  border-color: var(--color-line-control);
  background: var(--color-surface);
  color: var(--color-text);
}

.ui-chip-button {
  min-width: var(--control-min);
  min-height: var(--control-min);
  cursor: pointer;
}

.ui-chip-button:hover {
  filter: brightness(0.95);
}
</style>
