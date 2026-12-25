<script setup lang="ts">
// What watching after a deploy saw (D-187): the verdict, why it may be less than the whole
// picture, each service with its restarts, exit code and healthcheck, and the lines of the log
// that looked like an error or a warning, blacked out on the host. With service only that
// service, for the page of a container.
import { computed } from 'vue'
import UiBadge from './ui/UiBadge.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTable, { type Column } from './ui/UiTable.vue'
import { MAX_WATCH_LINES, watchLook, type WatchResult, type WatchService } from '../deploy'
import { useText } from '../i18n'

const props = withDefaults(defineProps<{ result: WatchResult, service?: string }>(), { service: '' })
const { t } = useText()

const mine = <T extends { service: string }>(list: T[] | undefined) => (list ?? []).filter((x) => !props.service || x.service === props.service)
const services = computed(() => mine(props.result.services))
const lines = computed(() => mine(props.result.lines))
/** The verdict for the one service: its problem or its lines; the whole result otherwise. */
const verdict = computed(() => {
  if (!props.service) {
    return props.result.result
  }
  const s = services.value[0]
  if (lines.value.some((l) => l.level === 'error') || ['restarted', 'exited', 'unhealthy', 'gone'].includes(s?.problem ?? '')) {
    return 'errors'
  }
  if (props.result.incomplete || lines.value.length || s?.problem === 'starting') {
    return 'warnings'
  }
  return 'clean'
})
const columns = computed<Column[]>(() => [
  { key: 'service', label: t('watch.service'), mono: true },
  { key: 'problem', label: t('watch.problem'), wrap: true },
  { key: 'restarts', label: t('watch.restarts'), align: 'end' },
  { key: 'exit_code', label: t('watch.exitCode'), align: 'end' },
  { key: 'health', label: t('watch.health') },
])
const rows = computed(() => services.value.map((s: WatchService) => ({
  service: s.service,
  problem: t(`watch.problems.${s.problem || 'none'}`),
  restarts: String(s.restarts ?? 0),
  exit_code: s.problem === 'exited' ? String(s.exit_code ?? '') : '–',
  health: t(`watch.healths.${s.health || 'none'}`),
  tone: s.problem && s.problem !== 'starting' ? 'error' as const : s.problem ? 'warn' as const : undefined,
})))
/** More lines matched than the result holds. */
const moreLines = computed(() => !props.service && (props.result.errors ?? 0) + (props.result.warnings ?? 0) > MAX_WATCH_LINES)
</script>

<template>
  <div class="watch">
    <p class="watch-head">
      <UiBadge
        :tone="watchLook[verdict].tone"
        :label="t(`watch.results.${verdict}`)"
      />
      <span>{{ t('watch.seconds', { seconds: result.seconds }) }}</span>
      <span v-if="!service && (result.errors || result.warnings)">
        {{ t('watch.counts', { errors: result.errors ?? 0, warnings: result.warnings ?? 0 }) }}
      </span>
    </p>
    <UiNotice
      v-if="result.cut"
      tone="info"
    >
      {{ t('watch.cut') }}
    </UiNotice>
    <UiNotice
      v-if="result.incomplete"
      tone="warn"
    >
      {{ t('watch.incomplete') }}
    </UiNotice>
    <UiTable
      v-if="services.length"
      :columns="columns"
      :rows="rows"
      :row-key="(r) => r.service"
      :row-tone="(r) => r.tone"
      :caption="t('watch.services')"
    />
    <template v-if="lines.length">
      <h3 class="watch-lines-title">
        {{ t('watch.lines') }}
      </h3>
      <p class="quiet watch-lines-note">
        {{ moreLines ? t('watch.linesSome', { count: MAX_WATCH_LINES }) : t('watch.linesNote') }}
      </p>
      <ul class="watch-lines">
        <li
          v-for="(l, i) in lines"
          :key="i"
        >
          <UiBadge
            :tone="l.level === 'error' ? 'error' : 'warn'"
            :label="t(`watch.levels.${l.level}`)"
          />
          <code v-if="!service">{{ l.service }}</code>
          <span
            v-if="l.at"
            class="quiet"
          >{{ l.at }}</span>
          <pre class="watch-line">{{ l.text }}</pre>
        </li>
      </ul>
    </template>
  </div>
</template>

<style scoped>
.watch {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.watch-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
}

.watch-lines-title {
  margin: 0;
  font-size: var(--text-md);
}

.watch-lines-note {
  margin: 0;
}

.watch-lines {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.watch-lines li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.watch-line {
  flex-basis: 100%;
  margin: 0;
  padding: var(--space-2);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
  background: var(--color-surface-sunken);
  font-family: var(--font-mono);
  font-size: var(--text-mono);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
