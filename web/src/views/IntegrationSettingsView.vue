<script setup lang="ts">
// Settings "Integrations" (D-147): which services rosdock understands by their labels, each
// switched on or off for all hosts. The key integrations of /_rosdock.yml; every save is a
// commit and an entry in the log (D-92).
import { computed, onMounted, reactive, ref } from 'vue'
import DNSCheckSettings from '../components/DNSCheckSettings.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiExternalLink from '../components/ui/UiExternalLink.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiSwitch from '../components/ui/UiSwitch.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getIntegrations, guides, INTEGRATIONS, putIntegrations, type Integration, type IntegrationsPage } from '../integrations'

const { t, te, locale } = useText()
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }, { label: t('integrationSettings.title') }])
const loaded = ref<IntegrationsPage | null>(null)
const form = reactive<Record<Integration, boolean>>({ sablier: true, dnsweaver: true })
const state = reactive<{ busy: boolean; error: unknown; saved: boolean }>({ busy: false, error: null, saved: false })
const changed = computed(() => INTEGRATIONS.some((k) => loaded.value?.[k] !== form[k]))

async function load() {
  loaded.value = await getIntegrations()
  for (const k of INTEGRATIONS) {
    form[k] = loaded.value[k]
  }
}
onMounted(async () => {
  try {
    await load()
  } catch (e) {
    state.error = e
  }
})

async function save() {
  Object.assign(state, { busy: true, error: null, saved: false })
  try {
    await putIntegrations({ ...form })
    await load()
    state.saved = true
  } catch (e) {
    state.error = e
  } finally {
    state.busy = false
  }
}
// What the switch does and, where some hosts set it on their own, how many (D-158).
function meta(k: Integration): string {
  const page = loaded.value
  const base = page?.[k] ? t('integrationSettings.used', { count: page.hosts[k] }) : t('integrationSettings.off')
  return page?.own?.[k] ? `${base} · ${t('integrationSettings.own', { count: page.own[k] })}` : base
}
</script>

<template>
  <section class="page integration-settings">
    <UiPageHeader
      :title="t('integrationSettings.title')"
      :path="path"
    >
      {{ t('integrationSettings.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="loaded?.problem"
      tone="warn"
    >
      {{ t('agents.settingsProblem', { path: loaded.problem.path, message: loaded.problem.message }) }}
    </UiNotice>
    <!-- The form exists only with its values and its submit button, never empty while loading (wcag/h32). -->
    <form
      v-if="loaded"
      class="integrations"
      novalidate
      @submit.prevent="save"
    >
      <UiBox
        v-for="k in INTEGRATIONS"
        :key="k"
        :title="t(`integrationSettings.${k}.title`)"
        :meta="meta(k)"
      >
        <div class="integrations-box">
          <p class="integrations-text">
            {{ t(`integrationSettings.${k}.text`) }}
          </p>
          <UiSwitch
            v-model="form[k]"
            :label="t('integrationSettings.on')"
            :tip="t(form[k] ? 'integrationSettings.turnOff' : 'integrationSettings.turnOn', { integration: t(`integrationSettings.${k}.title`) })"
            :hint="t(`integrationSettings.${k}.hint`)"
          />
          <p class="integrations-text">
            <UiExternalLink
              :href="guides[k]"
              :new-tab="t('common.newTab')"
            >
              {{ t('integrationSettings.guide', { name: t(`integrationSettings.${k}.title`) }) }}
            </UiExternalLink>
          </p>
        </div>
      </UiBox>
      <UiNotice
        v-if="state.error"
        tone="error"
        role="alert"
      >
        {{ errorText(state.error, t, te, locale) }}
      </UiNotice>
      <UiNotice
        v-if="state.saved && !changed"
        tone="ok"
        role="status"
      >
        {{ t('integrationSettings.saved') }}
      </UiNotice>
      <div>
        <UiButton
          variant="primary"
          type="submit"
          :busy="state.busy"
          :disabled="!changed"
        >
          {{ t('integrationSettings.save') }}
        </UiButton>
      </div>
    </form>
    <DNSCheckSettings
      v-if="loaded"
      :dnsweaver="loaded.dnsweaver"
    />
    <p
      v-else-if="!state.error"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
    <UiNotice
      v-else
      tone="error"
      role="alert"
    >
      {{ errorText(state.error, t, te, locale) }}
    </UiNotice>
  </section>
</template>

<style scoped>
.integration-settings,
.integrations,
.integrations-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.integrations-box {
  gap: var(--space-3);
  max-width: 48rem;
}

.integrations-text {
  margin: 0;
}
</style>
