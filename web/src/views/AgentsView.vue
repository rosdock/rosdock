<script setup lang="ts">
// Agents (prompt 6.12, 6.23): unreachable ones first and red, muted ones grey; create an
// agent with an invite. Sites appear only when there are any (prompt 1.9). An agent that never
// reported waits to be set up and is no problem (D-110).
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { createAgent, debounce, listAgents, muted, splitURLs, tone, type AgentList, type Invite } from '../agents'
import InviteResult from '../components/InviteResult.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiEmpty from '../components/ui/UiEmpty.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText } from '../format'
import { zoneOf } from '../hosts'
import { useText } from '../i18n'
import { lowercase } from '../input'
import { RouterLink } from 'vue-router'

type Row = AgentList['agents'][number]

const { t, te, locale } = useText()
const data = ref<AgentList | null>(null)
const error = ref<unknown>(null)
const id = useId()

async function load() {
  try {
    data.value = await listAgents()
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('agent', later)
})
onBeforeUnmount(() => off?.())

const tones: Record<ReturnType<typeof tone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
const countTones: Record<string, Tone> = {
  unreachable: 'error',
  delayed: 'warn',
  docker_missing: 'warn',
  connected: 'ok',
  muted: 'quiet',
  never: 'quiet',
  revoked: 'quiet',
}
const hasSites = computed(() => (data.value?.sites.length ?? 0) > 0 || (data.value?.agents ?? []).some((a) => a.site))
const summary = computed(() => {
  const c = data.value?.counts ?? {}
  return Object.keys(countTones)
    .filter((k) => (c[k] ?? 0) > 0)
    .map((k) => ({ key: k, tone: countTones[k] ?? 'quiet', text: t(`agents.counts.${k}`, { count: c[k] ?? 0 }) }))
})
const columns = computed<Column[]>(() => [
  { key: 'name', label: t('agents.name') },
  ...(hasSites.value ? [{ key: 'site', label: t('agents.site') }] : []),
  { key: 'status', label: t('agents.status') },
  { key: 'last_contact', label: t('agents.lastContact') },
  { key: 'version', label: t('agents.version'), mono: true },
])
const rows = computed(() => (data.value?.agents ?? []).map((a) => ({ ...a, site: a.site || null, version: a.version ? `${a.version} (${a.platform ?? ''})` : null })))
function rowTone(a: Pick<Row, 'reach' | 'muted'>): 'warn' | 'error' | undefined {
  const tn = tone(a)
  return tn === 'error' || tn === 'warn' ? tn : undefined
}

function state(a: Pick<Row, 'reach' | 'muted'>): string {
  return muted(a) && a.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${a.reach}`)
}

// Creating an agent.
const dialog = ref<DialogHandle>()
const name = ref('')
const site = ref('')
const urls = ref('')
const busy = ref(false)
const formError = ref('')
const invite = ref<Invite | null>(null)

function openCreate() {
  name.value = ''
  site.value = ''
  urls.value = (data.value?.default_urls ?? []).join('\n')
  formError.value = ''
  invite.value = null
  dialog.value?.open()
}

async function submit() {
  busy.value = true
  formError.value = ''
  try {
    invite.value = await createAgent(name.value.trim(), site.value.trim(), splitURLs(urls.value))
    void load()
  } catch (e) {
    formError.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}

function closeDialog() {
  dialog.value?.close()
  invite.value = null
}
</script>

<template>
  <section class="page agents">
    <UiPageHeader :title="t('agents.title')">
      {{ t('agents.intro') }}
      <template #actions>
        <UiButton
          variant="primary"
          icon="plus"
          @click="openCreate"
        >
          {{ t('agents.create') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <p
      v-if="!data && !error"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
    <template v-if="data">
      <UiNotice
        v-for="p in data.settings_problems"
        :key="p.path"
        tone="warn"
      >
        {{ t('agents.settingsProblem', { path: p.path, message: p.message }) }}
      </UiNotice>
      <UiEmpty
        v-if="!data.agents.length"
        icon="server"
        :title="t('agents.emptyTitle')"
      >
        {{ t('agents.empty') }}
      </UiEmpty>
      <UiBox
        v-else
        flush
      >
        <div
          v-if="summary.length"
          class="agents-summary"
        >
          <UiBadge
            v-for="s in summary"
            :key="s.key"
            :tone="s.tone"
            :label="s.text"
          />
        </div>
        <UiTable
          :columns="columns"
          :rows="rows"
          :row-key="(a) => a.name"
          :row-tone="rowTone"
          :caption="t('agents.title')"
        >
          <template #cell-name="{ row }">
            <RouterLink :to="`/agents/${encodeURIComponent(row.name)}`">
              {{ row.name }}
            </RouterLink>
            <UiBadge
              v-if="row.security_warning"
              tone="error"
              variant="plain"
              :label="t('agents.securityWarning')"
            />
          </template>
          <template #cell-status="{ row }">
            <UiBadge
              :tone="tones[tone(row)]"
              variant="plain"
              :label="state(row)"
            />
            <span
              v-if="row.reach === 'unreachable' && row.last_contact"
              class="quiet"
            > {{ t('agents.since') }} <TimeText
              :iso="row.last_contact"
              :host="zoneOf(row)"
              :relative="false"
              :icon="false"
            /></span>
          </template>
          <template #cell-last_contact="{ row }">
            <TimeText
              :iso="row.last_contact"
              :host="zoneOf(row)"
            />
          </template>
        </UiTable>
      </UiBox>
      <p class="quiet agents-key">
        {{ t('agents.serverKey') }}
        <code>{{ data.server_fingerprint }}</code>
      </p>
    </template>

    <UiDialog
      ref="dialog"
      :title="invite ? t('invite.title') : t('agents.create')"
      :wide="!!invite"
      @close="closeDialog"
    >
      <InviteResult
        v-if="invite"
        :invite="invite"
      />
      <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
      <form
        v-else
        :id="`${id}-form`"
        class="agents-form"
        @submit.prevent="submit"
      >
        <UiTextField
          v-model="name"
          :label="t('agents.name')"
          :placeholder="t('agents.namePlaceholder')"
          :hint="t('agents.nameHint')"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          required
          @input="name = lowercase($event, name)"
        />
        <UiTextField
          v-model="site"
          :label="t('agents.siteOptional')"
          :list="`${id}-sites`"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          @input="site = lowercase($event, site)"
        />
        <datalist :id="`${id}-sites`">
          <option
            v-for="s in data?.sites ?? []"
            :key="s"
            :value="s"
          />
        </datalist>
        <UiTextArea
          v-model="urls"
          :label="t('invite.addresses')"
          :hint="t('agents.urlsHint')"
          spellcheck="false"
          required
          mono
        />
        <UiNotice
          v-if="formError"
          tone="error"
          role="alert"
        >
          {{ formError }}
        </UiNotice>
      </form>
      <template #actions>
        <UiButton
          v-if="invite"
          variant="primary"
          @click="closeDialog"
        >
          {{ t('common.close') }}
        </UiButton>
        <template v-else>
          <UiButton
            variant="quiet"
            @click="closeDialog"
          >
            {{ t('common.cancel') }}
          </UiButton>
          <UiButton
            variant="primary"
            type="submit"
            :form="`${id}-form`"
            :busy="busy"
          >
            {{ t('agents.createSubmit') }}
          </UiButton>
        </template>
      </template>
    </UiDialog>
  </section>
</template>

<style scoped>
.agents {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.agents-summary {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
}

.agents-key code {
  overflow-wrap: anywhere;
}

.agents-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}
</style>
