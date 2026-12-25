<script setup lang="ts">
// What the containers of a host use, in one cell of the host list (D-174, step 5b): the line
// of the last 24 hours in quarter hours, on a scale of 0 to 100 %, filled below the line and as
// tall as the row allows, and the share now beside it. The hint says in words what the share is of. A host without a value in these 24 hours
// shows a dash, and so does a share the host cannot tell, as it does not report its CPUs or
// its memory, or a share that is no longer now (stale: no value for three intervals of
// measuring); the hint then says which and since when.
import { computed } from 'vue'
import { formatMoment, formatValue } from '../charts'
import { useText } from '../i18n'
import { resolveZone, serverZone, zoneMode, type HostZone } from '../timezone'
import UiSparkline from './ui/UiSparkline.vue'
import UiTip from './ui/UiTip.vue'

const props = defineProps<{
  /** The share now, in percent; null when the host does not tell its CPUs or memory. */
  now?: number | null
  /** The means of the quarter hours, oldest first. */
  day?: (number | null)[]
  kind: 'cpu' | 'memory'
  /** The newest value is too old to be now; `at` is its time in Unix seconds. */
  stale?: boolean
  at?: number
  /** The zone of the host, for the time of the newest value. */
  zone?: HostZone
}>()

const { t, locale } = useText()
const known = computed(() => props.now !== null && props.now !== undefined)
const value = computed(() => (known.value ? formatValue(props.now, 'percent', locale.value, t) : '–'))
const tip = computed(() => {
  if (known.value) {
    return t(`hosts.usage.${props.kind}Tip`, { value: value.value })
  }
  if (props.stale && props.at !== undefined) {
    // As TimeText: the zone is named when it is not that of the browser.
    const zone = resolveZone(zoneMode.value, serverZone.value, props.zone)
    const time = formatMoment(props.at, locale.value, zone.timeZone)
    return t('hosts.usage.stale', { time: zone.label ? `${time} ${zone.label}` : time })
  }
  return t(`hosts.usage.${props.kind}Unknown`)
})
</script>

<template>
  <UiTip
    v-if="day"
    :text="tip"
  >
    <span class="host-usage">
      <UiSparkline
        :values="day"
        :max="100"
        :width="112"
        :height="36"
        area
        :label="t(`hosts.usage.${kind}Line`)"
      />
      <span class="host-usage-value">{{ value }}</span>
    </span>
  </UiTip>
  <span v-else>–</span>
</template>

<style scoped>
.host-usage {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
}

/* The line is taller than a line of text: it reaches into the padding of the cell (8 px above
   and below), so that the row keeps the height of its text. */
.host-usage :deep(.ui-sparkline) {
  margin-block: -6px;
}

/* The numbers of the rows line up: 100 % is the widest. */
.host-usage-value {
  min-width: 4.5ch;
  font-variant-numeric: tabular-nums;
  text-align: end;
}
</style>
