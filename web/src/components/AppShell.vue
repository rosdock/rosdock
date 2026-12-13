<script setup lang="ts">
// Frame of every page after the login (prompt 9): a side bar from 640 px on, which can be
// folded below 1024 px, and a bar at the bottom on narrow screens.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { connect, disconnect, live } from '../events'
import { formatNumber } from '../format'
import { loadSession, logout, session } from '../session'
import AppIcon, { type IconName } from './AppIcon.vue'
import LanguageSelect from './LanguageSelect.vue'
import SearchDialog from './SearchDialog.vue'
import TimeZoneSelect from './TimeZoneSelect.vue'
import signet from '../assets/signet.svg'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()

const FOLDED = 'rosdock.nav.folded'
const folded = ref(readFolded())
function readFolded(): boolean {
  try {
    return localStorage.getItem(FOLDED) === '1'
  } catch {
    return false
  }
}
function toggle() {
  folded.value = !folded.value
  try {
    localStorage.setItem(FOLDED, folded.value ? '1' : '0')
  } catch {
    // storage blocked: the choice lasts until the page is closed
  }
}

const items = computed<{ to: string; label: string; icon: IconName; badge?: number; badgeText?: string }[]>(() => [
  { to: '/', label: t('nav.overview'), icon: 'home' },
  { to: '/hosts', label: t('nav.hosts'), icon: 'box' },
  { to: '/machines', label: t('nav.machines'), icon: 'machine' },
  { to: '/agents', label: t('nav.agents'), icon: 'server', badge: live.unreachable, badgeText: t('nav.unreachable', { count: live.unreachable }) },
  { to: '/repo', label: t('nav.repo'), icon: 'git', badge: live.pending, badgeText: t('nav.pending', { count: live.pending }) },
  { to: '/tokens', label: t('nav.tokens'), icon: 'key' },
  { to: '/audit', label: t('nav.audit'), icon: 'list', badge: live.errors, badgeText: t('nav.errors', { count: live.errors }) },
  { to: '/settings', label: t('nav.settings'), icon: 'settings' },
])

// The stream follows the visible page. A refused stream means the session may have ended.
watch(
  () => route.meta.topics,
  (topics) =>
    connect(topics ?? [], async () => {
      try {
        if (await loadSession()) {
          return true
        }
        await router.push({ name: 'login' })
        return false
      } catch {
        return true
      }
    }),
  { immediate: true },
)
onBeforeUnmount(disconnect)

async function signOut() {
  disconnect()
  try {
    await logout()
  } finally {
    await router.push({ name: 'login' })
  }
}
</script>

<template>
  <div
    class="shell"
    :class="{ folded }"
  >
    <a
      class="skip"
      href="#main"
    >{{ t('app.skip') }}</a>
    <header class="topbar">
      <button
        type="button"
        class="icon-button fold"
        :aria-expanded="!folded"
        aria-controls="nav"
        :aria-label="folded ? t('nav.expand') : t('nav.collapse')"
        @click="toggle"
      >
        <AppIcon name="menu" />
      </button>
      <RouterLink
        to="/"
        class="brand"
      >
        <img
          :src="signet"
          alt=""
          width="40"
          height="40"
        >
        <span>{{ t('app.name') }}</span>
      </RouterLink>
      <div class="topbar-end">
        <SearchDialog />
        <TimeZoneSelect />
        <LanguageSelect />
        <template v-if="session.info?.mode === 'password'">
          <button
            type="button"
            class="icon-button"
            :aria-label="t('header.logout')"
            :title="t('header.logout')"
            @click="signOut"
          >
            <AppIcon name="logout" />
          </button>
        </template>
        <span
          v-else-if="session.info"
          class="actor"
          :title="t('header.proxyHint', { actor: session.info.actor })"
        >{{ session.info.actor }}</span>
      </div>
    </header>
    <p
      v-if="session.info?.debug"
      class="banner warn"
      role="status"
    >
      <AppIcon name="warn" /> {{ t('debug.active') }}
    </p>
    <nav
      id="nav"
      class="nav"
      :aria-label="t('nav.label')"
    >
      <RouterLink
        v-for="item in items"
        :key="item.to"
        :to="item.to"
        class="nav-item"
      >
        <AppIcon :name="item.icon" />
        <span class="nav-label">{{ item.label }}</span>
        <span
          v-if="item.badge"
          class="badge"
          role="status"
          :aria-label="item.badgeText"
          :title="item.badgeText"
        >{{ formatNumber(item.badge, locale) }}</span>
      </RouterLink>
    </nav>
    <main
      id="main"
      class="main"
      tabindex="-1"
    >
      <slot />
    </main>
  </div>
</template>
