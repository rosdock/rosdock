<script setup lang="ts">
// Settings (architecture 7.2): the effective configuration and where each value comes from.
// Values needed at start come from environment variables (prompt 4.4); this page shows them
// and never a secret. Everything else is set in the web interface or in /_rosdock.yml (D-92),
// linked from here.
import { computed, onMounted, ref } from 'vue'
import { get } from '../api'
import AppIcon from '../components/AppIcon.vue'
import { errorText } from '../format'
import { session } from '../session'
import { useText } from '../i18n'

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
  <section class="page">
    <h1>{{ t('settings.title') }}</h1>
    <p class="muted">
      {{ t('settings.intro') }}
    </p>
    <nav
      class="settings-links"
      :aria-label="t('settings.pages')"
    >
      <RouterLink
        to="/settings/ip-plan"
        class="card settings-link"
      >
        <strong>{{ t('ipSettings.title') }}</strong>
        <span class="muted">{{ t('ipSettings.linkHint') }}</span>
      </RouterLink>
    </nav>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <p
      v-if="!page && !error"
      class="muted"
    >
      {{ t('common.loading') }}
    </p>
    <template v-if="page">
      <ul
        v-if="page.notices.length"
        class="notices"
        :aria-label="t('settings.notices')"
      >
        <li
          v-for="(n, i) in page.notices"
          :key="i"
          class="banner warn"
        >
          <AppIcon name="warn" /> {{ noticeText(n) }}
        </li>
      </ul>
      <p
        v-if="session.info?.mode === 'proxy'"
        class="banner info"
      >
        <AppIcon name="info" /> {{ t('header.proxyHint', { actor: session.info.actor }) }}
      </p>
      <p class="muted">
        {{ t('settings.version', { version: session.info?.version ?? '', commit: session.info?.commit ?? '' }) }}
      </p>
      <section
        v-for="[area, list] in areas"
        :key="area"
        class="settings-area"
      >
        <h2>{{ areaName(area) }}</h2>
        <table class="table settings-table">
          <thead>
            <tr>
              <th scope="col">
                {{ t('settings.name') }}
              </th>
              <th scope="col">
                {{ t('settings.value') }}
              </th>
              <th scope="col">
                {{ t('settings.source') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="s in list"
              :key="s.name"
            >
              <th
                scope="row"
                :data-label="t('settings.name')"
              >
                <code>{{ s.name }}</code>
                <span class="description">{{ description(s) }}</span>
              </th>
              <td :data-label="t('settings.value')">
                <code v-if="s.value">{{ s.value }}</code>
                <span
                  v-else
                  class="muted"
                >{{ t('settings.unset') }}</span>
              </td>
              <td :data-label="t('settings.source')">
                {{ t(`settings.sources.${s.source}`) }}
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </template>
  </section>
</template>
