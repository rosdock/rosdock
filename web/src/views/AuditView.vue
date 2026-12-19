<script setup lang="ts">
// Audit log (prompt 6.14): filters and pages on the server, new entries live. Each entry is
// an event code with parameters and appears in the language of the viewer.
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { get } from '../api'
import TimeText from '../components/TimeText.vue'
import TriggerMark from '../components/TriggerMark.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import type { IconName } from '../components/AppIcon.vue'
import { on } from '../events'
import { auditText, errorText, type AuditEntry } from '../format'
import { useText } from '../i18n'
import { resolveZone, serverZone, zoneMode } from '../timezone'

interface AuditPage {
  entries: AuditEntry[]
  next: string
}

const { t, te, locale } = useText()

// Groups of event codes, one for each first part of the codes; the filter sends the prefix
// ("auth.").
const categories = ['auth', 'agent', 'protocol', 'trust', 'token', 'repo', 'machine', 'settings', 'network', 'container', 'config', 'audit'] as const
const levels = ['info', 'warn', 'error'] as const
const triggers = ['person', 'api', 'auto'] as const

const form = reactive({ level: '', category: '', trigger: '', actor: '', from: '', to: '' })
let applied = { ...form }
const entries = ref<AuditEntry[]>([])
const next = ref('')
const error = ref<unknown>(null)
const busy = ref(false)

function toISO(local: string): string {
  if (!local) {
    return ''
  }
  const d = new Date(local)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString()
}

function query(before: string): string {
  const q = new URLSearchParams()
  if (applied.level) q.set('level', applied.level)
  if (applied.category) q.set('code', `${applied.category}.`)
  if (applied.trigger) q.set('trigger', applied.trigger)
  if (applied.actor.trim()) q.set('actor', applied.actor.trim())
  const from = toISO(applied.from)
  const to = toISO(applied.to)
  if (from) q.set('from', from)
  if (to) q.set('to', to)
  if (before) q.set('before', before)
  return q.toString()
}

