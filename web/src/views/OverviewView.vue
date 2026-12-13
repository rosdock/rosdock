<script setup lang="ts">
// Start page (prompt 9, D-99): with sites a card per site, problems first, and a card for
// the hosts without site; without sites it is the host list (1.9).
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { debounce } from '../agents'
import AppIcon from '../components/AppIcon.vue'
import SiteCards from '../components/SiteCards.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getOverview, noteText, type Overview } from '../view'
import HostsView from './HostsView.vue'

const { t, te, locale } = useText()
const overview = ref<Overview | null>(null)
const error = ref<unknown>(null)

async function load() {
  try {
    overview.value = await getOverview()
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', later)
})
onBeforeUnmount(() => off?.())
</script>

<template>
  <HostsView v-if="overview && overview.sites.length === 0" />
  <section
    v-else
    class="page"
  >
    <h1>{{ t('overview.title') }}</h1>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <template v-if="overview">
      <ul
        v-if="overview.notes.length"
        class="notices"
        :aria-label="t('notes.title')"
      >
        <li
          v-for="(n, i) in overview.notes"
          :key="i"
          class="banner warn"
        >
          <AppIcon name="warn" /> {{ noteText(n, t, te) }}
        </li>
      </ul>
      <SiteCards
        :cards="overview.sites"
        :without-site="overview.without_site"
      />
      <p class="more">
        <RouterLink to="/hosts">
          {{ t('overview.allHosts') }}
        </RouterLink>
        <template v-if="overview.machines">
          ·
          <RouterLink to="/machines">
            {{ t('overview.allMachines', { count: overview.machines }) }}
          </RouterLink>
        </template>
      </p>
    </template>
  </section>
</template>
