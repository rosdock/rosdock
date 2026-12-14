<script setup lang="ts">
// Pages of a list that the server cuts (prompt 9): where we are and the way back and on.
// "inset": at the bottom of a box without padding (the tabs of a host), with its own space.
import { computed } from 'vue'
import { formatNumber } from '../format'
import { useText } from '../i18n'
import AppIcon from './AppIcon.vue'
import UiButton from './ui/UiButton.vue'

const props = defineProps<{ total: number; offset: number; limit: number; inset?: boolean }>()
const emit = defineEmits<{ go: [offset: number] }>()
const { t, locale } = useText()

const from = computed(() => (props.total === 0 ? 0 : props.offset + 1))
const to = computed(() => Math.min(props.offset + props.limit, props.total))
</script>

<template>
  <nav
    v-if="total > limit || offset > 0"
    :class="['pages', { 'page-nav-inset': inset }]"
    :aria-label="t('list.pages')"
  >
    <UiButton
      size="sm"
      icon="chevronLeft"
      :disabled="offset === 0"
      @click="emit('go', Math.max(0, offset - limit))"
    >
      {{ t('list.previous') }}
    </UiButton>
    <span aria-live="polite">{{ t('list.range', { from: formatNumber(from, locale), to: formatNumber(to, locale), total: formatNumber(total, locale) }) }}</span>
    <UiButton
      size="sm"
      :disabled="offset + limit >= total"
      @click="emit('go', offset + limit)"
    >
      {{ t('list.next') }}
      <AppIcon name="chevronRight" />
    </UiButton>
  </nav>
  <p
    v-else
    :class="['pages-count', { 'page-nav-inset': inset }]"
  >
    {{ t('list.count', { count: total }) }}
  </p>
</template>

<style scoped>
.pages {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2) var(--space-3);
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.pages-count {
  margin: 0;
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.page-nav-inset {
  margin: 0;
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-line-soft);
}
</style>
