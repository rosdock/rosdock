<script setup lang="ts">
// A time for people (prompt 8.1): in the chosen zone (browser, server or host), with the name
// of the zone beside it when it is not the browser's, and UTC in a tooltip on hover and on
// focus, so that a tap reaches it too (prompt 9). The hint is placed against the window, so a
// table that clips does not hide it. `stacked` puts the date above the clock time, for
// narrow columns of a table.
import { computed } from 'vue'
import { formatTime, formatTimeParts, formatUTC } from '../format'
import { useText } from '../i18n'
import UiTip from './ui/UiTip.vue'
import { injectHostZone, resolveZone, serverZone, zoneMode, type HostZone } from '../timezone'

const props = defineProps<{
  iso?: string
  /** The zone of the host the time belongs to; else the one the page provides. */
  host?: HostZone
  /** Date and clock time on two lines. */
  stacked?: boolean
}>()
const { t, locale } = useText()
const pageHost = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, props.host ?? pageHost?.value))
const local = computed(() => (props.iso ? formatTime(props.iso, locale.value, zone.value.timeZone) : ''))
const parts = computed(() => (props.iso ? formatTimeParts(props.iso, locale.value, zone.value.timeZone) : ['', '']))
const utc = computed(() => (props.iso ? t('audit.utc', { time: formatUTC(props.iso, locale.value) }) : ''))
</script>

<template>
  <UiTip
    v-if="iso"
    class="when-tip"
    :text="utc"
  >
    <span class="when"><time
      v-if="stacked"
      :datetime="iso"
    >{{ parts[0] }}<br>{{ parts[1] }}</time><time
      v-else
      :datetime="iso"
    >{{ local }}</time><span
      v-if="zone.label"
      class="zone"
    > {{ zone.label }}</span></span>
  </UiTip>
  <span
    v-else
    class="quiet"
  >–</span>
</template>

<style scoped>
/* Underlined with dots: there is more to it, in the hint. */
.when {
  display: inline-block;
  text-decoration: underline dotted var(--color-text-muted);
  text-underline-offset: 0.2em;
}

/* The zone beside a time that is not in the browser's zone (prompt 8.1). */
.zone {
  color: var(--color-text-muted);
  font-size: 0.875em;
}
</style>
