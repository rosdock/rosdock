<script setup lang="ts">
// Settings "Registries and updates" (D-75, D-129): how often rosdock asks the registries for
// newer images, and which registries it may ask at all. Both live in /_rosdock.yml (keys
// updates and registries); every save is a commit and an entry in the log (D-92). Adding a
// registry needs no second confirmation (D-75): without credentials rosdock can only send
// anonymous requests to public addresses. The fixed table shows where the known registries
// may send rosdock on. The links to changelogs by image pattern (D-139) are kept here too,
// and the update commands of one's own (D-141): for a stack, a container or an image, on one
// host or on all. rosdock only shows and copies such a command, it never runs it.
import { computed, onMounted, reactive, ref } from 'vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiExternalLink from '../components/ui/UiExternalLink.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { errorText, formatNumber } from '../format'
import { listHosts } from '../hosts'
import { useText } from '../i18n'
import {
  getUpdateSettings,
  LIMITS,
  PLATFORMS,
  putChangelogs,
  putUpdateCommands,
  targetOf,
  COMMAND_TARGETS,
  putRegistries,
  putUpdateSettings,
  sameList,
  validCommand,
  validHost,
  validLink,
  validPattern,
  validRegistry,
  validTarget,
  type CommandRule,
  type CommandTarget,
  type ChangelogRule,
  type KnownRegistry,
  type UpdateSettings,
  type UpdateSettingsPage,
  slotHours,
} from '../updates'

const { t, te, locale } = useText()
const n = (v: number) => formatNumber(v, locale.value)
const loaded = ref<UpdateSettingsPage | null>(null)
const loadError = ref<unknown>(null)
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }, { label: t('registrySettings.title') }])

// The fields hold text; the numbers are read on saving.
const form = reactive({ interval: '', at: '', pause: '', stale: '', platform: '' })
const formState = reactive<{ busy: boolean; error: unknown; saved: boolean }>({ busy: false, error: null, saved: false })
const listState = reactive<{ busy: boolean; error: unknown; saved: string }>({ busy: false, error: null, saved: '' })
const adding = ref('')

function fill(s: UpdateSettings) {
  Object.assign(form, {
    interval: String(s.check_interval_hours),
    at: s.check_at ?? '',
    pause: String(s.request_pause_seconds),
    stale: String(s.stale_after_days),
    platform: s.platform,
  })
}

async function load() {
  try {
    loaded.value = await getUpdateSettings()
    loadError.value = null
    fill(loaded.value.updates)
  } catch (e) {
    loadError.value = e
  }
}
onMounted(load)

/** whole reads a field as a whole number within its limits, or undefined. A number field
 *  gives a number once something is typed (v-model on type="number"), else text. */
function whole(value: string | number, min: number, max: number): number | undefined {
  const text = String(value).trim()
  if (!/^\d+$/.test(text)) {
    return undefined
  }
  const v = Number(text)
  return v >= min && v <= max ? v : undefined
}
const rangeError = (text: string | number, min: number, max: number) =>
  whole(text, min, max) === undefined ? t('registrySettings.range', { min: n(min), max: n(max) }) : undefined

/** atError: a time of day HH:MM, and with it an interval that fits into a day or is whole days. */
function atError(): string | undefined {
  const at = form.at.trim()
  if (at === '') {
    return undefined
  }
  const m = /^(\d{2}):(\d{2})$/.exec(at)
  if (!m || Number(m[1]) > 23 || Number(m[2]) > 59) {
    return t('registrySettings.checkAtInvalid')
  }
  const h = whole(form.interval, LIMITS.interval.min, LIMITS.interval.max)
  return h !== undefined && h > 0 && !slotHours(h) ? t('registrySettings.checkAtInterval') : undefined
}

const errors = computed(() => ({
  interval: rangeError(form.interval, LIMITS.interval.min, LIMITS.interval.max),
  at: atError(),
  pause: rangeError(form.pause, LIMITS.pause.min, LIMITS.pause.max),
  stale: rangeError(form.stale, LIMITS.stale.min, LIMITS.stale.max),
}))
const valid = computed(() => !errors.value.interval && !errors.value.at && !errors.value.pause && !errors.value.stale)

