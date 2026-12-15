<script setup lang="ts">
// A time for people (prompt 8.1): in the chosen zone (browser, server or host), with the name
// of the zone beside it when it is not the browser's, and UTC in a tooltip on hover and on
// focus, so that a tap reaches it too (prompt 9). `stacked` puts the date above the clock time,
// for narrow columns of a table (issue #60).
import { computed, useId } from 'vue'
import { formatTime, formatTimeParts, formatUTC } from '../format'
import { useText } from '../i18n'
import { injectHostZone, resolveZone, serverZone, zoneMode, type HostZone } from '../timezone'

const props = defineProps<{
  iso?: string
  /** The zone of the host the time belongs to; else the one the page provides. */
  host?: HostZone
  /** Date and clock time on two lines. */
  stacked?: boolean
}>()
const { t, locale } = useText()
const id = useId()
const pageHost = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, props.host ?? pageHost?.value))
const local = computed(() => (props.iso ? formatTime(props.iso, locale.value, zone.value.timeZone) : ''))
const parts = computed(() => (props.iso ? formatTimeParts(props.iso, locale.value, zone.value.timeZone) : ['', '']))
const utc = computed(() => (props.iso ? t('audit.utc', { time: formatUTC(props.iso, locale.value) }) : ''))
</script>

<template>
  <span
    v-if="iso"
    class="when"
    tabindex="0"
    :aria-describedby="`${id}-utc`"
  >
    <time
      v-if="stacked"
      :datetime="iso"
    >{{ parts[0] }}<br>{{ parts[1] }}</time><time
      v-else
      :datetime="iso"
    >{{ local }}</time><span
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
    class="quiet"
  >–</span>
</template>

<style scoped>
/* The UTC time as tooltip, shown on hover and on focus, so the keyboard and a tap reach it as
   well (prompt 9: nothing by hover only). */
.when {
  position: relative;
  display: inline-block;
  text-decoration: underline dotted var(--color-text-muted);
  text-underline-offset: 0.2em;
  cursor: help;
}

.utc {
  position: absolute;
  z-index: 10;
  top: calc(100% + var(--space-1));
  left: 0;
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-sm);
  background: var(--color-text);
  color: var(--color-surface);
  font-size: var(--text-sm);
  white-space: nowrap;

  /* Not only invisible: a hidden tooltip near the right edge would still widen the page. */
  display: none;
}

.when:hover .utc,
.when:focus .utc {
  display: block;
}

/* The zone beside a time that is not in the browser's zone (prompt 8.1). */
.zone {
  color: var(--color-text-muted);
  font-size: 0.875em;
}
</style>
