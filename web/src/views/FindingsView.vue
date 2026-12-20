<script setup lang="ts">
// Findings of all hosts (D-122): filters by host, site, level and code, errors first, the
// hidden findings as a list of their own. The filters stand in the address, so the numbers
// elsewhere (a site card, a host) link to a filtered page. New findings come live.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { debounce } from '../agents'
import FindingList from '../components/FindingList.vue'
import FindingsExport, { type FindingsExportHandle } from '../components/FindingsExport.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import { on } from '../events'
import { getFindings, LEVELS, type FindingsPage } from '../findings'
import { errorText } from '../format'
import { useText } from '../i18n'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()

const FILTERS = ['host', 'site', 'level', 'code'] as const
type Filter = (typeof FILTERS)[number]
const fromQuery = () => Object.fromEntries(FILTERS.map((k) => [k, typeof route.query[k] === 'string' ? route.query[k] : ''])) as Record<Filter, string>

const form = reactive(fromQuery())
const page = ref<FindingsPage | null>(null)
const error = ref<unknown>(null)
const busy = ref(false)

async function load() {
  busy.value = true
  try {
    page.value = await getFindings(fromQuery())
    error.value = null
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}

// A filter changes the address; the address loads the page (also back and forward).
watch(form, () => {
  const query = Object.fromEntries(FILTERS.filter((k) => form[k]).map((k) => [k, form[k]]))
  void router.replace({ query })
})
watch(
  () => route.query,
  () => {
    if (route.name !== 'findings') {
      return // leaving the page
    }
    Object.assign(form, fromQuery())
    void load()
  },
)

const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('findings', later)
})
onBeforeUnmount(() => off?.())

function reset() {
  Object.assign(form, { host: '', site: '', level: '', code: '' })
}

/** The title of a code, or of a group such as socket.* that a card of a host links to (D-159). */
function codeTitle(code: string): string {
  const group = code.endsWith('.*') ? `findings.groups.${code.slice(0, -2)}` : ''
  if (group && te(group)) {
    return t(group)
  }
  return te(`findings.codes.${code}.title`) ? t(`findings.codes.${code}.title`) : code
}

/** The options of a filter: the values with findings, and the chosen one even without. */
function options(values: string[], chosen: string, label: (v: string) => string): Option[] {
  const all = chosen && !values.includes(chosen) ? [...values, chosen] : values
  return [{ value: '', label: t('list.all') }, ...all.map((v) => ({ value: v, label: label(v) }))]
}
const hostOptions = computed(() => options(page.value?.hosts ?? [], form.host, (v) => v))
const siteOptions = computed(() => options(page.value?.sites ?? [], form.site, (v) => v))
const levelOptions = computed(() => options(LEVELS, form.level, (v) => t(`findings.levels.${v}`)))
const codeOptions = computed(() =>
  options(page.value?.codes ?? [], form.code, (v) => `${codeTitle(v)} (${v})`).sort((a, b) =>
    a.value === '' ? -1 : b.value === '' ? 1 : a.label.localeCompare(b.label, locale.value),
  ),
)

const summary = computed(() => {
  const c = page.value?.counts
  if (!c) {
    return ''
  }
  return [
    t('findings.count.errors', { count: c.errors }),
    t('findings.count.warnings', { count: c.warnings }),
    t('findings.count.infos', { count: c.infos }),
    ...(c.hidden ? [t('findings.count.hidden', { count: c.hidden })] : []),
  ].join(' · ')
})
const filtered = computed(() => FILTERS.some((k) => form[k]))

// The export takes what the page shows (D-146).
const exporter = ref<FindingsExportHandle>()
const shownHosts = computed(() => [...new Set([...(page.value?.findings ?? []), ...(page.value?.hidden ?? [])].map((f) => f.agent).filter(Boolean))].sort())
const chosenFilters = computed(() => [
  ...(form.level ? [{ text: `${t('findings.level')} ${t(`findings.levels.${form.level}`)}`, real: false }] : []),
  ...(form.host ? [{ text: `${t('findings.host')} ${form.host}`, real: true }] : []),
  ...(form.site ? [{ text: `${t('findings.site')} ${form.site}`, real: true }] : []),
  ...(form.code ? [{ text: codeTitle(form.code), real: false }] : []),
])
</script>

<template>
  <section class="page findings">
    <UiPageHeader :title="t('findings.title')">
      {{ t('findings.intro') }}
      <template
        v-if="page && (page.findings.length || page.hidden.length)"
        #actions
      >
        <UiButton
          icon="download"
          @click="exporter?.open()"
        >
          {{ t('export.button') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiFilterBar
      role="search"
      :aria-label="t('findings.filters')"
    >
      <UiSelectField
        v-model="form.level"
        :label="t('findings.level')"
        :options="levelOptions"
      />
      <UiSelectField
        v-model="form.host"
        :label="t('findings.host')"
        :options="hostOptions"
      />
      <UiSelectField
        v-if="siteOptions.length > 1"
        v-model="form.site"
        :label="t('findings.site')"
        :options="siteOptions"
      />
      <UiSelectField
        v-model="form.code"
        :label="t('findings.code')"
        :options="codeOptions"
      />
      <template #end>
        <UiButton
          v-if="filtered"
          @click="reset"
        >
          {{ t('findings.reset') }}
        </UiButton>
      </template>
    </UiFilterBar>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>

    <template v-if="page">
      <UiNotice
        v-if="page.truncated"
        tone="info"
      >
        {{ t('findings.truncated') }}
      </UiNotice>
      <UiBox
        flush
        :title="t('findings.shown')"
        :meta="summary"
      >
        <FindingList
          v-if="page.findings.length"
          :items="page.findings"
          :hidden="page.hidden"
          with-host
          @changed="load"
        />
        <UiEmpty
          v-else
          icon="ok"
          :title="filtered ? t('findings.noneFiltered') : t('findings.none')"
        >
          {{ t('findings.noneText') }}
        </UiEmpty>
      </UiBox>
      <UiBox
        v-if="page.hidden.length"
        flush
        :title="t('findings.hiddenTitle')"
      >
        <FindingList
          :items="page.hidden"
          with-host
          @changed="load"
        />
      </UiBox>
    </template>
    <p
      v-else-if="busy"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
    <FindingsExport
      ref="exporter"
      :filter="form"
      :hosts="shownHosts"
      :chosen="chosenFilters"
      :hidden="page?.hidden.length ?? 0"
    />
  </section>
</template>

<style scoped>
.findings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}
</style>
