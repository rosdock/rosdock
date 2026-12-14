<script setup lang="ts">
// Legend (D-106): what the colours and patterns of a picture mean, a sample and a word per
// entry, side by side. The page draws the sample in the slot "swatch", with the same classes
// as the picture, so that both stay alike.
import { useI18n } from 'vue-i18n'

export interface LegendItem {
  key: string
  label: string
}

defineProps<{ items: LegendItem[] }>()
defineSlots<{ swatch(props: { item: LegendItem }): unknown }>()
const { t } = useI18n()
</script>

<template>
  <ul
    class="ui-legend"
    :aria-label="t('ui.legend')"
  >
    <li
      v-for="item in items"
      :key="item.key"
      class="ui-legend-item"
    >
      <span
        class="ui-legend-swatch"
        aria-hidden="true"
      ><slot
        name="swatch"
        :item="item"
      /></span>
      {{ item.label }}
    </li>
  </ul>
</template>

<style scoped>
.ui-legend {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-5);
  margin: 0;
  padding: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
  list-style: none;
}

.ui-legend-item {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
}

.ui-legend-swatch {
  display: inline-flex;
}
</style>
