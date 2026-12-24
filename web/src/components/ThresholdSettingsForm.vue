<script setup lang="ts">
// The thresholds of the metrics of one level (D-174, step 6b): how long a value must stay
// above, and for each threshold whether the level takes it from above, sets limits of its own
// or turns it off. Each save is a commit and an audit entry.
import { computed, reactive, watch } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import type { SettingsLevel } from '../routes'
import {
  type Fault,
  faultsOf,
  formOf,
  hasFaults,
  inheritedLimit,
  inheritedMinutes,
  isPercent,
  type From,
  type LimitSettings,
  MAX_MINUTES,
  ownOf,
  putThresholds,
  settingsOf,
  type ThresholdForm,
  type ThresholdLevels,
  type ThresholdName,
} from '../thresholds'
import UiButton from './ui/UiButton.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{
  level: SettingsLevel
  /** The site or the host; empty for all hosts. */
  name?: string
  levels: ThresholdLevels
}>()
const emit = defineEmits<{ saved: [] }>()

const { t, te, locale } = useText()

const own = computed(() => ownOf(props.levels, props.level))
const form = reactive<ThresholdForm>(formOf(own.value))
// The page loads its data again on events (a host, a finding); the form starts anew only when
// the settings of its level changed, so that what someone is typing is not lost.
let loaded = JSON.stringify(own.value)
watch(own, (m) => {
  const now = JSON.stringify(m)
  if (now !== loaded) {
    loaded = now
    Object.assign(form, formOf(m))
  }
})
const state = reactive<{ busy: boolean; error: unknown; saved: boolean; tried: boolean }>({ busy: false, error: null, saved: false, tried: false })

const faults = computed(() => faultsOf(form))
// A fault shows once a field holds text or after a try to save, not while a field is new.
const shown = (f: Fault | undefined, text: string) => (f && (state.tried || text.trim() !== '') ? t(`thresholdSettings.faults.${f}`) : undefined)

/** Examples in the fields; the same in every language. */
const example = (name: ThresholdName) => (isPercent(name) ? '85' : name === 'docker_disk_bytes' ? '200GB' : '20GB')

function fromText(from: From, value: string): string {
  switch (from) {
    case 'site':
      return t('thresholdSettings.inheritSite', { site: props.levels.site ?? '', value })
    case 'global':
      return t('thresholdSettings.inheritGlobal', { value })
    default:
      return t('thresholdSettings.inheritDefault', { value })
  }
}

const minutesAbove = computed(() => inheritedMinutes(props.levels, props.level))
const minutesOptions = computed<Option[]>(() => [
  { value: 'inherit', label: fromText(minutesAbove.value.from, t('thresholdSettings.minutesValue', { minutes: minutesAbove.value.value })) },
  { value: 'own', label: t('thresholdSettings.minutesOwn') },
])
const minutesMode = computed({
  get: () => form.minutesMode,
  set: (v: string) => {
    form.minutesMode = v === 'own' ? 'own' : 'inherit'
    if (form.minutesMode === 'own' && form.minutes.trim() === '') {
      form.minutes = String(minutesAbove.value.value)
    }
  },
})

/** limitText says what a threshold holds, with the unit of a share. */
function limitText(name: ThresholdName, l: LimitSettings | null): string {
  if (!l) {
    return t('thresholdSettings.none')
  }
  const u = (v: string) => (isPercent(name) ? `${v} %` : v)
  if (l.warning && l.error) {
    return t('thresholdSettings.both', { warning: u(l.warning), error: u(l.error) })
  }
  return l.warning ? t('thresholdSettings.warningOnly', { warning: u(l.warning) }) : t('thresholdSettings.errorOnly', { error: u(l.error) })
}

function modeOptions(name: ThresholdName): Option[] {
  const up = inheritedLimit(props.levels, props.level, name)
  return [
    { value: 'inherit', label: fromText(up.from, limitText(name, up.value)) },
    { value: 'own', label: t('thresholdSettings.own') },
    { value: 'off', label: t('thresholdSettings.off') },
  ]
}

