<script setup lang="ts">
// Start page (prompt 9, D-99): with sites a card per site, problems first, and a card for
// the hosts without site; without sites it is the host list (1.9), at its own address.
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { debounce } from '../agents'
import AppIcon from '../components/AppIcon.vue'
import SiteCards from '../components/SiteCards.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getOverview, noteText, type Overview } from '../view'

const { t, te, locale } = useText()
const router = useRouter()
const overview = ref<Overview | null>(null)
const error = ref<unknown>(null)

async function load() {
  try {
    const o = await getOverview()
    if (o.sites.length === 0) {
      // Only while the start page is still shown: an answer may come after leaving it.
      if (router.currentRoute.value.name === 'overview') {
        await router.replace('/hosts')
      }
      return
    }
    overview.value = o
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
  <section
    v-if="overview || error"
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
