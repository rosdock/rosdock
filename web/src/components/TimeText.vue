<script setup lang="ts">
// A time for people (prompt 8.1): in the browser's time zone, with UTC in a tooltip on hover
// and on focus, so that a tap reaches it too (prompt 9).
import { computed, useId } from 'vue'
import { formatTime, formatUTC } from '../format'
import { useText } from '../i18n'

const props = defineProps<{ iso?: string }>()
const { t, locale } = useText()
const id = useId()
const local = computed(() => (props.iso ? formatTime(props.iso, locale.value) : ''))
const utc = computed(() => (props.iso ? t('audit.utc', { time: formatUTC(props.iso, locale.value) }) : ''))
</script>

<template>
  <span
    v-if="iso"
    class="when"
    tabindex="0"
    :aria-describedby="`${id}-utc`"
  >
    <time :datetime="iso">{{ local }}</time>
    <span
      :id="`${id}-utc`"
      class="utc"
      role="tooltip"
    >{{ utc }}</span>
  </span>
  <span
    v-else
    class="muted"
  >–</span>
</template>
