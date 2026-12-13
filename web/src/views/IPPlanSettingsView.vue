<script setup lang="ts">
// Settings "IP plan and graph" (D-92, D-95): the keys ip_plan and graph of /_rosdock.yml,
// edited here instead of environment variables. Each save is a commit and an audit entry;
// a check fails with the key it names, and nothing is written.
import { onMounted, reactive, ref, useId } from 'vue'
import { ApiError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import ColorPicker from '../components/ColorPicker.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getViewSettings, putGraph, putIPPlan, type PurposeSettings, type ViewSettings } from '../view'

const { t, te, locale } = useText()
const id = useId()
const loaded = ref<ViewSettings | null>(null)
const loadError = ref<unknown>(null)

const plan = reactive({ forbidden: '', legacy: '', stack: '', reserved: '', purposes: [] as PurposeSettings[] })
const graph = reactive({ collapse: '10', lines: '0' })
interface SaveState {
  busy: boolean
  error: unknown
  saved: boolean
  near: string[]
}
const planState = reactive<SaveState>({ busy: false, error: null, saved: false, near: [] })
const graphState = reactive<SaveState>({ busy: false, error: null, saved: false, near: [] })
/** Examples in the fields; the same in every language. */
const ex = { cidr: '10.20.0.0/16', pattern: '{service}_{hub}', hub: 'traefik', stack: '10.100.0.0/16', legacy: '172.30.0.0/16' }

const lines = (list: string[] | null | undefined) => (list ?? []).join('\n')
const split = (text: string) =>
  text
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean)

async function load() {
  try {
    const s = await getViewSettings()
    loaded.value = s
    Object.assign(plan, {
      forbidden: lines(s.ip_plan.forbidden_cidrs),
      legacy: s.ip_plan.legacy_network ?? '',
      stack: s.ip_plan.stack_cidr ?? '',
      reserved: lines(s.ip_plan.stack_reserved_cidrs),
      purposes: s.ip_plan.purposes.map((p) => ({ ...p })),
    })
    Object.assign(graph, { collapse: String(s.graph.collapse_networks_at), lines: String(s.graph.lines_max_members) })
    loadError.value = null
  } catch (e) {
    loadError.value = e
  }
}
onMounted(load)

function addPurpose() {
  plan.purposes.push({ name: '', cidr: '', pattern: '', hub: '', label: '', color: '' })
}

function move(i: number, by: number) {
  const j = i + by
  if (j < 0 || j >= plan.purposes.length) {
    return
  }
  const [p] = plan.purposes.splice(i, 1)
  if (p) {
    plan.purposes.splice(j, 0, p)
  }
}

async function savePlan() {
  Object.assign(planState, { busy: true, saved: false, error: null, near: [] })
  try {
    const r = await putIPPlan({
      forbidden_cidrs: split(plan.forbidden),
      legacy_network: plan.legacy.trim(),
      stack_cidr: plan.stack.trim(),
      stack_reserved_cidrs: split(plan.reserved),
      purposes: plan.purposes.map((p) => ({ ...p, name: p.name.trim(), cidr: p.cidr.trim(), pattern: p.pattern.trim(), hub: p.hub.trim(), label: p.label.trim() })),
    })
    planState.near = r.near_protection
    planState.saved = true
  } catch (e) {
    planState.error = e
  } finally {
    planState.busy = false
  }
}

async function saveGraph() {
  Object.assign(graphState, { busy: true, saved: false, error: null })
  try {
    await putGraph({ collapse_networks_at: Number(graph.collapse), lines_max_members: Number(graph.lines) })
    graphState.saved = true
  } catch (e) {
    graphState.error = e
  } finally {
    graphState.busy = false
  }
}

/** A refused setting names its key in English; the message is shown as the server wrote it. */
function failText(e: unknown): string {
  if (e instanceof ApiError && e.code === 'settings.invalid') {
    return t('errors.settings.invalid', { message: e.params.message ?? '' })
  }
  return errorText(e, t, te, locale.value)
}
</script>