const platformOptions = computed<Option[]>(() => {
  const all = form.platform && !PLATFORMS.includes(form.platform) ? [...PLATFORMS, form.platform] : PLATFORMS
  return all.map((p) => ({ value: p, label: p || t('registrySettings.platformHost') }))
})
const defaults = computed(() => loaded.value?.defaults)
const defaultHint = (v: number | undefined) => (v === undefined ? '' : t('registrySettings.default', { value: n(v) }))

async function save() {
  if (!valid.value) {
    return
  }
  Object.assign(formState, { busy: true, saved: false, error: null })
  try {
    await putUpdateSettings({
      check_interval_hours: Number(form.interval),
      check_at: form.at.trim(),
      request_pause_seconds: Number(form.pause),
      stale_after_days: Number(form.stale),
      platform: form.platform,
    })
    formState.saved = true
    await load()
  } catch (e) {
    formState.error = e
  } finally {
    formState.busy = false
  }
}

// The allowed registries ----------------------------------------------------------------

const registries = computed(() => loaded.value?.registries ?? [])
const knownNames = computed(() => (loaded.value?.known ?? []).map((k) => k.registry))
const isDefault = computed(() => !loaded.value?.registries_set || sameList(registries.value, knownNames.value))
const addName = computed(() => adding.value.trim().toLowerCase())
const addError = computed(() => {
  if (!addName.value) {
    return undefined
  }
  if (!validRegistry(addName.value)) {
    return t('registrySettings.invalid')
  }
  if (registries.value.includes(addName.value)) {
    return t('registrySettings.already')
  }
  return undefined
})
const full = computed(() => registries.value.length >= LIMITS.registries)

async function saveList(list: string[], saved: string) {
  Object.assign(listState, { busy: true, saved: '', error: null })
  try {
    await putRegistries(list)
    listState.saved = saved
    await load()
  } catch (e) {
    listState.error = e
  } finally {
    listState.busy = false
  }
}

async function add() {
  if (!addName.value || addError.value || full.value) {
    return
  }
  const name = addName.value
  await saveList([...registries.value, name], t('registrySettings.added', { name }))
  if (!listState.error) {
    adding.value = ''
  }
}
const remove = (name: string) =>
  saveList(
    registries.value.filter((r) => r !== name),
    t('registrySettings.removed', { name }),
  )
const restore = () => saveList(knownNames.value, t('registrySettings.restored'))

// The links to changelogs (D-139) ------------------------------------------------------

const changelogs = computed(() => loaded.value?.changelogs ?? [])
const rule = reactive({ image: '', url: '' })
const ruleState = reactive<{ busy: boolean; error: unknown; saved: string }>({ busy: false, error: null, saved: '' })
const ruleImage = computed(() => rule.image.trim().toLowerCase())
const ruleURL = computed(() => rule.url.trim())
const ruleErrors = computed(() => ({
  image: !ruleImage.value
    ? undefined
    : !validPattern(ruleImage.value)
      ? t('registrySettings.changelogs.invalidImage')
      : changelogs.value.some((r) => r.image === ruleImage.value)
        ? t('registrySettings.changelogs.already')
        : undefined,
  url: ruleURL.value && !validLink(ruleURL.value) ? t('registrySettings.changelogs.invalidURL') : undefined,
}))
const rulesFull = computed(() => changelogs.value.length >= LIMITS.changelogs)
const canAddRule = computed(() => Boolean(ruleImage.value && ruleURL.value && !ruleErrors.value.image && !ruleErrors.value.url && !rulesFull.value))

async function saveRules(list: ChangelogRule[], saved: string) {
  Object.assign(ruleState, { busy: true, saved: '', error: null })
  try {
    await putChangelogs(list)
    ruleState.saved = saved
    await load()
  } catch (e) {
    ruleState.error = e
  } finally {
    ruleState.busy = false
  }
}

async function addRule() {
  if (!canAddRule.value || ruleState.busy) {
    return
  }
  const image = ruleImage.value
  await saveRules([...changelogs.value, { image, url: ruleURL.value }], t('registrySettings.changelogs.added', { image }))
  if (!ruleState.error) {
    Object.assign(rule, { image: '', url: '' })
  }
}
const removeRule = (image: string) =>
  saveRules(
    changelogs.value.filter((r) => r.image !== image),
    t('registrySettings.changelogs.removed', { image }),
  )

