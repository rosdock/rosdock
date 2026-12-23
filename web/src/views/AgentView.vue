<script setup lang="ts">
// One agent (prompt 6.12, 6.23, 5.3): its state and host data, the security warning, and the
// actions: mute, a new invite, replace and revoke. Replace and revoke ask once more here; in
// mode password the server then asks for the reconfirmation (5.2, D-111). An agent that never
// reported shows only what there is (D-110).
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  acknowledgeWarning, createAgent, debounce, formatBytes, getAgent, muted, muteAgent, replaceAgent, revokeAgent, tone,
  unmuteAgent, type Agent, type Invite,
} from '../agents'
import { ApiError } from '../api'
import AgentMetrics from '../components/AgentMetrics.vue'
import InviteResult from '../components/InviteResult.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { zoneOf } from '../hosts'
import { provideHostZone } from '../timezone'

const { t, te, locale } = useText()
const route = useRoute()
const id = useId()
const name = computed(() => String(route.params.name ?? ''))
const agent = ref<Agent | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
const actionError = ref('')
provideHostZone(computed(() => zoneOf(agent.value)))

async function load() {
  try {
    agent.value = await getAgent(name.value)
    error.value = null
  } catch (e) {
    missing.value = e instanceof ApiError && e.status === 404
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('agent', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === name.value) {
      later()
    }
  })
})
onBeforeUnmount(() => off?.())
watch(name, () => void load())

