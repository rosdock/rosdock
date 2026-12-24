<script setup lang="ts">
// One site (prompt 9, D-99): its numbers, its machines with the number and state of their
// guests, and its hosts, both sortable and filterable. "-" is the hosts without site. Above it
// the path back to the overview (D-108).
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce } from '../agents'
import { ApiError } from '../api'
import MachineTable from '../components/MachineTable.vue'
import RouteSettingsForm from '../components/RouteSettingsForm.vue'
import ThresholdSettingsForm from '../components/ThresholdSettingsForm.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiFilterBar from '../components/ui/UiFilterBar.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSelectField, { type Option } from '../components/ui/UiSelectField.vue'
import UiStat from '../components/ui/UiStat.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { useText } from '../i18n'
import { getSite, NONE, noteText, noteTone, problems, type SitePage } from '../view'
import HostsView from './HostsView.vue'

const { t, te, locale } = useText()
const route = useRoute()
const param = computed(() => String(route.params.site ?? ''))
const name = computed(() => (param.value === NONE ? '' : param.value))
const site = ref<SitePage | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)

// Only the answer of the newest request counts: a late one for the site before would put its
// settings into the forms of this site, and saving would write them here.
let asked = 0
async function load() {
  const req = ++asked
  try {
    const page = await getSite(name.value)
    if (req !== asked) {
      return
    }
    site.value = page
    error.value = null
    missing.value = false
  } catch (e) {
    if (req !== asked) {
      return
    }
    missing.value = e instanceof ApiError && e.status === 404
    error.value = e
  }
}
const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  offs.push(on('host', later), on('findings', later), on('updates', later))
})
onBeforeUnmount(() => offs.forEach((off) => off()))
watch(param, () => {
  site.value = null
  error.value = null
  missing.value = false
  void load()
})
const n = (v: number) => formatNumber(v, locale.value)

// The machines of the site: all come with the page, so they are filtered and sorted here.
const mform = reactive<{ q: string; sort: 'name' | '-guests' | 'problems' }>({ q: '', sort: 'name' })
const machines = computed(() => {
  const q = mform.q.trim().toLowerCase()
  const list = (site.value?.machines ?? []).filter((m) => !q || m.name.toLowerCase().includes(q) || m.guests.some((g) => g.name.toLowerCase().includes(q)))
  const byName = (a: { name: string }, b: { name: string }) => a.name.localeCompare(b.name)
  return list.sort((a, b) =>
    mform.sort === '-guests' ? b.guests.length - a.guests.length || byName(a, b) : mform.sort === 'problems' ? b.unreachable - a.unreachable || byName(a, b) : byName(a, b),
  )
})
const sortOptions = computed<Option[]>(() => [
  { value: 'name', label: t('machines.sort.name') },
  { value: 'problems', label: t('hosts.sort.problems') },
  { value: '-guests', label: t('machines.sort.guests') },
])
const title = computed(() => name.value || t('sites.without'))
</script>

<template>
  <section class="page site">
    <UiPageHeader
      :title="title"
      variant="detail"
      icon="site"
      :path="[{ label: t('nav.overview'), to: '/' }, { label: title }]"
    >
      <template
        v-if="site"
        #status
      >
        <UiBadge
          v-if="problems(site)"
          tone="error"
          :label="t('sites.problems', { count: problems(site) })"
        />
        <UiBadge
          v-else
          tone="ok"
          :label="t('sites.ok')"
        />
      </template>
      <template v-if="site && (site.timezone || site.muted || site.waiting)">
        <span v-if="site.timezone">{{ t('sites.timezoneIs', { zone: site.timezone }) }}</span>
        <span v-if="site.muted"> {{ t('sites.mutedCount', { count: site.muted }) }}.</span>
        <span v-if="site.waiting"> {{ t('sites.waiting', { count: site.waiting }) }}.</span>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.site.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="site">
      <ul
        v-if="site.notes.length"
        class="site-notes"
      >
        <li
          v-for="(note, i) in site.notes"
          :key="i"
        >
          <UiNotice :tone="noteTone(note)">
            {{ noteText(note, t, te) }}
          </UiNotice>
        </li>
      </ul>
      <div class="site-stats">
        <UiStat
          icon="box"
          :value="n(site.hosts)"
          :label="t('sites.hosts')"
          :tone="problems(site) ? 'red' : 'navy'"
        />
        <UiStat
          icon="layers"
          tone="blue"
          :value="n(site.running)"
          :of="n(site.containers)"
          :label="t('sites.containersRunning')"
        />
        <UiStat
          v-if="site.machines.length"
          icon="machine"
          tone="grey"
          :value="n(site.machines.length)"
          :label="t('sites.machines')"
        />
        <UiStat
          v-if="site.errors"
          icon="flag"
          tone="red"
          :value="n(site.errors)"
          :label="t('sites.errors')"
          :to="site.name ? { path: '/findings', query: { site: site.name, level: 'error' } } : undefined"
        />
      </div>
      <UiBox
        v-if="site.machines.length"
        flush
        :title="t('sites.machinesTitle')"
      >
        <template
          v-if="site.machines.length > 1"
          #intro
        >
          <UiFilterBar
            role="search"
            :aria-label="t('list.search')"
          >
            <UiTextField
              v-model="mform.q"
              type="search"
              :label="t('list.search')"
              autocomplete="off"
            />
            <UiSelectField
              v-model="mform.sort"
              :label="t('list.sort')"
              :options="sortOptions"
            />
          </UiFilterBar>
        </template>
        <MachineTable
          v-if="machines.length"
          :machines="machines"
          :caption="t('sites.machinesTitle')"
        />
        <p
          v-else
          class="site-empty"
        >
          {{ t('machines.noMatch') }}
        </p>
      </UiBox>
      <HostsView :site="name" />
      <UiBox
        v-if="site.routes"
        :title="t('routeSettings.siteTitle')"
      >
        <UiDetails :summary="t('routeSettings.edit')">
          <RouteSettingsForm
            :key="name"
            level="site"
            :name="name"
            :levels="site.routes"
            @saved="load"
          />
        </UiDetails>
      </UiBox>
      <UiBox
        v-if="site.thresholds"
        :title="t('thresholdSettings.siteTitle')"
      >
        <UiDetails :summary="t('thresholdSettings.edit')">
          <ThresholdSettingsForm
            :key="name"
            level="site"
            :name="name"
            :levels="site.thresholds"
            @saved="load"
          />
        </UiDetails>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.site {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.site-notes {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.site-stats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 11rem), 1fr));
  gap: var(--space-3);
}

.site-empty {
  margin: 0;
  padding: var(--space-4);
  color: var(--color-text-muted);
}
</style>