<template>
  <section class="page">
    <p>
      <RouterLink to="/settings">
        {{ t('ipSettings.back') }}
      </RouterLink>
    </p>
    <h1>{{ t('ipSettings.title') }}</h1>
    <p class="muted">
      {{ t('ipSettings.intro') }}
    </p>
    <p
      v-if="loadError"
      class="error"
      role="alert"
    >
      {{ errorText(loadError, t, te, locale) }}
    </p>
    <p
      v-if="loaded?.problem"
      class="banner warn"
    >
      <AppIcon name="warn" /> {{ t('agents.settingsProblem', { path: loaded.problem.path, message: loaded.problem.message }) }}
    </p>
    <template v-if="loaded">
      <form
        class="card settings-form"
        @submit.prevent="savePlan"
      >
        <h2>{{ t('ipSettings.planTitle') }}</h2>
        <h3>{{ t('ipSettings.purposes') }}</h3>
        <p class="hint">
          {{ t('ipSettings.purposesHint') }}
        </p>
        <p
          v-if="plan.purposes.length === 0"
          class="hint"
        >
          {{ t('ipSettings.noPurposes') }}
        </p>
        <fieldset
          v-for="(p, i) in plan.purposes"
          :key="i"
          class="purpose"
        >
          <legend>{{ p.label || p.name || t('ipSettings.newPurpose') }}</legend>
          <div class="purpose-grid">
            <label :for="`${id}-p${i}-name`">{{ t('ipSettings.name') }}
              <input
                :id="`${id}-p${i}-name`"
                v-model="p.name"
                type="text"
                autocomplete="off"
                required
              ></label>
            <label :for="`${id}-p${i}-label`">{{ t('ipSettings.label') }}
              <input
                :id="`${id}-p${i}-label`"
                v-model="p.label"
                type="text"
                autocomplete="off"
              ></label>
            <label :for="`${id}-p${i}-cidr`">{{ t('ipSettings.cidr') }}
              <input
                :id="`${id}-p${i}-cidr`"
                v-model="p.cidr"
                type="text"
                autocomplete="off"
                :placeholder="ex.cidr"
                required
              ></label>
            <label :for="`${id}-p${i}-pattern`">{{ t('ipSettings.pattern') }}
              <input
                :id="`${id}-p${i}-pattern`"
                v-model="p.pattern"
                type="text"
                autocomplete="off"
                :placeholder="ex.pattern"
              ></label>
            <label :for="`${id}-p${i}-hub`">{{ t('ipSettings.hub') }}
              <input
                :id="`${id}-p${i}-hub`"
                v-model="p.hub"
                type="text"
                autocomplete="off"
                :placeholder="ex.hub"
              ></label>
          </div>
          <ColorPicker
            v-model="p.color"
            :palette="loaded.palette"
            :label="t('ipSettings.color')"
            :auto-label="t('ipSettings.colorAuto')"
          />
          <div class="actions start">
            <button
              type="button"
              class="secondary"
              :disabled="i === 0"
              :aria-label="t('ipSettings.up', { name: p.name || i + 1 })"
              @click="move(i, -1)"
            >
              {{ t('ipSettings.upShort') }}
            </button>
            <button
              type="button"
              class="secondary"
              :disabled="i === plan.purposes.length - 1"
              :aria-label="t('ipSettings.down', { name: p.name || i + 1 })"
              @click="move(i, 1)"
            >
              {{ t('ipSettings.downShort') }}
            </button>
            <button
              type="button"
              class="secondary"
              :aria-label="t('ipSettings.remove', { name: p.name || i + 1 })"
              @click="plan.purposes.splice(i, 1)"
            >
              {{ t('machines.form.remove') }}
            </button>
          </div>
        </fieldset>
        <button
          type="button"
          class="secondary"
          @click="addPurpose"
        >
          {{ t('ipSettings.addPurpose') }}
        </button>
        <h3>{{ t('ipSettings.ranges') }}</h3>
        <label :for="`${id}-stack`">{{ t('ipSettings.stackCidr') }}</label>
        <input
          :id="`${id}-stack`"
          v-model="plan.stack"
          type="text"
          autocomplete="off"
          :placeholder="ex.stack"
        >
        <p class="hint">
          {{ t('ipSettings.stackHint') }}
        </p>
        <label :for="`${id}-reserved`">{{ t('ipSettings.reserved') }}</label>
        <textarea
          :id="`${id}-reserved`"
          v-model="plan.reserved"
          rows="3"
          spellcheck="false"
        />
        <label :for="`${id}-forbidden`">{{ t('ipSettings.forbidden') }}</label>
        <textarea
          :id="`${id}-forbidden`"
          v-model="plan.forbidden"
          rows="3"
          spellcheck="false"
        />
        <p class="hint">
          {{ t('ipSettings.listHint') }}
        </p>
        <label :for="`${id}-legacy`">{{ t('ipSettings.legacy') }}</label>
        <input
          :id="`${id}-legacy`"
          v-model="plan.legacy"
          type="text"
          autocomplete="off"
          :placeholder="ex.legacy"
        >
        <p class="hint">
          {{ t('ipSettings.legacyHint') }}
        </p>
        <p
          v-if="planState.error"
          class="error"
          role="alert"
        >
          {{ failText(planState.error) }}
        </p>
        <p
          v-if="planState.saved"
          class="tag-ok"
          role="status"
        >
          {{ t('ipSettings.saved') }}
        </p>
        <p
          v-if="planState.near.length"
          class="banner warn"
          role="status"
        >
          <AppIcon name="warn" /> {{ t('colors.nearProtectionPurposes', { names: planState.near.join(', ') }) }}
        </p>
        <div class="actions">
          <button
            type="submit"
            :disabled="planState.busy"
          >
            {{ t('ipSettings.savePlan') }}
          </button>
        </div>
      </form>

      <form
        class="card settings-form"
        @submit.prevent="saveGraph"
      >
        <h2>{{ t('ipSettings.graphTitle') }}</h2>
        <label :for="`${id}-collapse`">{{ t('ipSettings.collapse') }}</label>
        <input
          :id="`${id}-collapse`"
          v-model="graph.collapse"
          type="number"
          min="1"
          max="100"
          required
        >
        <p class="hint">
          {{ t('ipSettings.collapseHint') }}
        </p>
        <label :for="`${id}-lines`">{{ t('ipSettings.lines') }}</label>
        <input
          :id="`${id}-lines`"
          v-model="graph.lines"
          type="number"
          min="0"
          max="10000"
          required
        >
        <p class="hint">
          {{ t('ipSettings.linesHint') }}
        </p>
        <p
          v-if="graphState.error"
          class="error"
          role="alert"
        >
          {{ failText(graphState.error) }}
        </p>
        <p
          v-if="graphState.saved"
          class="tag-ok"
          role="status"
        >
          {{ t('ipSettings.saved') }}
        </p>
        <div class="actions">
          <button
            type="submit"
            :disabled="graphState.busy"
          >
            {{ t('ipSettings.saveGraph') }}
          </button>
        </div>
      </form>
    </template>
  </section>
</template>
