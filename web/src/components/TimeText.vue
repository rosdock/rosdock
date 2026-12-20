<script setup lang="ts">
// A time for people (prompt 8.1), the same everywhere. Less than `relative` hours away it says
// how long ago, or in how long, such as "3 minutes ago"; further away the date and the clock
// time in the chosen zone (browser, server or host), with the name of the zone when it is not
// the browser's. A small clock in front shows that there is more: the exact time and UTC in a
// hint on hover and on focus, so a tap and the keyboard reach it too (prompt 9). Inside a
// sentence the clock would only get in the way (`icon` false), and a sentence such as "since"
// needs the date (`relative` false). `stacked` puts the date above the clock time, for narrow
// columns; a relative time there is short ("3 min ago"). The hint is placed against the window,
// so a table that clips does not hide it.
import { computed } from 'vue'
import { formatRelative, formatTime, formatTimeParts, formatUTC } from '../format'
import { useText } from '../i18n'
import { useNow } from '../now'
import AppIcon from './AppIcon.vue'
import UiTip from './ui/UiTip.vue'
import { injectHostZone, resolveZone, serverZone, zoneMode, type HostZone } from '../timezone'

const props = withDefaults(
  defineProps<{
    iso?: string
    /** The zone of the host the time belongs to; else the one the page provides. */
    host?: HostZone
    /** Date and clock time on two lines. */
    stacked?: boolean
    /** Up to how many hours away the time shows as "3 hours ago"; false: always the date. */
    relative?: number | false
    /** The clock in front; off inside a sentence. */
    icon?: boolean
  }>(),
  { iso: undefined, host: undefined, relative: 24, icon: true },
)
const { t, locale } = useText()
const now = useNow()
const pageHost = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, props.host ?? pageHost?.value))
const local = computed(() => (props.iso ? formatTime(props.iso, locale.value, zone.value.timeZone) : ''))
const parts = computed(() => (props.iso ? formatTimeParts(props.iso, locale.value, zone.value.timeZone) : ['', '']))
const utc = computed(() => (props.iso ? t('audit.utc', { time: formatUTC(props.iso, locale.value) }) : ''))
const ago = computed(() =>
  props.iso && props.relative !== false ? formatRelative(props.iso, now.value, locale.value, props.relative, t('time.now'), props.stacked) : undefined,
)
/** The hint: the exact time with its zone when the page shows "ago", and always UTC. */
const tip = computed(() => (ago.value ? `${local.value}${zone.value.label ? ` ${zone.value.label}` : ''} · ${utc.value}` : utc.value))
</script>

<template>
  <UiTip
    v-if="iso"
    class="when-tip"
    :text="tip"
  >
    <span :class="['when', { 'when-icon': icon }]"><AppIcon
      v-if="icon"
      name="clock"
    /><time
      v-if="ago"
      :datetime="iso"
    >{{ ago }}</time><time
      v-else-if="stacked"
      :datetime="iso"
    >{{ parts[0] }}<br>{{ parts[1] }}</time><time
      v-else
      :datetime="iso"
    >{{ local }}</time><span
      v-if="zone.label && !ago"
      class="zone"
    > {{ zone.label }}</span></span>
  </UiTip>
  <span
    v-else
    class="quiet"
  >–</span>
</template>

<style scoped>
.when {
  display: inline-block;
}

/* The clock beside the first line, in the grey of quiet text: it only says there is more. */
.when-icon {
  display: inline-flex;
  align-items: flex-start;
  gap: 0.3em;
}

/* The box of the icon is exactly one line high (1lh) and the square symbol sits in its middle,
 * so it lines up with the first line whatever the font size and line height of the place:
 * a fixed margin only fitted one line height and slipped elsewhere (#170). */
.when-icon :deep(.icon) {
  flex: none;
  box-sizing: content-box;
  width: 0.9em;
  height: 0.9em;
  padding-block: calc((1lh - 0.9em) / 2);
  color: var(--color-text-muted);
  stroke-width: 2.2;
}

/* The zone beside a time that is not in the browser's zone (prompt 8.1). */
.zone {
  color: var(--color-text-muted);
  font-size: 0.875em;
}
</style>
