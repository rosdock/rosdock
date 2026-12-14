<script setup lang="ts">
// Settings "IP plan and graph" (D-92, D-95): the keys ip_plan and graph of /_rosdock.yml,
// edited here instead of environment variables. Each save is a commit and an audit entry;
// a check fails with the key it names, and nothing is written.
import { computed, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../api'
import ColorPicker from '../components/ColorPicker.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getViewSettings, putGraph, putIPPlan, type PurposeSettings, type ViewSettings } from '../view'

const { t, te, locale } = useText()
const loaded = ref<ViewSettings | null>(null)
const loadError = ref<unknown>(null)
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }, { label: t('ipSettings.title') }])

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
  <section class="page ip-settings">
    <UiPageHeader
      :title="t('ipSettings.title')"
      :path="path"
    >
      {{ t('ipSettings.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="loadError"
      tone="error"
      role="alert"
    >
      {{ errorText(loadError, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="loaded?.problem"
      tone="warn"
    >
      {{ t('agents.settingsProblem', { path: loaded.problem.path, message: loaded.problem.message }) }}
    </UiNotice>
    <template v-if="loaded">
      <UiBox :title="t('ipSettings.planTitle')">
        <form
          class="ip-settings-form"
          @submit.prevent="savePlan"
        >
          <fieldset class="ip-settings-group">
            <legend>{{ t('ipSettings.purposes') }}</legend>
            <p class="ip-settings-hint">
              {{ t('ipSettings.purposesHint') }}
            </p>
            <p
              v-if="plan.purposes.length === 0"
              class="quiet ip-settings-none"
            >
              {{ t('ipSettings.noPurposes') }}
            </p>
            <fieldset
              v-for="(p, i) in plan.purposes"
              :key="i"
              class="ip-settings-purpose"
            >
              <legend>{{ p.label || p.name || t('ipSettings.newPurpose') }}</legend>
              <div class="ip-settings-grid">
                <UiTextField
                  v-model="p.name"
                  :label="t('ipSettings.name')"
                  autocomplete="off"
                  spellcheck="false"
                  required
                />
                <UiTextField
                  v-model="p.label"
                  :label="t('ipSettings.label')"
                  autocomplete="off"
                />
                <UiTextField
                  v-model="p.cidr"
                  :label="t('ipSettings.cidr')"
                  :placeholder="ex.cidr"
                  autocomplete="off"
                  spellcheck="false"
                  required
                />
                <UiTextField
                  v-model="p.pattern"
                  :label="t('ipSettings.pattern')"
                  :placeholder="ex.pattern"
                  autocomplete="off"
                  spellcheck="false"
                />
                <UiTextField
                  v-model="p.hub"
                  :label="t('ipSettings.hub')"
                  :placeholder="ex.hub"
                  autocomplete="off"
                  spellcheck="false"
                />
              </div>
              <ColorPicker
                v-model="p.color"
                :palette="loaded.palette"
                :label="t('ipSettings.color')"
                :auto-label="t('ipSettings.colorAuto')"
              />
              <div class="ip-settings-row">
                <UiButton
                  size="sm"
                  :disabled="i === 0"
                  :aria-label="t('ipSettings.up', { name: p.name || i + 1 })"
                  @click="move(i, -1)"
                >
                  {{ t('ipSettings.upShort') }}
                </UiButton>
                <UiButton
                  size="sm"
                  :disabled="i === plan.purposes.length - 1"
                  :aria-label="t('ipSettings.down', { name: p.name || i + 1 })"
                  @click="move(i, 1)"
                >
                  {{ t('ipSettings.downShort') }}
                </UiButton>
                <UiButton
                  size="sm"
                  variant="quiet"
                  :aria-label="t('ipSettings.remove', { name: p.name || i + 1 })"
                  @click="plan.purposes.splice(i, 1)"
                >
                  {{ t('machines.form.remove') }}
                </UiButton>
              </div>
            </fieldset>
            <div>
              <UiButton
                icon="plus"
                @click="addPurpose"
              >
                {{ t('ipSettings.addPurpose') }}
              </UiButton>
            </div>
          </fieldset>
          <fieldset class="ip-settings-group">
            <legend>{{ t('ipSettings.ranges') }}</legend>
            <UiTextField
              v-model="plan.stack"
              :label="t('ipSettings.stackCidr')"
              :hint="t('ipSettings.stackHint')"
              :placeholder="ex.stack"
              autocomplete="off"
              spellcheck="false"
            />
            <UiTextArea
              v-model="plan.reserved"
              :label="t('ipSettings.reserved')"
              mono
              spellcheck="false"
            />
            <UiTextArea
              v-model="plan.forbidden"
              :label="t('ipSettings.forbidden')"
              :hint="t('ipSettings.listHint')"
              mono
              spellcheck="false"
            />
            <UiTextField
              v-model="plan.legacy"
              :label="t('ipSettings.legacy')"
              :hint="t('ipSettings.legacyHint')"
              :placeholder="ex.legacy"
              autocomplete="off"
              spellcheck="false"
            />
          </fieldset>
          <UiNotice
            v-if="planState.error"
            tone="error"
            role="alert"
          >
            {{ failText(planState.error) }}
          </UiNotice>
          <UiNotice
            v-if="planState.saved"
            tone="ok"
            role="status"
          >
            {{ t('ipSettings.saved') }}
          </UiNotice>
          <UiNotice
            v-if="planState.near.length"
            tone="warn"
            role="status"
          >
            {{ t('colors.nearProtectionPurposes', { names: planState.near.join(', ') }) }}
          </UiNotice>
          <div class="ip-settings-row">
            <UiButton
              variant="primary"
              type="submit"
              :busy="planState.busy"
            >
              {{ t('ipSettings.savePlan') }}
            </UiButton>
          </div>
        </form>
      </UiBox>

      <UiBox :title="t('ipSettings.graphTitle')">
        <form
          class="ip-settings-form"
          @submit.prevent="saveGraph"
        >
          <UiTextField
            v-model="graph.collapse"
            type="number"
            :label="t('ipSettings.collapse')"
            :hint="t('ipSettings.collapseHint')"
            min="1"
            max="100"
            width="8rem"
            required
          />
          <UiTextField
            v-model="graph.lines"
            type="number"
            :label="t('ipSettings.lines')"
            :hint="t('ipSettings.linesHint')"
            min="0"
            max="10000"
            width="8rem"
            required
          />
          <UiNotice
            v-if="graphState.error"
            tone="error"
            role="alert"
          >
            {{ failText(graphState.error) }}
          </UiNotice>
          <UiNotice
            v-if="graphState.saved"
            tone="ok"
            role="status"
          >
            {{ t('ipSettings.saved') }}
          </UiNotice>
          <div class="ip-settings-row">
            <UiButton
              variant="primary"
              type="submit"
              :busy="graphState.busy"
            >
              {{ t('ipSettings.saveGraph') }}
            </UiButton>
          </div>
        </form>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.ip-settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.ip-settings-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: 56rem;
}

.ip-settings-group {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.ip-settings-group > legend {
  margin-bottom: var(--space-1);
  padding: 0;
  font-weight: var(--weight-strong);
}

.ip-settings-hint,
.ip-settings-none {
  margin: 0;
  font-size: var(--text-sm);
}

.ip-settings-hint {
  color: var(--color-text-muted);
}

/* One purpose: its own frame, so that the fields of two purposes do not run together. */
.ip-settings-purpose {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: var(--space-3) var(--space-4) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius);
}

.ip-settings-purpose > legend {
  padding: 0 var(--space-1);
  font-weight: var(--weight-medium);
}

.ip-settings-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 14rem), 1fr));
  gap: var(--space-3);
}

.ip-settings-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
