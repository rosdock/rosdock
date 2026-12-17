<script setup lang="ts">
// Frame of every page after the login (prompt 9, D-108). Top bar: signet and name, the search,
// the button for time zone and language, signing out. Navigation at the side from 640 px on,
// foldable below 1024 px; below 640 px a bar at the bottom with four areas and "More".
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { connect, disconnect, live } from '../events'
import { formatNumber } from '../format'
import { areas, current, type NavArea } from '../nav'
import { loadSession, logout, session } from '../session'
import AppIcon from './AppIcon.vue'
import SearchDialog from './SearchDialog.vue'
import ZoneMenu from './ZoneMenu.vue'
import UiButton from './ui/UiButton.vue'
import UiNotice from './ui/UiNotice.vue'
import signet from '../assets/signet.svg'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const id = useId()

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

interface Badge {
  count: number
  text: string
  tone: 'warn' | 'error'
}

/** badge is the number at an area: something there wants attention. */
function badge(a: NavArea): Badge | undefined {
  const n = { '/agents': live.unreachable, '/repo': live.pending, '/audit': live.errors, '/findings': live.findings, '/updates': live.updates }[a.to] ?? 0
  if (!n) {
    return undefined
  }
  switch (a.to) {
    case '/agents':
      return { count: n, text: t('nav.unreachable', { count: n }), tone: 'warn' }
    case '/repo':
      return { count: n, text: t('nav.pending', { count: n }), tone: 'warn' }
    case '/findings':
      return { count: n, text: t('nav.findingErrors', { count: n }), tone: 'error' }
    case '/updates':
      return { count: n, text: t('nav.updatesWaiting', { count: n }), tone: 'warn' }
    default:
      return { count: n, text: t('nav.errors', { count: n }), tone: 'error' }
  }
}

const items = computed(() =>
  areas.map((a) => ({ ...a, text: t(`nav.${a.label}`), here: current(route.path, a), badge: badge(a) })),
)
const moreItems = computed(() => items.value.filter((i) => i.more))
/** A number at an area under "More" also stands at "More" (D-108). */
const moreCount = computed(() => moreItems.value.reduce((n, i) => n + (i.badge?.count ?? 0), 0))
const moreHere = computed(() => moreItems.value.some((i) => i.here))
/** Read out when it changes: what the numbers at the navigation say. */
const notices = computed(() =>
  items.value
    .flatMap((i) => (i.badge ? [i.badge.text] : []))
    .join('. '),
)

const moreOpen = ref(false)
const moreRoot = ref<HTMLElement | null>(null)
const moreButton = ref<HTMLButtonElement | null>(null)
function outside(e: PointerEvent) {
  if (moreRoot.value && !moreRoot.value.contains(e.target as Node)) {
    moreOpen.value = false
  }
}
function moreKey(e: KeyboardEvent) {
  if (e.key === 'Escape' && moreOpen.value) {
    moreOpen.value = false
    moreButton.value?.focus()
  }
}
function moreLeave(e: FocusEvent) {
  if (moreRoot.value && !moreRoot.value.contains(e.relatedTarget as Node | null)) {
    moreOpen.value = false
  }
}
watch(moreOpen, (now) => (now ? document.addEventListener('pointerdown', outside) : document.removeEventListener('pointerdown', outside)))
watch(() => route.fullPath, () => (moreOpen.value = false))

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
onBeforeUnmount(() => {
  disconnect()
  document.removeEventListener('pointerdown', outside)
})