const tones: Record<ReturnType<typeof tone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
const path = computed(() => [{ label: t('agents.title'), to: '/agents' }, { label: name.value }])
const isMuted = computed(() => (agent.value ? muted(agent.value) : false))
const state = computed(() => {
  const a = agent.value
  if (!a) {
    return ''
  }
  return isMuted.value && a.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${a.reach}`)
})
const canInvite = computed(() => agent.value && !agent.value.key_id && agent.value.reach === 'never')
const canReplace = computed(() => agent.value && (agent.value.key_id || agent.value.reach === 'revoked'))
const canRevoke = computed(() => agent.value && agent.value.reach !== 'revoked')

async function act(fn: () => Promise<unknown>) {
  actionError.value = ''
  try {
    await fn()
    await load()
  } catch (e) {
    actionError.value = errorText(e, t, te, locale.value)
  }
}

// What there is to know: facts without a value are left out (D-110).
const facts = computed<Fact[]>(() => {
  const a = agent.value
  if (!a) {
    return []
  }
  const time = (key: string, label: string, iso?: string): Fact[] => (iso ? [{ key, label }] : [])
  return [
    ...(a.muted ? [{ key: 'muted', label: t('agent.muted') }] : []),
    ...time('last_contact', t('agents.lastContact'), a.last_contact),
    { key: 'site', label: t('agents.site'), value: a.site },
    { key: 'key_id', label: t('agent.keyID'), value: a.key_id, mono: true },
    ...time('enrolled', t('agent.enrolled'), a.enrolled),
    { key: 'server_url', label: t('agent.serverURL'), value: a.server_url, mono: true },
    { key: 'version', label: t('agents.version'), value: a.version ? `${a.version} (${a.platform ?? ''})` : null, mono: true },
    { key: 'created', label: t('agent.created') },
  ]
})
const hostFacts = computed<Fact[]>(() => {
  const h = agent.value?.host
  if (!h) {
    return []
  }
  return [
    { key: 'collected', label: t('agent.collected') },
    { key: 'name', label: t('agent.hostName'), value: h.name },
    { key: 'os', label: t('agent.os'), value: [h.operating_system, h.kernel_version, h.architecture].filter(Boolean).join(' · ') },
    { key: 'docker', label: t('agent.docker'), value: t('agent.dockerVersion', { version: h.docker_version, api: h.api_version }) },
    { key: 'resources', label: t('agent.resources'), value: `${t('agent.cpus', { count: h.cpus })} · ${formatBytes(h.memory_bytes, locale.value)}` },
  ]
})

// Invites: a new one for an agent that never enrolled, or one that replaces the key.
const inviteDialog = ref<DialogHandle>()
const invite = ref<Invite | null>(null)
async function newInvite(replace: boolean) {
  actionError.value = ''
  try {
    invite.value = replace ? await replaceAgent(name.value, []) : await createAgent(name.value, '', [])
    inviteDialog.value?.open()
    void load()
  } catch (e) {
    actionError.value = errorText(e, t, te, locale.value)
  }
}

// Replacing asks once more: the old key is revoked at once (in mode proxy there is no
// reconfirmation after this question, D-111).
const replaceDialog = ref<DialogHandle>()
async function replace() {
  replaceDialog.value?.close()
  await newInvite(true)
}

// Revoking asks once more, then the server asks for the reconfirmation (mode password).
const revokeDialog = ref<DialogHandle>()
async function revoke() {
  revokeDialog.value?.close()
  await act(() => revokeAgent(name.value))
}

// Muting: until a time, with an optional reason (D-49).
const muteDialog = ref<DialogHandle>()
const muteUntil = ref('')
const muteReason = ref('')
const muteError = ref('')
function openMute() {
  const d = new Date(Date.now() + 2 * 3600_000)
  d.setSeconds(0, 0)
  const pad = (n: number) => String(n).padStart(2, '0')
  muteUntil.value = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
  muteReason.value = ''
  muteError.value = ''
  muteDialog.value?.open()
}
async function submitMute() {
  muteError.value = ''
  const until = new Date(muteUntil.value)
  if (Number.isNaN(until.getTime())) {
    muteError.value = t('errors.agent.mute.invalid')
    return
  }
  try {
    await muteAgent(name.value, until.toISOString(), muteReason.value.trim())
    muteDialog.value?.close()
    await load()
  } catch (e) {
    muteError.value = errorText(e, t, te, locale.value)
  }
}
</script>

<template>
  <section class="page agent-page">
    <UiPageHeader
      variant="detail"
      icon="server"
      :title="name"
      :path="path"
    >
      <template #status>
        <UiBadge
          v-if="agent"
          :tone="tones[tone(agent)]"
          :label="state"
        />
      </template>
      <template
        v-if="agent?.since"
        #default
      >
        {{ t('agents.since') }} <TimeText
          :iso="agent.since"
          :relative="false"
          :icon="false"
        />
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.agent.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <template v-if="agent">
      <UiNotice
        v-if="agent.security_warning"
        tone="error"
        role="alert"
      >
        {{ t(`agent.warnings.${agent.security_warning.code.replaceAll('.', '_')}`) }} <TimeText
          :iso="agent.security_warning.time"
          :icon="false"
        />
        <template #action>
          <UiButton
            size="sm"
            @click="act(() => acknowledgeWarning(name))"
          >
            {{ t('agent.acknowledge') }}
          </UiButton>
        </template>
      </UiNotice>
      <UiNotice
        v-if="agent.clock_skew_seconds"
        tone="error"
      >
        {{ t('agent.clockSkew', { seconds: agent.clock_skew_seconds }) }}
      </UiNotice>
      <UiNotice
        v-if="agent.reach === 'revoked'"
        tone="warn"
      >
        {{ t('agent.revokedHint') }}
      </UiNotice>
      <UiNotice v-if="agent.invite">
        {{ t('agent.openInvite') }} <TimeText
          :iso="agent.invite.expires"
          :relative="false"
          :icon="false"
        />
      </UiNotice>

      <div class="agent-columns">
        <UiBox :title="t('agent.facts')">
          <UiFacts :facts="facts">
            <template #muted>
              <span v-if="agent.muted">
                <TimeText :iso="agent.muted.until" />
                <span v-if="agent.muted.reason"> – {{ agent.muted.reason }}</span>
                <span
                  v-if="!isMuted"
                  class="quiet"
                > ({{ t('agent.muteOver') }})</span>
              </span>
            </template>
            <template #last_contact>
              <TimeText :iso="agent.last_contact" />
            </template>
            <template #enrolled>
              <TimeText :iso="agent.enrolled" />
            </template>
            <template #created>
              <TimeText :iso="agent.created" /><span class="quiet"> · {{ agent.created_by }}</span>
            </template>
          </UiFacts>
        </UiBox>

        <div class="agent-side">
          <UiBox
            v-if="agent.host"
            :title="t('agent.host')"
          >
            <template #actions>
              <UiButton
                size="sm"
                :to="`/hosts/${encodeURIComponent(name)}`"
              >
                {{ t('agent.hostPage') }}
              </UiButton>
            </template>
            <UiFacts :facts="hostFacts">
              <template #collected>
                <TimeText :iso="agent.collected" />
                <UiBadge
                  v-if="agent.reach !== 'connected' && agent.reach !== 'docker_missing'"
                  tone="warn"
                  variant="plain"
                  :label="t('agent.stale')"
                />
              </template>
            </UiFacts>
          </UiBox>

          <UiBox :title="t('agent.actions')">
            <template #intro>
              {{ t('agent.actionsHint') }}
            </template>
            <UiNotice
              v-if="actionError"
              tone="error"
              role="alert"
            >
              {{ actionError }}
            </UiNotice>
            <div class="agent-actions">
              <UiButton
                v-if="!isMuted"
                @click="openMute"
              >
                {{ t('agent.mute') }}
              </UiButton>
              <UiButton
                v-else
                @click="act(() => unmuteAgent(name))"
              >
                {{ t('agent.unmute') }}
              </UiButton>
              <UiButton
                v-if="canInvite"
                @click="newInvite(false)"
              >
                {{ t('agent.newInvite') }}
              </UiButton>
              <UiButton
                v-if="canReplace"
                @click="replaceDialog?.open()"
              >
                {{ t('agent.replace') }}
              </UiButton>
              <UiButton
                v-if="canRevoke"
                variant="danger"
                @click="revokeDialog?.open()"
              >
                {{ t('agent.revoke') }}
              </UiButton>
            </div>
          </UiBox>
        </div>
      </div>

      <AgentMetrics
        v-if="agent.host"
        :host="name"
      />
    </template>

    <UiDialog
      ref="inviteDialog"
      :title="t('invite.title')"
      wide
      @close="inviteDialog?.close()"
    >
      <InviteResult
        v-if="invite"
        :invite="invite"
      />
      <template #actions>
        <UiButton
          variant="primary"
          @click="inviteDialog?.close()"
        >
          {{ t('common.close') }}
        </UiButton>
      </template>
    </UiDialog>

    <UiDialog
      ref="replaceDialog"
      :title="t('agent.replaceTitle')"
      @close="replaceDialog?.close()"
    >
      <p>{{ t('agent.replaceText', { agent: name }) }}</p>
      <template #actions>
        <UiButton
          variant="quiet"
          @click="replaceDialog?.close()"
        >
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="danger"
          @click="replace"
        >
          {{ t('agent.replace') }}
        </UiButton>
      </template>
    </UiDialog>

    <UiDialog
      ref="revokeDialog"
      :title="t('agent.revokeTitle')"
      @close="revokeDialog?.close()"
    >
      <p>{{ t('agent.revokeText', { agent: name }) }}</p>
      <template #actions>
        <UiButton
          variant="quiet"
          @click="revokeDialog?.close()"
        >
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="danger"
          @click="revoke"
        >
          {{ t('agent.revoke') }}
        </UiButton>
      </template>
    </UiDialog>

    <UiDialog
      ref="muteDialog"
      :title="t('agent.mute')"
      @close="muteDialog?.close()"
    >
      <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
      <form
        :id="`${id}-mute`"
        class="agent-form"
        @submit.prevent="submitMute"
      >
        <p>{{ t('agent.muteText') }}</p>
        <UiTextField
          v-model="muteUntil"
          type="datetime-local"
          :label="t('agent.muteUntil')"
          required
        />
        <UiTextField
          v-model="muteReason"
          :label="t('agent.muteReason')"
          maxlength="500"
        />
        <UiNotice
          v-if="muteError"
          tone="error"
          role="alert"
        >
          {{ muteError }}
        </UiNotice>
      </form>
      <template #actions>
        <UiButton
          variant="quiet"
          @click="muteDialog?.close()"
        >
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="primary"
          type="submit"
          :form="`${id}-mute`"
        >
          {{ t('agent.mute') }}
        </UiButton>
      </template>
    </UiDialog>
  </section>
</template>

<style scoped>
.agent-page {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.agent-columns {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 22rem), 1fr));
  align-items: start;
  gap: var(--space-4);
}

.agent-side {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  min-width: 0;
}

.agent-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.agent-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.agent-form p {
  margin: 0;
}
</style>
