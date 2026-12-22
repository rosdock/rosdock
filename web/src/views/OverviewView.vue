<script setup lang="ts">
// Start page (prompt 9, D-99): with sites a card per site, problems first, and a card for
// the hosts without site; without sites it is the host list (1.9), at its own address, unless
// there are open tasks: the host list shows none (D-173), so the start page stays for them.
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { debounce } from '../agents'
import OpenTasks from '../components/OpenTasks.vue'
import SiteCards from '../components/SiteCards.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { listTasks } from '../tasks'
import { getOverview, noteText, noteTone, type Overview } from '../view'

const { t, te, locale } = useText()
const router = useRouter()
const overview = ref<Overview | null>(null)
const error = ref<unknown>(null)

/** hasOpenTasks: whether a task is open; without tasks or when they cannot be read, none. */
async function hasOpenTasks(): Promise<boolean> {
  try {
    const p = await listTasks()
    return Array.isArray(p.tasks) && p.tasks.some((x) => x.status === 'open')
  } catch {
    return false
  }
}

async function load() {
  try {
    const o = await getOverview()
    if (o.sites.length === 0 && !(await hasOpenTasks())) {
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
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  offs.push(on('host', later), on('findings', later), on('updates', later))
})
onBeforeUnmount(() => offs.forEach((off) => off()))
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
      <OpenTasks />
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
