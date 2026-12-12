<script setup lang="ts">
// A time for people (prompt 8.1): in the chosen zone (browser, server or host), with the name
// of the zone beside it when it is not the browser's, and UTC in a tooltip on hover and on
// focus, so that a tap reaches it too (prompt 9).
import { computed, useId } from 'vue'
import { formatTime, formatUTC } from '../format'
import { useText } from '../i18n'
import { injectHostZone, resolveZone, serverZone, zoneMode, type HostZone } from '../timezone'

const props = defineProps<{
  iso?: string
  /** The zone of the host the time belongs to; else the one the page provides. */
  host?: HostZone
}>()
const { t, locale } = useText()
const id = useId()
const pageHost = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, props.host ?? pageHost?.value))
const local = computed(() => (props.iso ? formatTime(props.iso, locale.value, zone.value.timeZone) : ''))
const utc = computed(() => (props.iso ? t('audit.utc', { time: formatUTC(props.iso, locale.value) }) : ''))
</script>

<template>
  <span
    v-if="iso"
    class="when"
    tabindex="0"
    :aria-describedby="`${id}-utc`"
  >
    <time :datetime="iso">{{ local }}</time><span
      v-if="zone.label"
      class="zone"
    > {{ zone.label }}</span>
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