// signOut ends the session in rosdock. In mode proxy it then opens the sign-out address of
// the login proxy (D-111); without that step the proxy would start a new session at once.
async function signOut() {
  const proxyLogout = session.info?.mode === 'proxy' ? session.info.logout_url : undefined
  disconnect()
  try {
    await logout()
  } finally {
    if (proxyLogout) {
      window.location.assign(proxyLogout)
    } else {
      await router.push({ name: 'login' })
    }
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
      <UiButton
        class="fold"
        variant="quiet"
        icon="menu"
        :label="folded ? t('nav.expand') : t('nav.collapse')"
        :aria-expanded="!folded"
        aria-controls="nav"
        @click="toggle"
      />
      <RouterLink
        to="/"
        class="brand"
      >
        <img
          :src="signet"
          alt=""
          width="28"
          height="28"
        >
        <span class="brand-name">{{ t('app.name') }}</span>
      </RouterLink>
      <div class="topbar-end">
        <SearchDialog />
        <ZoneMenu />
        <span
          v-if="session.info?.mode === 'proxy'"
          class="actor"
          :title="t('header.proxyHint', { actor: session.info.actor })"
        >{{ session.info.actor }}</span>
        <!-- Only the symbol, also on wide screens: the word is its name and its tooltip (issue #60). -->
        <UiButton
          v-if="session.info?.mode === 'password' || session.info?.logout_url"
          variant="quiet"
          icon="logout"
          :label="t('header.logout')"
          @click="signOut"
        />
      </div>
    </header>
    <UiNotice
      v-if="session.info?.debug"
      class="debug"
      tone="warn"
      role="status"
    >
      {{ t('debug.active') }}
    </UiNotice>
    <nav
      id="nav"
      class="nav"
      :aria-label="t('nav.label')"
    >
      <RouterLink
        v-for="item in items"
        :key="item.to"
        v-slot="{ href, navigate }"
        :to="item.to"
        custom
      >
        <a
          :href="href"
          class="nav-item"
          :class="{ 'nav-more-area': item.more }"
          :aria-current="item.here"
          :title="folded ? item.text : undefined"
          @click="navigate"
        >
          <AppIcon :name="item.icon" />
          <span class="nav-label">{{ item.text }}</span>
          <template v-if="item.badge">
            <span
              class="nav-badge"
              :class="`nav-badge-${item.badge.tone}`"
              aria-hidden="true"
            >{{ formatNumber(item.badge.count, locale) }}</span>
            <span class="visually-hidden">, {{ item.badge.text }}</span>
          </template>
        </a>
      </RouterLink>
      <div
        ref="moreRoot"
        class="nav-more"
        @keydown="moreKey"
        @focusout="moreLeave"
      >
        <button
          ref="moreButton"
          type="button"
          class="nav-item nav-more-button"
          :class="{ 'is-here': moreHere }"
          :aria-expanded="moreOpen"
          :aria-controls="`${id}-more`"
          @click="moreOpen = !moreOpen"
        >
          <AppIcon name="more" />
          <span class="nav-label">{{ t('nav.more') }}</span>
          <template v-if="moreCount">
            <span
              class="nav-badge nav-badge-warn"
              aria-hidden="true"
            >{{ formatNumber(moreCount, locale) }}</span>
            <span class="visually-hidden">, {{ t('nav.moreBadge', { count: moreCount }) }}</span>
          </template>
        </button>
        <ul
          v-show="moreOpen"
          :id="`${id}-more`"
          class="nav-more-panel"
          tabindex="-1"
        >
          <li
            v-for="item in moreItems"
            :key="item.to"
          >
            <RouterLink
              v-slot="{ href, navigate }"
              :to="item.to"
              custom
            >
              <a
                :href="href"
                class="nav-more-item"
                :aria-current="item.here"
                @click="navigate"
              >
                <AppIcon :name="item.icon" />
                <span>{{ item.text }}</span>
                <template v-if="item.badge">
                  <span
                    class="nav-badge"
                    :class="`nav-badge-${item.badge.tone}`"
                    aria-hidden="true"
                  >{{ formatNumber(item.badge.count, locale) }}</span>
                  <span class="visually-hidden">, {{ item.badge.text }}</span>
                </template>
              </a>
            </RouterLink>
          </li>
        </ul>
      </div>
    </nav>
    <p
      class="visually-hidden"
      role="status"
    >
      {{ notices }}
    </p>
    <main
      id="main"
      class="main"
      tabindex="-1"
    >
      <slot />
    </main>
  </div>
</template>

<style scoped>
.shell {
  min-height: 100vh;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  grid-template-rows: auto auto 1fr auto;
  grid-template-areas: 'top' 'banner' 'main' 'nav';
}

.skip {
  position: absolute;
  left: var(--space-2);
  top: -4rem;
  z-index: 40;
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius);
  background: var(--color-surface);
}

.skip:focus {
  top: var(--space-2);
  box-shadow: var(--shadow-overlay);
}

/* Top bar */
.topbar {
  grid-area: top;
  position: sticky;
  top: 0;
  z-index: 20;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 3.25rem;
  padding: var(--space-1) var(--space-3);
  border-bottom: 1px solid var(--color-line);
  background: var(--color-surface);
}

.topbar .fold {
  display: none;
}

.brand {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-height: var(--control-height);
  min-width: var(--control-min);
  color: var(--color-navy);
  font-family: var(--font-display);
  font-size: var(--text-lg);
  font-weight: var(--weight-strong);
  text-decoration: none;
}

.brand img {
  flex: none;
}

.topbar-end {
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2);
  min-width: 0;
}

.topbar .actor {
  max-width: 12rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.debug {
  grid-area: banner;
  margin: var(--space-3);
}

/* Navigation: below 640 px a bar at the bottom */
.nav {
  grid-area: nav;
  position: sticky;
  bottom: 0;
  z-index: 20;
  display: flex;
  border-top: 1px solid var(--color-line);
  background: var(--color-surface);
  padding-bottom: env(safe-area-inset-bottom);
}

.nav-item {
  position: relative;
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 0.125rem;
  min-width: 0;
  min-height: 3.5rem;
  margin: 0;
  padding: var(--space-1) 0.125rem;
  border: 0;
  border-radius: 0;
  background: transparent;
  color: var(--color-text-muted);
  font: inherit;
  font-size: var(--text-xs);
  font-weight: var(--weight-medium);
  text-decoration: none;
  cursor: pointer;
}

.nav-item[aria-current],
.nav-item.is-here {
  color: var(--color-navy);
  font-weight: var(--weight-strong);
}

.nav-item[aria-current] .icon,
.nav-item.is-here .icon {
  color: var(--color-navy);
}

.nav-label {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.15;
}

.nav-more-area {
  display: none;
}

.nav-badge {
  min-width: 1.25rem;
  padding: 0 var(--space-1);
  border-radius: var(--radius-full);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  line-height: 1.25rem;
  text-align: center;
}

.nav-item .nav-badge {
  position: absolute;
  top: var(--space-1);
  left: calc(50% + 0.375rem);
}

.nav-badge-warn {
  background: var(--color-amber);
  color: var(--color-navy-dark);
}

.nav-badge-error {
  background: var(--color-red-text);
  color: var(--color-text-on-fill);
}

.nav-more {
  position: relative;
  display: flex;
  flex: 1 1 0;
  min-width: 0;
}

.nav-more-panel {
  position: absolute;
  right: var(--space-2);
  bottom: calc(100% + var(--space-2));
  width: min(16rem, calc(100vw - 2 * var(--space-2)));
  margin: 0;
  padding: var(--space-2);
  list-style: none;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  box-shadow: var(--shadow-overlay);
}

.nav-more-panel:focus {
  outline: none;
}

.nav-more-item {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  min-height: var(--control-height);
  padding: 0 var(--space-3);
  border-radius: var(--radius);
  color: var(--color-text);
  text-decoration: none;
}

.nav-more-item[aria-current] {
  background: var(--color-navy-selected);
  color: var(--color-navy);
  font-weight: var(--weight-strong);
}

.nav-more-item .nav-badge {
  margin-left: auto;
}

.main {
  grid-area: main;
  min-width: 0;
  padding: var(--space-4) var(--space-3) var(--space-6);
}

.main:focus {
  outline: none;
}

@media (max-width: 479.98px) {
  /* The name of the app is read out but not shown: the top bar holds the rest. */
  .brand-name {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
}

@media (min-width: 640px) {
  .shell {
    grid-template-columns: var(--layout-nav-width) minmax(0, 1fr);
    grid-template-rows: auto auto 1fr;
    grid-template-areas: 'top top' 'banner banner' 'nav main';
  }

  .shell.folded {
    grid-template-columns: 4rem minmax(0, 1fr);
  }

  .topbar {
    gap: var(--space-3);
    padding: var(--space-1) var(--space-5);
  }

  .topbar .fold {
    display: inline-flex;
  }

  .nav {
    position: sticky;
    top: 3.25rem;
    bottom: auto;
    align-self: start;
    flex-direction: column;
    gap: 0.125rem;
    padding: var(--space-3) var(--space-2);
    border-top: 0;
    background: transparent;
  }

  .nav-item,
  .nav-more-area {
    display: flex;
    flex: none;
    flex-direction: row;
    justify-content: flex-start;
    gap: var(--space-3);
    min-height: var(--control-height);
    padding: 0 var(--space-3);
    border-radius: var(--radius);
    color: var(--color-text-muted);
    font-size: var(--text-md);
  }

  .nav-item:hover {
    background: var(--color-navy-tint);
    color: var(--color-navy);
  }

  .nav-item[aria-current] {
    background: var(--color-navy-selected);
  }

  .nav-item .nav-badge {
    position: static;
    margin-left: auto;
  }

  .nav-more {
    display: none;
  }

  .folded .nav-label {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }

  .folded .nav-item {
    justify-content: center;
    padding: 0;
  }

  .folded .nav-item .nav-badge {
    position: absolute;
    top: -0.25rem;
    left: 1.75rem;
  }

  .main {
    padding: var(--space-4) var(--space-5) var(--space-8) var(--space-2);
  }
}

@media (min-width: 1024px) {
  .shell,
  .shell.folded {
    grid-template-columns: var(--layout-nav-width) minmax(0, 1fr);
  }

  .topbar .fold {
    display: none;
  }

  .folded .nav-label {
    position: static;
    width: auto;
    height: auto;
    clip-path: none;
  }

  .folded .nav-item {
    justify-content: flex-start;
    padding: 0 var(--space-3);
  }

  .folded .nav-item .nav-badge {
    position: static;
    margin-left: auto;
  }
}
</style>