// The update commands of one's own (D-141) --------------------------------------------

const commandRules = computed(() => loaded.value?.update_commands ?? [])
const hostNames = ref<string[]>([])
onMounted(async () => {
  try {
    hostNames.value = (await listHosts({ limit: 500, sort: 'name' })).items.map((h) => h.name)
  } catch {
    // Without the list the field offers only "every host"; saving still works.
  }
})
const cmd = reactive<{ kind: CommandTarget; name: string; host: string; command: string }>({ kind: 'stack', name: '', host: '', command: '' })
const cmdState = reactive<{ busy: boolean; error: unknown; saved: string }>({ busy: false, error: null, saved: '' })
const cmdName = computed(() => (cmd.kind === 'container' ? cmd.name.trim() : cmd.name.trim().toLowerCase()))
const cmdText = computed(() => cmd.command.trim())
const kindOptions = computed<Option[]>(() => COMMAND_TARGETS.map((k) => ({ value: k, label: t(`registrySettings.commands.kinds.${k}`) })))
const hostOptions = computed<Option[]>(() => [
  { value: '', label: t('registrySettings.commands.allHosts') },
  ...hostNames.value.map((h) => ({ value: h, label: h })),
])
const ruleKey = (r: CommandRule) => {
  const tg = targetOf(r)
  return `${r.host ?? ''}|${tg.kind}|${tg.name}`
}
const cmdErrors = computed(() => ({
  name: !cmdName.value
    ? undefined
    : !validTarget(cmd.kind, cmdName.value)
      ? t(`registrySettings.commands.invalid.${cmd.kind}`)
      : commandRules.value.some((r) => ruleKey(r) === `${cmd.host}|${cmd.kind}|${cmdName.value}`)
        ? t('registrySettings.commands.already')
        : undefined,
  command: cmdText.value && !validCommand(cmdText.value) ? t('registrySettings.commands.invalidCommand', { max: n(LIMITS.command) }) : undefined,
}))
const commandsFull = computed(() => commandRules.value.length >= LIMITS.commands)
const canAddCommand = computed(() =>
  Boolean(cmdName.value && cmdText.value && !cmdErrors.value.name && !cmdErrors.value.command && !commandsFull.value && (!cmd.host || validHost(cmd.host))),
)

async function saveCommands(list: CommandRule[], saved: string) {
  Object.assign(cmdState, { busy: true, saved: '', error: null })
  try {
    await putUpdateCommands(list)
    cmdState.saved = saved
    await load()
  } catch (e) {
    cmdState.error = e
  } finally {
    cmdState.busy = false
  }
}

/** describe names a rule for messages and buttons: "Stack immich on henry". */
function describe(r: CommandRule): string {
  const tg = targetOf(r)
  const what = t(`registrySettings.commands.target.${tg.kind}`, { name: tg.name })
  return r.host ? t('registrySettings.commands.onHost', { what, host: r.host }) : what
}

async function addCommand() {
  if (!canAddCommand.value || cmdState.busy) {
    return
  }
  const rule: CommandRule = { [cmd.kind]: cmdName.value, command: cmdText.value }
  if (cmd.host) {
    rule.host = cmd.host
  }
  await saveCommands([...commandRules.value, rule], t('registrySettings.commands.added', { what: describe(rule) }))
  if (!cmdState.error) {
    Object.assign(cmd, { name: '', command: '' })
  }
}
const removeCommand = (rule: CommandRule) =>
  saveCommands(
    commandRules.value.filter((r) => ruleKey(r) !== ruleKey(rule)),
    t('registrySettings.commands.removed', { what: describe(rule) }),
  )
const namePlaceholder = computed(() => ({ stack: 'immich', container: 'gitea-runner', image: 'ghcr.io/home-assistant/*' })[cmd.kind])