async function load(before = '') {
  busy.value = true
  error.value = null
  try {
    const page = await get<AuditPage>(`/api/audit?${query(before)}`)
    entries.value = before ? [...entries.value, ...page.entries] : page.entries
    next.value = page.next
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}

function apply() {
  applied = { ...form }
  void load()
}

function reset() {
  Object.assign(form, { level: '', category: '', trigger: '', actor: '', from: '', to: '' })
  apply()
}

// A live entry joins the list if it matches the filters in use.
function matches(e: AuditEntry): boolean {
  const from = toISO(applied.from)
  const to = toISO(applied.to)
  return (
    (!applied.level || e.level === applied.level) &&
    (!applied.category || e.code.startsWith(`${applied.category}.`)) &&
    (!applied.trigger || e.trigger === applied.trigger) &&
    (!applied.actor.trim() || e.actor === applied.actor.trim()) &&
    (!from || e.time >= from) &&
    (!to || e.time < to)
  )
}

let off = () => {}
onMounted(() => {
  void load()
  off = on('audit', (data) => {
    const e = data as AuditEntry
    if (matches(e) && !entries.value.some((x) => x.id === e.id)) {
      entries.value = [e, ...entries.value]
    }
  })
})
onBeforeUnmount(() => off())

// Times inside the texts in the same zone as the column Time (TimeText; no host here).
const zone = computed(() => resolveZone(zoneMode.value, serverZone.value, undefined))
const rows = computed(() =>
  entries.value.map((e) => ({ id: e.id, time: e.time, level: e.level, text: auditText(e, t, te, locale.value, zone.value), actor: e.actor, trigger: e.trigger, cause: e.cause, result: e.result })),
)
type Row = (typeof rows.value)[number]

const levelOptions = computed<Option[]>(() => [{ value: '', label: t('audit.levelAll') }, ...levels.map((l) => ({ value: l, label: t(`audit.levels.${l}`) }))])
const categoryOptions = computed<Option[]>(() => [
  { value: '', label: t('audit.categoryAll') },
  ...categories.map((c) => ({ value: c, label: t(`audit.categories.${c}`) })),
])
const triggerOptions = computed<Option[]>(() => [{ value: '', label: t('audit.triggerAll') }, ...triggers.map((x) => ({ value: x, label: t(`audit.triggers.${x}`) }))])

const columns = computed<Column[]>(() => [
  { key: 'time', label: t('audit.time') },
  { key: 'level', label: t('audit.level') },
  { key: 'text', label: t('audit.event'), wrap: true },
  { key: 'trigger', label: t('audit.trigger') },
  { key: 'result', label: t('audit.result') },
])

// Always a symbol and a word (prompt 9); plain information stays grey.
const levelBadge: Record<AuditEntry['level'], { tone: Tone; icon: IconName }> = {
  info: { tone: 'quiet', icon: 'info' },
  warn: { tone: 'warn', icon: 'warn' },
  error: { tone: 'error', icon: 'error' },
}
const resultBadge: Record<AuditEntry['result'], { tone: Tone; icon: IconName }> = {
  ok: { tone: 'ok', icon: 'ok' },
  rejected: { tone: 'warn', icon: 'rejected' },
  failed: { tone: 'error', icon: 'error' },
}
const rowKey = (r: Row) => r.id
</script>

<template>
  <section class="page audit">
    <UiPageHeader :title="t('audit.title')">
      {{ t('audit.intro') }}
    </UiPageHeader>
    <form
      :aria-label="t('audit.filters')"
      @submit.prevent="apply"
    >
      <UiFilterBar>
        <UiSelectField
          v-model="form.level"
          :label="t('audit.level')"
          :options="levelOptions"
        />
        <UiSelectField
          v-model="form.category"
          :label="t('audit.category')"
          :options="categoryOptions"
        />
        <UiSelectField
          v-model="form.trigger"
          :label="t('audit.trigger')"
          :options="triggerOptions"
        />
        <UiTextField
          v-model="form.actor"
          :label="t('audit.actor')"
          maxlength="256"
          autocomplete="off"
          spellcheck="false"
        />
        <UiTextField
          v-model="form.from"
          type="datetime-local"
          :label="t('audit.from')"
        />
        <UiTextField
          v-model="form.to"
          type="datetime-local"
          :label="t('audit.to')"
        />
        <template #end>
          <UiButton
            variant="primary"
            type="submit"
          >
            {{ t('audit.apply') }}
          </UiButton>
          <UiButton @click="reset">
            {{ t('audit.reset') }}
          </UiButton>
        </template>
      </UiFilterBar>
    </form>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>

    <UiBox flush>
      <UiTable
        :columns="columns"
        :rows="rows"
        :row-key="rowKey"
        :caption="t('audit.title')"
        :empty="busy ? t('common.loading') : t('audit.empty')"
      >
        <template #cell-time="{ row }">
          <TimeText :iso="row.time" />
        </template>
        <template #cell-level="{ row }">
          <UiBadge
            variant="plain"
            :tone="levelBadge[row.level].tone"
            :icon="levelBadge[row.level].icon"
            :label="t(`audit.levels.${row.level}`)"
          />
        </template>
        <template #cell-trigger="{ row }">
          <TriggerMark :trigger="row.trigger">
            {{ row.cause ? t(`audit.causes.${row.cause}`) : row.actor }}
          </TriggerMark>
        </template>
        <template #cell-result="{ row }">
          <UiBadge
            variant="plain"
            :tone="resultBadge[row.result].tone"
            :icon="resultBadge[row.result].icon"
            :label="t(`audit.results.${row.result}`)"
          />
        </template>
      </UiTable>
    </UiBox>
    <div v-if="next">
      <UiButton
        :busy="busy"
        @click="load(next)"
      >
        {{ t('audit.more') }}
      </UiButton>
    </div>
  </section>
</template>

<style scoped>
.audit {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
