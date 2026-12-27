<script setup lang="ts">
// Start page (prompt 9, D-99): with sites a card per site, problems first, and a card for
// the hosts without site; without sites it is the host list (1.9), at its own address, unless
// there are open tasks: the host list shows none (D-173), so the start page stays for them.
// The tasks are loaded here once, and again after one was marked done, and handed to OpenTasks.
// It goes to the host list only while nobody leaves it: a click on another area before the
// answer came starts a navigation that the current route does not show yet.
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { isNavigationFailure, NavigationFailureType, onBeforeRouteLeave, RouterLink, useRouter, type RouteLocationNormalized } from 'vue-router'
import { debounce } from '../agents'
import OpenTasks from '../components/OpenTasks.vue'
import SiteCards from '../components/SiteCards.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { listTasks, type TasksPage } from '../tasks'
import { getOverview, noteText, noteTone, type Overview } from '../view'

const { t, te, locale } = useText()
const router = useRouter()
const overview = ref<Overview | null>(null)
const error = ref<unknown>(null)
const tasks = ref<TasksPage | null>(null)

let tasksRead = 0
let leaving = false
/** leavingTo is where the newest way out goes: only its end counts, not that of one it replaced. */
let leavingTo: RouteLocationNormalized | null = null
/** aside is the last answer without sites, kept while the start page goes or is left. */
let aside: Overview | null = null
onBeforeRouteLeave((to) => {
  leaving = true
  leavingTo = to
})
/** stay: the start page is not left after all. It shows the answer put aside, without reading
 *  again or going anywhere. */
function stay() {
  leaving = false
  if (aside) {
    overview.value = aside
    error.value = null
    aside = null
  }
}
// The start page stays when a guard stops the newest way out, also its own way to the host list
// (the guard stops one only when it loads the whole page anew, so going on could loop), when the
// page of the area clicked last cannot load, and when a click on the start page itself replaces
// the way out. Not when a navigation to another area replaces it: that one is still under way,
// and an older way that fails afterwards changes nothing.
const offAfter = router.afterEach((to, _from, failure) => {
  if (!leaving) {
    return
  }
  if (isNavigationFailure(failure, NavigationFailureType.duplicated) || (to === leavingTo && isNavigationFailure(failure, NavigationFailureType.aborted))) {
    stay()
  }
})
// A hook for errors keeps the router from writing them to the console, so it does that itself.
const offError = router.onError((e, to) => {
  console.error(e)
  if (leaving && to === leavingTo) {
    stay()
  }
})

/** loadTasks: the tasks of the repository. When they cannot be read at first there are none,
 *  and the start page shows the hosts without them; later the last list stays. Only the answer
 *  to the newest read counts, as an older one may come last. */
async function loadTasks() {
  const n = ++tasksRead
  try {
    const p = await listTasks()
    if (n === tasksRead) {
      tasks.value = Array.isArray(p.tasks) ? p : null
    }
  } catch {
    // the start page shows the hosts also without the tasks
  }
}
let tasksLoaded: Promise<void> = Promise.resolve()

async function load() {
  try {
    const [o] = await Promise.all([getOverview(), tasksLoaded])
    if (o.sites.length === 0 && !tasks.value?.tasks.some((x) => x.status === 'open')) {
      // Only while the start page is still shown and not being left: an answer may come after
      // leaving it, or while the page of another area loads.
      aside = o
      if (!leaving && router.currentRoute.value.name === 'overview') {
        await router.replace('/hosts')
      }
      return
    }
    aside = null
    overview.value = o
    error.value = null
  } catch (e) {
    // a newer error is not hidden later by an older answer
    aside = null
    error.value = e
  }
}
const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  tasksLoaded = loadTasks()
  void load()
  offs.push(on('host', later), on('findings', later), on('updates', later))
})
onBeforeUnmount(() => {
  offs.forEach((off) => off())
  offAfter()
  offError()
})
</script>

<template>
  <section
    v-if="overview || error"
    class="page overview"
  >
    <UiPageHeader :title="t('overview.title')" />
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="overview">
      <ul
        v-if="overview.notes.length"
        class="overview-notes"
        :aria-label="t('notes.title')"
      >
        <li
          v-for="(n, i) in overview.notes"
          :key="i"
        >
          <UiNotice :tone="noteTone(n)">
            {{ noteText(n, t, te) }}
          </UiNotice>
        </li>
      </ul>
      <OpenTasks
        :page="tasks"
        @changed="loadTasks"
      />
      <SiteCards
        :cards="overview.sites"
        :without-site="overview.without_site"
      />
      <p class="overview-links">
        <RouterLink to="/hosts">
          {{ t('overview.allHosts') }}
        </RouterLink>
        <RouterLink to="/findings">
          {{ t('overview.allFindings') }}
        </RouterLink>
        <RouterLink
          v-if="overview.machines"
          to="/machines"
        >
          {{ t('overview.allMachines', { count: overview.machines }) }}
        </RouterLink>
      </p>
    </template>
  </section>
</template>

<style scoped>
.overview {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.overview-notes {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.overview-links {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-5);
  margin: 0;
}
</style>