const scopeHint = computed(() => t(`thresholdSettings.scope.${props.level}`))

async function save() {
  state.tried = true
  if (hasFaults(faults.value)) {
    return
  }
  Object.assign(state, { busy: true, saved: false, error: null })
  try {
    await putThresholds(props.level, props.name ?? '', settingsOf(form))
    state.saved = true
    state.tried = false
    emit('saved')
  } catch (e) {
    state.error = e
  } finally {
    state.busy = false
  }
}
</script>

<template>
  <form
    class="ts-form"
    novalidate
    @submit.prevent="save"
  >
    <p class="ts-hint">
      {{ scopeHint }}
    </p>
    <fieldset class="ts-item">
      <legend>{{ t('thresholdSettings.minutes') }}</legend>
      <p class="ts-hint">
        {{ t('thresholdSettings.minutesHint') }}
      </p>
      <div class="ts-grid">
        <UiSelectField
          v-model="minutesMode"
          :label="t('thresholdSettings.minutesMode')"
          :options="minutesOptions"
        />
        <UiTextField
          v-if="form.minutesMode === 'own'"
          v-model="form.minutes"
          :label="t('thresholdSettings.minutesField')"
          :hint="t('thresholdSettings.minutesFieldHint', { max: MAX_MINUTES })"
          :error="shown(faults.minutes, form.minutes)"
          inputmode="numeric"
          width="8rem"
        />
      </div>
    </fieldset>
    <fieldset
      v-for="r in form.rows"
      :key="r.name"
      class="ts-item"
      :data-threshold="r.name"
    >
      <legend>{{ t(`thresholdSettings.names.${r.name}`) }}</legend>
      <p class="ts-hint">
        {{ t(`thresholdSettings.hints.${r.name}`) }}
      </p>
      <div class="ts-grid">
        <UiSelectField
          v-model="r.mode"
          :label="t('thresholdSettings.mode')"
          :options="modeOptions(r.name)"
        />
      </div>
      <template v-if="r.mode === 'own'">
        <div class="ts-grid">
          <UiTextField
            v-model="r.warning"
            :label="isPercent(r.name) ? t('thresholdSettings.warningPercent') : t('thresholdSettings.warning')"
            :placeholder="example(r.name)"
            :error="shown(faults.rows[r.name]?.warning, r.warning)"
            :inputmode="isPercent(r.name) ? 'decimal' : undefined"
          />
          <UiTextField
            v-model="r.error"
            :label="isPercent(r.name) ? t('thresholdSettings.errorPercent') : t('thresholdSettings.error')"
            :error="shown(faults.rows[r.name]?.error, r.error)"
            :inputmode="isPercent(r.name) ? 'decimal' : undefined"
          />
        </div>
        <p class="ts-hint">
          {{ isPercent(r.name) ? t('thresholdSettings.percentHint') : t('thresholdSettings.bytesHint') }}
        </p>
      </template>
    </fieldset>

    <UiNotice
      v-if="state.tried && hasFaults(faults)"
      tone="warn"
      role="alert"
    >
      {{ t('thresholdSettings.fix') }}
    </UiNotice>
    <UiNotice
      v-if="state.error"
      tone="error"
      role="alert"
    >
      {{ errorText(state.error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="state.saved"
      tone="ok"
      role="status"
    >
      {{ t('thresholdSettings.saved') }}
    </UiNotice>
    <div class="ts-row">
      <UiButton
        variant="primary"
        type="submit"
        :busy="state.busy"
      >
        {{ t('thresholdSettings.save') }}
      </UiButton>
    </div>
  </form>
</template>

<style scoped>
.ts-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: 56rem;
}

.ts-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

/* One threshold: its own frame, so that the fields of two do not run together. */
.ts-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: var(--space-3) var(--space-4) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
}

.ts-item > legend {
  padding: 0 var(--space-1);
  font-weight: var(--weight-medium);
}

.ts-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 14rem), 1fr));
  gap: var(--space-3);
}

.ts-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