const knownColumns = computed<Column[]>(() => [
  { key: 'registry', label: t('registrySettings.known.registry'), mono: true },
  { key: 'api', label: t('registrySettings.known.api'), mono: true, wrap: true },
  { key: 'token', label: t('registrySettings.known.token'), mono: true, wrap: true },
  { key: 'redirect', label: t('registrySettings.known.redirect'), mono: true, wrap: true },
])
const hostsOf = (list?: string[]) => (list?.length ? list.join(', ') : '–')
const knownRow = (k: KnownRegistry) => k.registry
</script>

<template>
  <section class="page registry-settings">
    <UiPageHeader
      :title="t('registrySettings.title')"
      :path="path"
    >
      {{ t('registrySettings.intro') }}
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
      <UiBox :title="t('registrySettings.checkTitle')">
        <form
          class="rgs-form rgs-form-wide"
          novalidate
          @submit.prevent="save"
        >
          <p class="rgs-hint">
            {{ t('registrySettings.checkIntro') }}
          </p>
          <div class="rgs-grid">
            <UiTextField
              v-model="form.interval"
              type="number"
              :label="t('registrySettings.interval')"
              :hint="`${t('registrySettings.intervalHint')} ${defaultHint(defaults?.check_interval_hours)}`"
              :error="errors.interval"
            />
            <UiTextField
              v-model="form.at"
              type="time"
              :label="t('registrySettings.checkAt')"
              :hint="t('registrySettings.checkAtHint')"
              :error="errors.at"
            />
            <UiTextField
              v-model="form.pause"
              type="number"
              :label="t('registrySettings.pause')"
              :hint="`${t('registrySettings.pauseHint')} ${defaultHint(defaults?.request_pause_seconds)}`"
              :error="errors.pause"
            />
            <UiTextField
              v-model="form.stale"
              type="number"
              :label="t('registrySettings.stale')"
              :hint="`${t('registrySettings.staleHint')} ${defaultHint(defaults?.stale_after_days)}`"
              :error="errors.stale"
            />
            <UiSelectField
              v-model="form.platform"
              :label="t('registrySettings.platform')"
              :hint="t('registrySettings.platformHint')"
              :options="platformOptions"
            />
          </div>
          <UiNotice
            v-if="formState.error"
            tone="error"
            role="alert"
          >
            {{ errorText(formState.error, t, te, locale) }}
          </UiNotice>
          <UiNotice
            v-if="formState.saved"
            tone="ok"
            role="status"
          >
            {{ t('registrySettings.saved') }}
          </UiNotice>
          <div>
            <UiButton
              variant="primary"
              type="submit"
              :busy="formState.busy"
              :disabled="!valid"
            >
              {{ t('registrySettings.save') }}
            </UiButton>
          </div>
        </form>
      </UiBox>

      <UiBox
        :title="t('registrySettings.allowedTitle')"
        :meta="t('registrySettings.allowedCount', { count: registries.length })"
      >
        <div class="rgs-form">
          <p class="rgs-hint">
            {{ t('registrySettings.allowedIntro') }}
          </p>
          <UiNotice
            v-if="!loaded.registries_set"
            tone="info"
          >
            {{ t('registrySettings.defaultList') }}
          </UiNotice>
          <UiNotice
            v-else-if="!registries.length"
            tone="warn"
          >
            {{ t('registrySettings.noneAllowed') }}
          </UiNotice>
          <ul
            v-if="registries.length"
            class="rgs-list"
            :aria-label="t('registrySettings.allowedTitle')"
          >
            <li
              v-for="r in registries"
              :key="r"
            >
              <code>{{ r }}</code>
              <span
                v-if="!knownNames.includes(r)"
                class="quiet"
              >{{ t('registrySettings.own') }}</span>
              <UiButton
                size="sm"
                variant="quiet"
                class="rgs-end"
                :disabled="listState.busy"
                :aria-label="t('registrySettings.remove', { name: r })"
                @click="remove(r)"
              >
                {{ t('machines.form.remove') }}
              </UiButton>
            </li>
          </ul>
          <form
            class="rgs-add"
            novalidate
            @submit.prevent="add"
          >
            <UiTextField
              v-model="adding"
              :label="t('registrySettings.add')"
              :hint="t('registrySettings.addHint')"
              :error="addError"
              placeholder="registry.example.com"
              autocomplete="off"
            />
            <UiButton
              type="submit"
              icon="plus"
              :busy="listState.busy"
              :disabled="!addName || !!addError || full"
            >
              {{ t('registrySettings.addButton') }}
            </UiButton>
          </form>
          <p
            v-if="full"
            class="rgs-hint"
          >
            {{ t('registrySettings.full', { max: n(LIMITS.registries) }) }}
          </p>
          <UiNotice
            v-if="listState.error"
            tone="error"
            role="alert"
          >
            {{ errorText(listState.error, t, te, locale) }}
          </UiNotice>
          <UiNotice
            v-if="listState.saved"
            tone="ok"
            role="status"
          >
            {{ listState.saved }}
          </UiNotice>
          <div v-if="!isDefault">
            <UiButton
              variant="quiet"
              icon="refresh"
              :disabled="listState.busy"
              @click="restore"
            >
              {{ t('registrySettings.restore') }}
            </UiButton>
          </div>
        </div>
      </UiBox>

      <UiBox
        :title="t('registrySettings.changelogs.title')"
        :meta="t('registrySettings.changelogs.count', { count: changelogs.length })"
      >
        <div class="rgs-form">
          <p class="rgs-hint">
            {{ t('registrySettings.changelogs.intro') }}
          </p>
          <ul
            v-if="changelogs.length"
            class="rgs-list"
            :aria-label="t('registrySettings.changelogs.title')"
          >
            <li
              v-for="r in changelogs"
              :key="r.image"
            >
              <code>{{ r.image }}</code>
              <UiExternalLink
                :href="r.url"
                :new-tab="t('common.newTab')"
              >
                {{ r.url }}
              </UiExternalLink>
              <UiButton
                size="sm"
                variant="quiet"
                class="rgs-end"
                :disabled="ruleState.busy"
                :aria-label="t('registrySettings.changelogs.remove', { image: r.image })"
                @click="removeRule(r.image)"
              >
                {{ t('machines.form.remove') }}
              </UiButton>
            </li>
          </ul>
          <form
            class="rgs-add rgs-add-rule"
            novalidate
            @submit.prevent="addRule"
          >
            <UiTextField
              v-model="rule.image"
              :label="t('registrySettings.changelogs.image')"
              :hint="t('registrySettings.changelogs.imageHint')"
              :error="ruleErrors.image"
              placeholder="ghcr.io/immich-app/*"
              autocomplete="off"
            />
            <UiTextField
              v-model="rule.url"
              :label="t('registrySettings.changelogs.url')"
              :hint="t('registrySettings.changelogs.urlHint')"
              :error="ruleErrors.url"
              placeholder="https://github.com/immich-app/immich/releases"
              autocomplete="off"
            />
            <UiButton
              type="submit"
              icon="plus"
              :busy="ruleState.busy"
              :disabled="!canAddRule"
            >
              {{ t('registrySettings.changelogs.add') }}
            </UiButton>
          </form>
          <p
            v-if="rulesFull"
            class="rgs-hint"
          >
            {{ t('registrySettings.changelogs.full', { max: n(LIMITS.changelogs) }) }}
          </p>
          <UiNotice
            v-if="ruleState.error"
            tone="error"
            role="alert"
          >
            {{ errorText(ruleState.error, t, te, locale) }}
          </UiNotice>
          <UiNotice
            v-if="ruleState.saved"
            tone="ok"
            role="status"
          >
            {{ ruleState.saved }}
          </UiNotice>
        </div>
      </UiBox>

      <UiBox
        :title="t('registrySettings.commands.title')"
        :meta="t('registrySettings.changelogs.count', { count: commandRules.length })"
      >
        <div class="rgs-form">
          <p class="rgs-hint">
            {{ t('registrySettings.commands.intro') }}
          </p>
          <ul
            v-if="commandRules.length"
            class="rgs-list"
            :aria-label="t('registrySettings.commands.title')"
          >
            <li
              v-for="r in commandRules"
              :key="ruleKey(r)"
              class="rgs-command"
            >
              <span>{{ describe(r) }}</span>
              <UiButton
                size="sm"
                variant="quiet"
                class="rgs-end"
                :disabled="cmdState.busy"
                :aria-label="t('registrySettings.commands.remove', { what: describe(r) })"
                @click="removeCommand(r)"
              >
                {{ t('machines.form.remove') }}
              </UiButton>
              <code class="rgs-command-text">{{ r.command }}</code>
            </li>
          </ul>
          <form
            class="rgs-command-form"
            novalidate
            @submit.prevent="addCommand"
          >
            <UiSelectField
              v-model="cmd.kind"
              :label="t('registrySettings.commands.kind')"
              :options="kindOptions"
            />
            <UiTextField
              v-model="cmd.name"
              :label="t(`registrySettings.commands.name.${cmd.kind}`)"
              :hint="t(`registrySettings.commands.nameHint.${cmd.kind}`)"
              :error="cmdErrors.name"
              :placeholder="namePlaceholder"
              autocomplete="off"
            />
            <UiSelectField
              v-model="cmd.host"
              :label="t('registrySettings.commands.host')"
              :hint="t('registrySettings.commands.hostHint')"
              :options="hostOptions"
            />
            <UiTextField
              v-model="cmd.command"
              class="rgs-command-field"
              :label="t('registrySettings.commands.command')"
              :hint="t('registrySettings.commands.commandHint')"
              :error="cmdErrors.command"
              placeholder="ssh admin@192.168.1.5 ./update-immich.sh"
              autocomplete="off"
            />
            <div>
              <UiButton
                type="submit"
                icon="plus"
                :busy="cmdState.busy"
                :disabled="!canAddCommand"
              >
                {{ t('registrySettings.commands.add') }}
              </UiButton>
            </div>
          </form>
          <p
            v-if="commandsFull"
            class="rgs-hint"
          >
            {{ t('registrySettings.changelogs.full', { max: n(LIMITS.commands) }) }}
          </p>
          <UiNotice
            v-if="cmdState.error"
            tone="error"
            role="alert"
          >
            {{ errorText(cmdState.error, t, te, locale) }}
          </UiNotice>
          <UiNotice
            v-if="cmdState.saved"
            tone="ok"
            role="status"
          >
            {{ cmdState.saved }}
          </UiNotice>
        </div>
      </UiBox>

      <UiBox
        flush
        :title="t('registrySettings.known.title')"
      >
        <p class="rgs-hint rgs-inset">
          {{ t('registrySettings.known.intro') }}
        </p>
        <UiTable
          :columns="knownColumns"
          :rows="loaded.known"
          :row-key="knownRow"
          :caption="t('registrySettings.known.title')"
        >
          <template #cell-api="{ row }">
            {{ row.api || '–' }}
          </template>
          <template #cell-token="{ row }">
            {{ hostsOf(row.token) }}
          </template>
          <template #cell-redirect="{ row }">
            {{ hostsOf(row.redirect) }}
          </template>
        </UiTable>
      </UiBox>
    </template>
    <p
      v-else-if="!loadError"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
  </section>
</template>

<style scoped>
.registry-settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rgs-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: 56rem;
}

.rgs-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr));
  gap: var(--space-3) var(--space-4);
}

/* The fields of the check stand side by side over the whole box on a wide screen. */
.rgs-form-wide {
  max-width: none;
}

.rgs-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.rgs-inset {
  padding: var(--space-3) var(--space-4) 0;
}

.rgs-list {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  list-style: none;
}

.rgs-list li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2) var(--space-3);
  min-height: var(--control-height);
  border-bottom: 1px solid var(--color-line-soft);
}

.rgs-end {
  margin-left: auto;
}

.rgs-add {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--space-3);
}

.rgs-add > :first-child {
  flex: 1 1 18rem;
}

.rgs-add > :last-child {
  margin-top: 1.6rem;
}

.rgs-add-rule > :nth-child(2) {
  flex: 2 1 22rem;
}

.rgs-command {
  padding: var(--space-2) 0;
}

.rgs-command-text {
  flex: 1 1 100%;
  overflow-wrap: anywhere;
}

.rgs-command-form {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 14rem), 1fr));
  gap: var(--space-3) var(--space-4);
  align-items: start;
}

.rgs-command-field {
  grid-column: 1 / -1;
}
</style>
