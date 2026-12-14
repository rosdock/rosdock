<script setup lang="ts">
// Agents (prompt 6.12, 6.23): unreachable ones first and red, muted ones grey; create an
// agent with an invite. Sites appear only when there are any (prompt 1.9).
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { createAgent, debounce, listAgents, muted, splitURLs, tone, type AgentList, type Invite } from '../agents'
import AppIcon from '../components/AppIcon.vue'
import InviteResult from '../components/InviteResult.vue'
import TimeText from '../components/TimeText.vue'
import { on } from '../events'
import { errorText } from '../format'
import { zoneOf } from '../hosts'
import { useText } from '../i18n'
import { lowercase } from '../input'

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

const hasSites = computed(() => (data.value?.sites.length ?? 0) > 0 || (data.value?.agents ?? []).some((a) => a.site))
const summary = computed(() => {
  const c = data.value?.counts ?? {}
  return ['unreachable', 'delayed', 'docker_missing', 'connected', 'muted', 'never', 'revoked']
    .filter((k) => (c[k] ?? 0) > 0)
    .map((k) => ({ key: k, text: t(`agents.counts.${k}`, { count: c[k] ?? 0 }) }))
})

function state(a: AgentList['agents'][number]): string {
  return muted(a) && a.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${a.reach}`)
}

// Creating an agent.
const dialog = ref<HTMLDialogElement | null>(null)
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
  dialog.value?.showModal()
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
  <section class="page">
    <div class="page-head">
      <h1>{{ t('agents.title') }}</h1>
      <button
        type="button"
        @click="openCreate"
      >
        <AppIcon name="plus" /> {{ t('agents.create') }}
      </button>
    </div>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <p
      v-if="!data && !error"
      class="muted"
    >
      {{ t('common.loading') }}
    </p>
    <template v-if="data">
      <ul
        v-if="data.settings_problems.length"
        class="notices"
      >
        <li
          v-for="p in data.settings_problems"
          :key="p.path"
          class="banner warn"
        >
          <AppIcon name="warn" /> {{ t('agents.settingsProblem', { path: p.path, message: p.message }) }}
        </li>
      </ul>
      <p
        v-if="summary.length"
        class="summary"
      >
        <span
          v-for="s in summary"
          :key="s.key"
          :class="`tag tag-reach-${s.key}`"
        >{{ s.text }}</span>
      </p>
      <p
        v-if="!data.agents.length"
        class="muted"
      >
        {{ t('agents.empty') }}
      </p>
      <table
        v-else
        class="table agents-table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('agents.name') }}
            </th>
            <th
              v-if="hasSites"
              scope="col"
            >
              {{ t('agents.site') }}
            </th>
            <th scope="col">
              {{ t('agents.status') }}
            </th>
            <th scope="col">
              {{ t('agents.lastContact') }}
            </th>
            <th scope="col">
              {{ t('agents.version') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="a in data.agents"
            :key="a.name"
            :class="`reach-${tone(a)}`"
          >
            <th
              scope="row"
              :data-label="t('agents.name')"
            >
              <RouterLink :to="`/agents/${encodeURIComponent(a.name)}`">
                {{ a.name }}
              </RouterLink>
              <span
                v-if="a.security_warning"
                class="tag tag-error"
              ><AppIcon name="warn" /> {{ t('agents.securityWarning') }}</span>
            </th>
            <td
              v-if="hasSites"
              :data-label="t('agents.site')"
            >
              {{ a.site ?? '–' }}
            </td>
            <td :data-label="t('agents.status')">
              <span :class="`tag tag-${tone(a)}`">{{ state(a) }}</span>
              <span
                v-if="a.reach === 'unreachable' && a.last_contact"
                class="hint since"
              >{{ t('agents.since') }} <TimeText
                :iso="a.last_contact"
                :host="zoneOf(a)"
              /></span>
            </td>
            <td :data-label="t('agents.lastContact')">
              <TimeText
                :iso="a.last_contact"
                :host="zoneOf(a)"
              />
            </td>
            <td :data-label="t('agents.version')">
              {{ a.version ? `${a.version} (${a.platform ?? ''})` : '–' }}
            </td>
          </tr>
        </tbody>
      </table>
      <p class="hint">
        {{ t('agents.serverKey') }}
        <code class="wrap">{{ data.server_fingerprint }}</code>
      </p>
    </template>

    <dialog
      ref="dialog"
      class="dialog wide"
      :aria-labelledby="`${id}-title`"
      @cancel.prevent="closeDialog"
    >
      <h2 :id="`${id}-title`">
        {{ invite ? t('invite.title') : t('agents.create') }}
      </h2>
      <InviteResult
        v-if="invite"
        :invite="invite"
      />
      <form
        v-else
        @submit.prevent="submit"
      >
        <label :for="`${id}-name`">{{ t('agents.name') }}</label>
        <input
          :id="`${id}-name`"
          v-model="name"
          type="text"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          required
          :placeholder="t('agents.namePlaceholder')"
          @input="name = lowercase($event, name)"
        >
        <p class="hint">
          {{ t('agents.nameHint') }}
        </p>
        <label :for="`${id}-site`">{{ t('agents.siteOptional') }}</label>
        <input
          :id="`${id}-site`"
          v-model="site"
          type="text"
          :list="`${id}-sites`"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          @input="site = lowercase($event, site)"
        >
        <datalist :id="`${id}-sites`">
          <option
            v-for="s in data?.sites ?? []"
            :key="s"
            :value="s"
          />
        </datalist>
        <label :for="`${id}-urls`">{{ t('invite.addresses') }}</label>
        <textarea
          :id="`${id}-urls`"
          v-model="urls"
          rows="3"
          spellcheck="false"
          required
        />
        <p class="hint">
          {{ t('agents.urlsHint') }}
        </p>
        <p
          v-if="formError"
          class="error"
          role="alert"
        >
          {{ formError }}
        </p>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            @click="closeDialog"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            type="submit"
            :disabled="busy"
          >
            {{ t('agents.createSubmit') }}
          </button>
        </div>
      </form>
      <div
        v-if="invite"
        class="actions"
      >
        <button
          type="button"
          @click="closeDialog"
        >
          {{ t('common.close') }}
        </button>
      </div>
    </dialog>
  </section>
</template>
