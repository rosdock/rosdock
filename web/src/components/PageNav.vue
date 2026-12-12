<script setup lang="ts">
// Pages of a list that the server cuts (prompt 9): where we are and the way back and on.
import { computed } from 'vue'
import { formatNumber } from '../format'
import { useText } from '../i18n'

const props = defineProps<{ total: number; offset: number; limit: number }>()
const emit = defineEmits<{ go: [offset: number] }>()
const { t, locale } = useText()

const from = computed(() => (props.total === 0 ? 0 : props.offset + 1))
const to = computed(() => Math.min(props.offset + props.limit, props.total))
</script>

<template>
  <nav
    v-if="total > limit || offset > 0"
    class="pages"
    :aria-label="t('list.pages')"
  >
    <button
      type="button"
      class="secondary"
      :disabled="offset === 0"
      @click="emit('go', Math.max(0, offset - limit))"
    >
      {{ t('list.previous') }}
    </button>
    <span aria-live="polite">{{ t('list.range', { from: formatNumber(from, locale), to: formatNumber(to, locale), total: formatNumber(total, locale) }) }}</span>
    <button
      type="button"
      class="secondary"
      :disabled="offset + limit >= total"
      @click="emit('go', offset + limit)"
    >
      {{ t('list.next') }}
    </button>
  </nav>
  <p
    v-else
    class="hint"
  >
    {{ t('list.count', { count: total }) }}
  </p>
</template>
