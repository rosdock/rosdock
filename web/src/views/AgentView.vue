<script setup lang="ts">
// One agent (prompt 6.12, 6.23, 5.3): its state and host data, the security warning, and the
// actions: mute, a new invite, replace and revoke (these two need a reconfirmation, 5.2).
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  acknowledgeWarning, createAgent, debounce, formatBytes, getAgent, muted, muteAgent, replaceAgent, revokeAgent, tone,
  unmuteAgent, type Agent, type Invite,
} from '../agents'
import { ApiError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import InviteResult from '../components/InviteResult.vue'
import TimeText from '../components/TimeText.vue'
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

// Invites: a new one for an agent that never enrolled, or one that replaces the key.
const inviteDialog = ref<HTMLDialogElement | null>(null)
const invite = ref<Invite | null>(null)
async function newInvite(replace: boolean) {
  actionError.value = ''
  try {
    invite.value = replace ? await replaceAgent(name.value, []) : await createAgent(name.value, '', [])
    inviteDialog.value?.showModal()
    void load()
  } catch (e) {
    actionError.value = errorText(e, t, te, locale.value)
  }
}

// Revoking asks once more, then the server asks for the reconfirmation.
const revokeDialog = ref<HTMLDialogElement | null>(null)
async function revoke() {
  revokeDialog.value?.close()
  await act(() => revokeAgent(name.value))
}

// Muting: until a time, with an optional reason (D-49).
const muteDialog = ref<HTMLDialogElement | null>(null)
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
  muteDialog.value?.showModal()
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
  <section class="page">
    <p>
      <RouterLink to="/agents">
        {{ t('agent.back') }}
      </RouterLink>
    </p>
    <h1>{{ name }}</h1>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ missing ? t('errors.agent.not_found') : errorText(error, t, te, locale) }}
    </p>
    <template v-if="agent">
      <p
        v-if="agent.security_warning"
        class="banner error"
        role="alert"
      >
        <AppIcon name="warn" />
        <span>{{ t(`agent.warnings.${agent.security_warning.code.replaceAll('.', '_')}`) }} <TimeText :iso="agent.security_warning.time" /></span>
        <button
          type="button"
          class="secondary"
          @click="act(() => acknowledgeWarning(name))"
        >
          {{ t('agent.acknowledge') }}
        </button>
      </p>
      <p
        v-if="agent.clock_skew_seconds"
        class="banner error"
      >
        <AppIcon name="warn" /> {{ t('agent.clockSkew', { seconds: agent.clock_skew_seconds }) }}
      </p>
      <p
        v-if="agent.reach === 'revoked'"
        class="banner warn"
      >
        <AppIcon name="info" /> {{ t('agent.revokedHint') }}
      </p>
      <p
        v-if="agent.invite"
        class="banner info"
      >
        <AppIcon name="info" /> {{ t('agent.openInvite') }} <TimeText :iso="agent.invite.expires" />
      </p>
      <dl class="facts">
        <dt>{{ t('agents.status') }}</dt>
        <dd>
          <span :class="`tag tag-${tone(agent)}`">{{ state }}</span>
          <span
            v-if="agent.since"
            class="since"
          >{{ t('agents.since') }} <TimeText :iso="agent.since" /></span>
        </dd>
        <template v-if="agent.muted">
          <dt>{{ t('agent.muted') }}</dt>
          <dd>
            <TimeText :iso="agent.muted.until" />
            <span v-if="agent.muted.reason"> – {{ agent.muted.reason }}</span>
            <span
              v-if="!isMuted"
              class="muted"
            > ({{ t('agent.muteOver') }})</span>
          </dd>
        </template>
        <dt>{{ t('agents.lastContact') }}</dt>
        <dd><TimeText :iso="agent.last_contact" /></dd>
        <template v-if="agent.site">
          <dt>{{ t('agents.site') }}</dt>
          <dd>{{ agent.site }}</dd>
        </template>
        <dt>{{ t('agent.keyID') }}</dt>
        <dd>
          <code v-if="agent.key_id">{{ agent.key_id }}</code>
          <span
            v-else
            class="muted"
          >–</span>
        </dd>
        <dt>{{ t('agent.enrolled') }}</dt>
        <dd><TimeText :iso="agent.enrolled" /></dd>
        <dt>{{ t('agent.serverURL') }}</dt>
        <dd>
          <code v-if="agent.server_url">{{ agent.server_url }}</code>
          <span
            v-else
            class="muted"
          >–</span>
        </dd>
        <dt>{{ t('agents.version') }}</dt>
        <dd>{{ agent.version ? `${agent.version} (${agent.platform ?? ''})` : '–' }}</dd>
        <dt>{{ t('agent.created') }}</dt>
        <dd><TimeText :iso="agent.created" /> · {{ agent.created_by }}</dd>
      </dl>

      <section v-if="agent.host">
        <div class="page-head">
          <h2>{{ t('agent.host') }}</h2>
          <RouterLink :to="`/hosts/${encodeURIComponent(name)}`">
            {{ t('agent.hostPage') }}
          </RouterLink>
        </div>
        <dl class="facts">
          <dt>{{ t('agent.collected') }}</dt>
          <dd>
            <TimeText :iso="agent.collected" />
            <span
              v-if="agent.reach !== 'connected' && agent.reach !== 'docker_missing'"
              class="tag tag-warn"
            >{{ t('agent.stale') }}</span>
          </dd>
          <dt>{{ t('agent.hostName') }}</dt>
          <dd>{{ agent.host.name }}</dd>
          <dt>{{ t('agent.os') }}</dt>
          <dd>{{ agent.host.operating_system }} · {{ agent.host.kernel_version }} · {{ agent.host.architecture }}</dd>
          <dt>{{ t('agent.docker') }}</dt>
          <dd>{{ t('agent.dockerVersion', { version: agent.host.docker_version, api: agent.host.api_version }) }}</dd>
          <dt>{{ t('agent.resources') }}</dt>
          <dd>{{ t('agent.cpus', { count: agent.host.cpus }) }} · {{ formatBytes(agent.host.memory_bytes, locale) }}</dd>
        </dl>
      </section>

      <h2>{{ t('agent.actions') }}</h2>
      <p
        v-if="actionError"
        class="error"
        role="alert"
      >
        {{ actionError }}
      </p>
      <div class="actions start">
        <button
          v-if="!isMuted"
          type="button"
          class="secondary"
          @click="openMute"
        >
          {{ t('agent.mute') }}
        </button>
        <button
          v-else
          type="button"
          class="secondary"
          @click="act(() => unmuteAgent(name))"
        >
          {{ t('agent.unmute') }}
        </button>
        <button
          v-if="canInvite"
          type="button"
          class="secondary"
          @click="newInvite(false)"
        >
          {{ t('agent.newInvite') }}
        </button>
        <button
          v-if="canReplace"
          type="button"
          class="secondary"
          @click="newInvite(true)"
        >
          {{ t('agent.replace') }}
        </button>
        <button
          v-if="canRevoke"
          type="button"
          class="danger"
          @click="revokeDialog?.showModal()"
        >
          {{ t('agent.revoke') }}
        </button>
      </div>
      <p class="hint">
        {{ t('agent.actionsHint') }}
      </p>
    </template>

    <dialog
      ref="inviteDialog"
      class="dialog wide"
      :aria-labelledby="`${id}-invite`"
      @cancel.prevent="inviteDialog?.close()"
    >
      <h2 :id="`${id}-invite`">
        {{ t('invite.title') }}
      </h2>
      <InviteResult
        v-if="invite"
        :invite="invite"
      />
      <div class="actions">
        <button
          type="button"
          @click="inviteDialog?.close()"
        >
          {{ t('common.close') }}
        </button>
      </div>
    </dialog>

    <dialog
      ref="revokeDialog"
      class="dialog"
      :aria-labelledby="`${id}-revoke`"
      @cancel.prevent="revokeDialog?.close()"
    >
      <h2 :id="`${id}-revoke`">
        {{ t('agent.revokeTitle') }}
      </h2>
      <p>{{ t('agent.revokeText', { agent: name }) }}</p>
      <div class="actions">
        <button
          type="button"
          class="secondary"
          @click="revokeDialog?.close()"
        >
          {{ t('common.cancel') }}
        </button>
        <button
          type="button"
          class="danger"
          @click="revoke"
        >
          {{ t('agent.revoke') }}
        </button>
      </div>
    </dialog>

    <dialog
      ref="muteDialog"
      class="dialog"
      :aria-labelledby="`${id}-mute`"
      @cancel.prevent="muteDialog?.close()"
    >
      <form @submit.prevent="submitMute">
        <h2 :id="`${id}-mute`">
          {{ t('agent.mute') }}
        </h2>
        <p>{{ t('agent.muteText') }}</p>
        <label :for="`${id}-until`">{{ t('agent.muteUntil') }}</label>
        <input
          :id="`${id}-until`"
          v-model="muteUntil"
          type="datetime-local"
          required
        >
        <label :for="`${id}-reason`">{{ t('agent.muteReason') }}</label>
        <input
          :id="`${id}-reason`"
          v-model="muteReason"
          type="text"
          maxlength="500"
        >
        <p
          v-if="muteError"
          class="error"
          role="alert"
        >
          {{ muteError }}
        </p>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            @click="muteDialog?.close()"
          >
            {{ t('common.cancel') }}
          </button>
          <button type="submit">
            {{ t('agent.mute') }}
          </button>
        </div>
      </form>
    </dialog>
  </section>
</template>
