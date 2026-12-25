<script setup lang="ts">
// Settings "Watching after a deploy" (B2.2, D-187): how long the hosts watch the services they
// started, or not at all, and patterns of their own for lines of the logs that are a warning or
// an error. The key watch of /_rosdock.yml; every save is a commit and an entry in the log (D-92).
import { computed, onMounted, reactive, ref } from 'vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSwitch from '../components/ui/UiSwitch.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { formOf, getWatchSettings, patterns, putWatchSettings, same, settingsOf, type WatchForm, type WatchSettingsPage } from '../watchsettings'

const { t, te, locale } = useText()
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }, { label: t('watchSettings.title') }])
const loaded = ref<WatchSettingsPage | null>(null)
const form = reactive<WatchForm>({ on: true, seconds: '', warn: '', error: '' })
const state = reactive<{ busy: boolean; error: unknown; saved: boolean; tried: boolean }>({ busy: false, error: null, saved: false, tried: false })

const result = computed(() => settingsOf(form, loaded.value?.max_seconds ?? 0))
// A time that is not right counts as a change: saving then shows the fault at its field.
const changed = computed(() => !!loaded.value && (result.value.error !== '' || !same(result.value.settings, loaded.value.watch)))
const secondsError = computed(() =>
  state.tried && result.value.error === 'seconds' ? t('watchSettings.secondsForm', { max: loaded.value?.max_seconds ?? 0 }) : undefined,
)
/** A field with more patterns or longer ones than the server takes. */
function listError(text: string): string | undefined {
  const p = loaded.value
  if (!p) {
    return undefined
  }
  const list = patterns(text)
  if (list.length > p.max_patterns) {
    return t('watchSettings.tooMany', { max: p.max_patterns })
  }
  const long = list.find((l) => new TextEncoder().encode(l).length > p.max_pattern)
  return long ? t('watchSettings.tooLong', { max: p.max_pattern }) : undefined
}
const warnError = computed(() => listError(form.warn))
const errorError = computed(() => listError(form.error))
// The patterns stay saved while watching is off; with any in a field their box stays, so a
// fault in one is never hidden.
const showPatterns = computed(() => form.on || form.warn.trim() !== '' || form.error.trim() !== '')

async function load() {
  loaded.value = await getWatchSettings()
  Object.assign(form, formOf(loaded.value.watch))
}
onMounted(async () => {
  try {
    await load()
  } catch (e) {
    state.error = e
  }
})

async function save() {
  state.tried = true
  if (result.value.error || warnError.value || errorError.value) {
    return
  }
  Object.assign(state, { busy: true, error: null, saved: false })
  try {
    await putWatchSettings(result.value.settings)
    await load()
    state.saved = true
    state.tried = false
  } catch (e) {
    state.error = e
  } finally {
    state.busy = false
  }
}
</script>

<template>
  <section class="page watch-settings">
    <UiPageHeader
      :title="t('watchSettings.title')"
      :path="path"
    >
      {{ t('watchSettings.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="loaded?.problem"
      tone="warn"
    >
      {{ t('agents.settingsProblem', { path: loaded.problem.path, message: loaded.problem.message }) }}
    </UiNotice>
    <!-- The form exists only with its values and its submit button, never empty while loading (wcag/h32). -->
    <form
      v-if="loaded"
      class="watch-form"
      novalidate
      @submit.prevent="save"
    >
      <UiBox :title="t('watchSettings.timeTitle')">
        <div class="watch-box">
          <UiSwitch
            v-model="form.on"
            :label="t('watchSettings.on')"
            :tip="t(form.on ? 'watchSettings.turnOff' : 'watchSettings.turnOn')"
            :hint="t('watchSettings.onHint')"
          />
          <UiTextField
            v-if="form.on"
            v-model="form.seconds"
            type="number"
            :label="t('watchSettings.seconds')"
            :placeholder="String(loaded.default_seconds)"
            :hint="t('watchSettings.secondsHint', { usual: loaded.default_seconds, max: loaded.max_seconds })"
            :error="secondsError"
            width="10rem"
          />
        </div>
      </UiBox>
      <UiBox
        v-if="showPatterns"
        :title="t('watchSettings.patternsTitle')"
      >
        <div class="watch-box">
          <p class="watch-text">
            {{ t(form.on ? 'watchSettings.usual' : 'watchSettings.keptOff') }}
          </p>
          <UiTextArea
            v-model="form.warn"
            mono
            :rows="4"
            :label="t('watchSettings.warn')"
            :hint="t('watchSettings.patternHint', { max: loaded.max_patterns })"
            :error="warnError"
          />
          <UiTextArea
            v-model="form.error"
            mono
            :rows="4"
            :label="t('watchSettings.error')"
            :hint="t('watchSettings.patternHint', { max: loaded.max_patterns })"
            :error="errorError"
          />
        </div>
      </UiBox>
      <UiNotice
        v-if="state.error"
        tone="error"
        role="alert"
      >
        {{ errorText(state.error, t, te, locale) }}
      </UiNotice>
      <UiNotice
        v-if="state.saved && !changed"
        tone="ok"
        role="status"
      >
        {{ t('watchSettings.saved') }}
      </UiNotice>
      <div>
        <UiButton
          variant="primary"
          type="submit"
          :busy="state.busy"
          :disabled="!changed"
        >
          {{ t('watchSettings.save') }}
        </UiButton>
      </div>
    </form>
    <p
      v-else-if="!state.error"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
    <UiNotice
      v-else
      tone="error"
      role="alert"
    >
      {{ errorText(state.error, t, te, locale) }}
    </UiNotice>
  </section>
</template>

<style scoped>
.watch-settings,
.watch-form,
.watch-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.watch-box {
  gap: var(--space-3);
  max-width: 48rem;
}

.watch-text {
  margin: 0;
}
</style>
