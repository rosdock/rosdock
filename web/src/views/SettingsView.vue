<script setup lang="ts">
// Settings (architecture 7.2): the effective configuration and where each value comes from.
// Values needed at start come from environment variables (prompt 4.4); this page shows them
// and never a secret. Everything else is set in the web interface or in /_rosdock.yml (D-92),
// linked from here.
import { computed, onMounted, ref } from 'vue'
import { get } from '../api'
import AppIcon from '../components/AppIcon.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { errorText } from '../format'
import { session } from '../session'
import { useText } from '../i18n'
import { RouterLink } from 'vue-router'

interface Setting {
  name: string
  area: string
  value: string
  source: 'default' | 'env' | 'file' | 'unset'
  secret: boolean
  description: Record<string, string>
}
interface Notice {
  code: string
  params: Record<string, string>
}
interface SettingsPage {
  settings: Setting[]
  notices: Notice[]
  debug: boolean
}

const { t, te, locale } = useText()
const page = ref<SettingsPage | null>(null)
const error = ref<unknown>(null)

onMounted(async () => {
  try {
    page.value = await get<SettingsPage>('/api/settings')
  } catch (e) {
    error.value = e
  }
})

const areas = computed(() => {
  const out = new Map<string, Setting[]>()
  for (const s of page.value?.settings ?? []) {
    out.set(s.area, [...(out.get(s.area) ?? []), s])
  }
  return [...out.entries()]
})

// The same columns in every area, whatever each table holds (A3: fixed columns, no break
// inside a word).
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('settings.name'), wrap: true },
  { key: 'value', label: t('settings.value'), wrap: true, width: '28%' },
  { key: 'source', label: t('settings.source'), width: '9.5rem' },
])

function noticeText(n: Notice): string {
  const key = `notices.${n.code}`
  return te(key) ? t(key, n.params) : t('notices.unknown', { code: n.code })
}

function areaName(area: string): string {
  const key = `settings.areas.${area}`
  return te(key) ? t(key) : area
}

// The descriptions are written for the documentation, with `code` in backticks.
function description(s: Setting): string {
  return (s.description[locale.value] ?? s.description.en ?? '').replaceAll('`', '')
}
</script>

<template>
  <section class="page settings">
    <UiPageHeader :title="t('settings.title')">
      {{ t('settings.intro') }}
    </UiPageHeader>
    <nav
      class="settings-links"
      :aria-label="t('settings.pages')"
    >
      <RouterLink
        to="/settings/ip-plan"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="network" /></span>
        <span class="settings-link-text">
          <strong>{{ t('ipSettings.title') }}</strong>
          <span class="settings-link-hint">{{ t('ipSettings.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
      <RouterLink
        to="/settings/routes"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="globe" /></span>
        <span class="settings-link-text">
          <strong>{{ t('routeSettings.title') }}</strong>
          <span class="settings-link-hint">{{ t('routeSettings.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
      <RouterLink
        to="/settings/thresholds"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="warn" /></span>
        <span class="settings-link-text">
          <strong>{{ t('thresholdSettings.title') }}</strong>
          <span class="settings-link-hint">{{ t('thresholdSettings.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
      <RouterLink
        to="/settings/watch"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="eye" /></span>
        <span class="settings-link-text">
          <strong>{{ t('watchSettings.title') }}</strong>
          <span class="settings-link-hint">{{ t('watchSettings.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
      <RouterLink
        to="/settings/registries"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="cloud" /></span>
        <span class="settings-link-text">
          <strong>{{ t('registrySettings.title') }}</strong>
          <span class="settings-link-hint">{{ t('registrySettings.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
      <RouterLink
        to="/settings/encryption"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="lock" /></span>
        <span class="settings-link-text">
          <strong>{{ t('encryption.title') }}</strong>
          <span class="settings-link-hint">{{ t('encryption.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
      <RouterLink
        to="/settings/integrations"
        class="settings-link"
      >
        <span class="settings-link-icon"><AppIcon name="layers" /></span>
        <span class="settings-link-text">
          <strong>{{ t('integrationSettings.title') }}</strong>
          <span class="settings-link-hint">{{ t('integrationSettings.linkHint') }}</span>
        </span>
        <AppIcon
          name="chevronRight"
          class="settings-link-arrow"
        />
      </RouterLink>
    </nav>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <p
      v-if="!page && !error"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
    <template v-if="page">
      <ul
        v-if="page.notices.length"
        class="settings-notices"
        :aria-label="t('settings.notices')"
      >
        <li
          v-for="(n, i) in page.notices"
          :key="i"
        >
          <UiNotice tone="warn">
            {{ noticeText(n) }}
          </UiNotice>
        </li>
      </ul>
      <UiNotice v-if="session.info?.mode === 'proxy'">
        {{ t('header.proxyHint', { actor: session.info.actor }) }}
        <template v-if="!session.info.logout_url">
          {{ t('header.proxyNoLogout') }}
        </template>
      </UiNotice>
      <p class="quiet settings-version">
        {{ t('settings.version', { version: session.info?.version ?? '', commit: session.info?.commit ?? '' }) }}
      </p>
      <UiBox
        v-for="[area, list] in areas"
        :key="area"
        :title="areaName(area)"
        flush
      >
        <UiTable
          :columns="columns"
          :rows="list"
          :row-key="(s) => s.name"
          :caption="areaName(area)"
          fixed
        >
          <template #cell-name="{ row }">
            <span class="settings-variable">
              <code>{{ row.name }}</code>
              <span class="settings-description">{{ description(row) }}</span>
            </span>
          </template>
          <template #cell-value="{ row }">
            <code v-if="row.value">{{ row.value }}</code>
            <span
              v-else
              class="quiet"
            >{{ t('settings.unset') }}</span>
          </template>
          <template #cell-source="{ row }">
            {{ t(`settings.sources.${row.source}`) }}
          </template>
        </UiTable>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.settings-links {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 20rem), 1fr));
  gap: var(--space-3);
}

/* A page of further settings: a card that is a link as a whole. */
.settings-link {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
  color: var(--color-text);
  text-decoration: none;
}

.settings-link:hover {
  border-color: var(--color-navy);
}

.settings-link:hover strong {
  color: var(--color-navy);
  text-decoration: underline;
}

.settings-link-icon {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: var(--radius);
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.settings-link-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;
}

.settings-link-hint {
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.settings-link-arrow {
  flex: none;
  color: var(--color-text-muted);
}

.settings-notices {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.settings-version {
  margin: 0;
}

.settings-variable {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

/* The description below the name, also in the title of a card on phones. */
.settings-description {
  font-family: var(--font-sans);
  font-size: var(--text-sm);
  font-weight: var(--weight-normal);
  color: var(--color-text-muted);
}
</style>
