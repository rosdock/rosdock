<script setup lang="ts">
// Audit log (prompt 6.14): filters and pages on the server, new entries live. Each entry is
// an event code with parameters and appears in the language of the viewer.
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { get } from '../api'
import AppIcon from '../components/AppIcon.vue'
import { on } from '../events'
import { auditText, errorText, formatTime, formatUTC, type AuditEntry } from '../format'
import { useText } from '../i18n'

interface AuditPage {
  entries: AuditEntry[]
  next: string
}

const { t, te, locale } = useText()

// Groups of event codes; the filter sends the prefix ("auth.").
const categories = ['auth', 'audit'] as const
const levels = ['info', 'warn', 'error'] as const

const form = reactive({ level: '', category: '', actor: '', from: '', to: '' })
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
  Object.assign(form, { level: '', category: '', actor: '', from: '', to: '' })
  apply()
}

// A live entry joins the list if it matches the filters in use.
function matches(e: AuditEntry): boolean {
  const from = toISO(applied.from)
  const to = toISO(applied.to)
  return (
    (!applied.level || e.level === applied.level) &&
    (!applied.category || e.code.startsWith(`${applied.category}.`)) &&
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

const rows = computed(() =>
  entries.value.map((e) => ({
    e,
    text: auditText(e, t, te, locale.value),
    time: formatTime(e.time, locale.value),
    utc: t('audit.utc', { time: formatUTC(e.time, locale.value) }),
  })),
)

const levelIcon = { info: 'info', warn: 'warn', error: 'error' } as const
const resultIcon = { ok: 'ok', rejected: 'rejected', failed: 'error' } as const
</script>

<template>
  <section class="page">
    <h1>{{ t('audit.title') }}</h1>
    <form
      class="filters"
      :aria-label="t('audit.filters')"
      @submit.prevent="apply"
    >
      <label>
        <span>{{ t('audit.level') }}</span>
        <select v-model="form.level">
          <option value="">{{ t('audit.levelAll') }}</option>
          <option
            v-for="l in levels"
            :key="l"
            :value="l"
          >{{ t(`audit.levels.${l}`) }}</option>
        </select>
      </label>
      <label>
        <span>{{ t('audit.category') }}</span>
        <select v-model="form.category">
          <option value="">{{ t('audit.categoryAll') }}</option>
          <option
            v-for="c in categories"
            :key="c"
            :value="c"
          >{{ t(`audit.categories.${c}`) }}</option>
        </select>
      </label>
      <label>
        <span>{{ t('audit.actor') }}</span>
        <input
          v-model="form.actor"
          type="text"
          maxlength="256"
          autocomplete="off"
        >
      </label>
      <label>
        <span>{{ t('audit.from') }}</span>
        <input
          v-model="form.from"
          type="datetime-local"
        >
      </label>
      <label>
        <span>{{ t('audit.to') }}</span>
        <input
          v-model="form.to"
          type="datetime-local"
        >
      </label>
      <div class="filter-actions">
        <button type="submit">
          {{ t('audit.apply') }}
        </button>
        <button
          type="button"
          class="secondary"
          @click="reset"
        >
          {{ t('audit.reset') }}
        </button>
      </div>
    </form>

    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <p
      v-else-if="!busy && rows.length === 0"
      class="muted"
    >
      {{ t('audit.empty') }}
    </p>

    <table
      v-if="rows.length"
      class="table audit-table"
    >
      <caption class="visually-hidden">
        {{ t('audit.title') }}
      </caption>
      <thead>
        <tr>
          <th scope="col">
            {{ t('audit.time') }}
          </th>
          <th scope="col">
            {{ t('audit.level') }}
          </th>
          <th scope="col">
            {{ t('audit.event') }}
          </th>
          <th scope="col">
            {{ t('audit.actor') }}
          </th>
          <th scope="col">
            {{ t('audit.result') }}
          </th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="r in rows"
          :key="r.e.id"
          :class="`level-${r.e.level}`"
        >
          <td :data-label="t('audit.time')">
            <span
              class="when"
              tabindex="0"
              :aria-describedby="`utc-${r.e.id}`"
            >
              <time :datetime="r.e.time">{{ r.time }}</time>
              <span
                :id="`utc-${r.e.id}`"
                class="utc"
                role="tooltip"
              >{{ r.utc }}</span>
            </span>
          </td>
          <td :data-label="t('audit.level')">
            <span :class="`tag tag-${r.e.level}`"><AppIcon :name="levelIcon[r.e.level]" /> {{ t(`audit.levels.${r.e.level}`) }}</span>
          </td>
          <td :data-label="t('audit.event')">
            {{ r.text }}
          </td>
          <td :data-label="t('audit.actor')">
            {{ r.e.actor }}
          </td>
          <td :data-label="t('audit.result')">
            <span :class="`tag tag-${r.e.result}`"><AppIcon :name="resultIcon[r.e.result]" /> {{ t(`audit.results.${r.e.result}`) }}</span>
          </td>
        </tr>
      </tbody>
    </table>
    <button
      v-if="next"
      type="button"
      class="secondary more"
      :disabled="busy"
      @click="load(next)"
    >
      {{ t('audit.more') }}
    </button>
  </section>
</template>
