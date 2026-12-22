<script setup lang="ts">
// When a container ran (D-78) and when it was unhealthy (D-174): a time bar over the kept
// window, with a legend, and the starts, stops and changes of health as a list, so that
// colour is never the only information (prompt 9). The times
// the host was not reachable are hatched. A box of the container page (D-106).
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { debounce } from '../agents'
import { on } from '../events'
import { errorText } from '../format'
import { getHistory, segments, type History } from '../history'
import { useText } from '../i18n'
import TimeText from './TimeText.vue'
import UiBox from './ui/UiBox.vue'
import UiButton from './ui/UiButton.vue'
import UiLegend, { type LegendItem } from './ui/UiLegend.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTable, { type Column } from './ui/UiTable.vue'

const props = defineProps<{ host: string; container: string; running: boolean }>()
const { t, te, locale } = useText()
const id = useId()
const hist = ref<History | null>(null)
const error = ref<unknown>(null)
const showAll = ref(false)

async function load() {
  try {
    hist.value = await getHistory(props.host, props.container)
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load(), 1000)
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === props.host) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(() => [props.host, props.container], () => void load())

const days = computed(() => (hist.value ? Math.round((Date.parse(hist.value.to) - Date.parse(hist.value.from)) / 86_400_000) : 0))
const bars = computed(() => {
  const h = hist.value
  if (!h) {
    return []
  }
  const from = Date.parse(h.from)
  const span = Date.parse(h.to) - from
  return segments(h, props.running).map((s) => ({
    kind: s.kind,
    x: ((s.from - from) / span) * 1000,
    width: Math.max(((s.to - s.from) / span) * 1000, 0.5),
  }))
})
// Newest first; long lists are cut until asked for.
const entries = computed(() => [...(hist.value?.entries ?? [])].reverse())
const shown = computed(() => (showAll.value ? entries.value : entries.value.slice(0, 20)))
const legend = computed<LegendItem[]>(() => [
  { key: 'running', label: t('history.running') },
  { key: 'unhealthy', label: t('history.unhealthy') },
  { key: 'stopped', label: t('history.stopped') },
  { key: 'unknown', label: t('history.unknown') },
])
const columns = computed<Column[]>(() => [
  { key: 'time', label: t('history.time') },
  { key: 'event', label: t('history.event') },
])
</script>

<template>
  <UiBox
    class="history"
    :title="t('history.title')"
  >
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="hist">
      <p class="history-note">
        {{ t('history.window', { days }) }}
        <template v-if="hist.truncated">
          {{ t('history.truncated') }}
        </template>
      </p>
      <div>
        <svg
          class="timeline"
          viewBox="0 0 1000 10"
          preserveAspectRatio="none"
          aria-hidden="true"
          focusable="false"
        >
          <defs>
            <pattern
              :id="`${id}-hatch`"
              width="4"
              height="4"
              patternUnits="userSpaceOnUse"
              patternTransform="rotate(45)"
            >
              <rect
                width="2"
                height="4"
                class="hatch"
              />
            </pattern>
          </defs>
          <rect
            v-for="(b, i) in bars"
            :key="i"
            :x="b.x"
            y="0"
            :width="b.width"
            height="10"
            :class="`seg seg-${b.kind}`"
            :fill="b.kind === 'unknown' ? `url(#${id}-hatch)` : undefined"
          />
        </svg>
        <div class="timeline-ends">
          <TimeText
            :iso="hist.from"
            :relative="false"
            :icon="false"
          />
          <TimeText
            :iso="hist.to"
            :relative="false"
            :icon="false"
          />
        </div>
      </div>
      <UiLegend :items="legend">
        <template #swatch="{ item }">
          <span :class="['swatch', `seg-${item.key}`]" />
        </template>
      </UiLegend>

      <p
        v-if="entries.length === 0"
        class="history-note"
      >
        {{ running ? t('history.noneRunning', { days }) : t('history.noneStopped', { days }) }}
      </p>
      <UiTable
        v-else
        :columns="columns"
        :rows="shown"
        :row-key="(e) => `${e.time}-${e.kind}`"
        :caption="t('history.title')"
      >
        <template #cell-time="{ row }">
          <TimeText :iso="row.time" />
        </template>
        <template #cell-event="{ row }">
          {{ t(`history.kinds.${row.kind}`) }}
          <span
            v-if="row.exit_code !== undefined"
            class="quiet"
          > · {{ t('containers.exitCode', { code: row.exit_code }) }}</span>
        </template>
      </UiTable>
      <div v-if="!showAll && entries.length > shown.length">
        <UiButton
          size="sm"
          @click="showAll = true"
        >
          {{ t('history.showAll', { count: entries.length }) }}
        </UiButton>
      </div>
      <ul
        v-if="hist.unknown.length"
        class="history-gaps"
      >
        <li
          v-for="g in hist.unknown"
          :key="g.from"
        >
          {{ t('history.gap') }} <TimeText
            :iso="g.from"
            :relative="false"
            :icon="false"
          /> – <TimeText
            v-if="g.to"
            :iso="g.to"
            :relative="false"
            :icon="false"
          /><span v-else>{{ t('history.stillUnknown') }}</span>
        </li>
      </ul>
    </template>
  </UiBox>
</template>

<style scoped>
.history-note {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

/* The colours have 3:1 against the page (WCAG 1.4.11). */
.timeline {
  display: block;
  width: 100%;
  height: 1.5rem;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-sm);
  background: var(--color-surface);
}

.timeline .seg-running,
.swatch.seg-running {
  fill: var(--color-green);
  background: var(--color-green);
}

.timeline .seg-unhealthy,
.swatch.seg-unhealthy {
  fill: var(--color-red);
  background: var(--color-red);
}

.timeline .seg-stopped,
.swatch.seg-stopped {
  fill: var(--color-grey);
  background: var(--color-grey);
}

.timeline .hatch {
  fill: var(--color-amber-text);
}

.swatch.seg-unknown {
  background: repeating-linear-gradient(45deg, var(--color-amber-text) 0 2px, var(--color-surface) 2px 4px);
}

.timeline-ends {
  display: flex;
  justify-content: space-between;
  gap: var(--space-4);
  margin-top: var(--space-1);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.swatch {
  display: inline-block;
  width: 1rem;
  height: 1rem;
  border-radius: 2px;
}

.history-gaps {
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: var(--text-sm);
}
</style>
