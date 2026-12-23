<script setup lang="ts">
// The time range of the charts on a page (D-174, prompt 6.22): the last hour, 24 hours or 7
// days, or a free range within what the server keeps. It stands in one row above the charts
// and holds for all of them. The arrows move the range by its length, earlier or later; a
// range that reaches now follows the time. The free range is typed in the chosen time zone
// (8.1). On a phone a swipe across a chart does what the arrows do (UiTimeChart, `shift`).
import { computed, nextTick, ref } from 'vue'
import { PRESETS, bounds, custom, formatMoment, fromLocalInput, preset, shift, toLocalInput, type TimeRange } from '../../charts'
import { useText } from '../../i18n'
import { useNow } from '../../now'
import { injectHostZone, resolveZone, serverZone, zoneMode } from '../../timezone'
import UiButton from './UiButton.vue'
import UiIconButton from './UiIconButton.vue'
import UiTextField from './UiTextField.vue'

const range = defineModel<TimeRange>({ required: true })

const props = defineProps<{
  /** The oldest time the server still keeps, in Unix seconds. */
  oldest: number
}>()

const { t, locale } = useText()
const clock = useNow()
const now = computed(() => Math.floor(clock.value / 1000))
const hostZone = injectHostZone()
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, hostZone?.value))

const current = computed(() => preset(range.value))
const span = computed(() => bounds(range.value, now.value))
const atStart = computed(() => span.value.from <= props.oldest)
const atNow = computed(() => range.value.to === undefined)
const shown = computed(() => {
  const z = zone.value
  const label = z.label ? ` ${z.label}` : ''
  return t('ui.range.shown', { from: formatMoment(span.value.from, locale.value, z.timeZone), to: formatMoment(span.value.to, locale.value, z.timeZone) + label })
})

/**
 * What a screen reader hears: the new range after a choice, not every minute while the range
 * follows the time.
 */
const said = ref('')
const say = () => nextTick(() => (said.value = shown.value))

/** The free range being typed, open until it is shown or closed. */
const free = ref<{ from: string; to: string; error?: string }>()

function choose(key: string) {
  free.value = undefined
  const p = PRESETS.find((x) => x.key === key)
  if (p) {
    range.value = { span: p.span }
    void say()
  }
}

function openFree() {
  free.value = {
    from: toLocalInput(span.value.from, zone.value.timeZone),
    to: toLocalInput(span.value.to, zone.value.timeZone),
  }
}

function applyFree() {
  if (!free.value) {
    return
  }
  const a = fromLocalInput(free.value.from, zone.value.timeZone)
  const b = fromLocalInput(free.value.to, zone.value.timeZone)
  const r = a === undefined || b === undefined ? undefined : custom(a, b, now.value, props.oldest)
  if (!r) {
    free.value = { ...free.value, error: t('ui.range.invalid', { oldest: formatMoment(props.oldest, locale.value, zone.value.timeZone) }) }
    return
  }
  range.value = r
  free.value = undefined
  void say()
}

function move(dir: -1 | 1) {
  free.value = undefined
  range.value = shift(range.value, dir, now.value, props.oldest)
  void say()
}

defineExpose({ move })
</script>

<template>
  <div class="ui-range-picker">
    <div class="ui-range-picker-row">
      <div
        class="ui-range-picker-presets"
        role="group"
        :aria-label="t('ui.range.label')"
      >
        <UiButton
          v-for="p in PRESETS"
          :key="p.key"
          variant="quiet"
          size="sm"
          :aria-pressed="current === p.key"
          @click="choose(p.key)"
        >
          {{ t(`ui.range.presets.${p.key}`) }}
        </UiButton>
        <UiButton
          variant="quiet"
          size="sm"
          :aria-pressed="current === 'custom'"
          :aria-expanded="free !== undefined"
          @click="free ? (free = undefined) : openFree()"
        >
          {{ t('ui.range.presets.custom') }}
        </UiButton>
      </div>
      <div class="ui-range-picker-move">
        <UiIconButton
          icon="chevronLeft"
          :label="t('ui.range.earlier')"
          :disabled="atStart"
          @click="move(-1)"
        />
        <UiIconButton
          icon="chevronRight"
          :label="t('ui.range.later')"
          :disabled="atNow"
          @click="move(1)"
        />
      </div>
      <p class="ui-range-picker-shown">
        {{ shown }}
      </p>
      <p
        class="visually-hidden"
        aria-live="polite"
      >
        {{ said }}
      </p>
    </div>
    <form
      v-if="free"
      class="ui-range-picker-free"
      @submit.prevent="applyFree"
    >
      <UiTextField
        v-model="free.from"
        type="datetime-local"
        :label="t('ui.range.from')"
        width="14rem"
        :error="free.error"
      />
      <UiTextField
        v-model="free.to"
        type="datetime-local"
        :label="t('ui.range.to')"
        width="14rem"
      />
      <UiButton
        type="submit"
        size="sm"
      >
        {{ t('ui.range.apply') }}
      </UiButton>
    </form>
  </div>
</template>

<style scoped>
.ui-range-picker {
  display: grid;
  gap: var(--space-3);
}

.ui-range-picker-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-4);
  align-items: center;
}

.ui-range-picker-presets,
.ui-range-picker-move {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

/* The range that shows is marked, like a tab (as in MarkdownTools). */
.ui-range-picker-presets :deep([aria-pressed='true']) {
  box-shadow: inset 0 -2px 0 var(--color-navy);
}

.ui-range-picker-shown {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.ui-range-picker-free {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  align-items: flex-end;
}
</style>
