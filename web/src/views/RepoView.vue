<script setup lang="ts">
// The repository (prompt 6.1, 5.7, architecture 6.3): the state of the Git remote, fetching
// now (D-45), and changes of agent keys from the remote that wait for a person. Accepting and
// rejecting need a reconfirmation (5.2).
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  acceptChange, acknowledgeImport, debounce, fetchNow, rejectChange, repoStatus, trustState, type RepoStatus, type TrustState,
} from '../agents'
import AppIcon from '../components/AppIcon.vue'
import TimeText from '../components/TimeText.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'

const { t, te, locale } = useText()
const status = ref<RepoStatus | null>(null)
const trust = ref<TrustState | null>(null)
const error = ref<unknown>(null)
const actionError = ref('')
const fetching = ref(false)

async function load() {
  try {
    const [s, tr] = await Promise.all([repoStatus(), trustState()])
    status.value = s
    trust.value = tr
    error.value = null
  } catch (e) {
    error.value = e
  }
}
const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  offs.push(on('repo', later), on('agent', later))
})
onBeforeUnmount(() => offs.forEach((f) => f()))

const stateText = computed(() => {
  const s = status.value?.state ?? ''
  return s === '' ? '' : te(`errors.${s}`) ? t(`errors.${s}`) : s
})
const short = (sha?: string) => (sha ? sha.slice(0, 12) : '–')

async function refresh() {
  fetching.value = true
  actionError.value = ''
  try {
    status.value = await fetchNow()
    trust.value = await trustState()
  } catch (e) {
    actionError.value = errorText(e, t, te, locale.value)
  } finally {
    fetching.value = false
  }
}

async function decide(fn: () => Promise<void>) {
  actionError.value = ''
  try {
    await fn()
    await load()
  } catch (e) {
    actionError.value = errorText(e, t, te, locale.value)
  }
}
</script>

<template>
  <section class="page">
    <div class="page-head">
      <h1>{{ t('repo.title') }}</h1>
      <button
        v-if="status?.remote"
        type="button"
        :disabled="fetching"
        @click="refresh"
      >
        <AppIcon name="refresh" /> {{ fetching ? t('repo.fetching') : t('repo.fetch') }}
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
      v-if="actionError"
      class="error"
      role="alert"
    >
      {{ actionError }}
    </p>
    <template v-if="status">
      <p
        v-if="stateText && status.remote"
        class="banner warn"
        role="status"
      >
        <AppIcon name="warn" /> {{ stateText }}
      </p>
      <p
        v-if="!status.remote"
        class="banner info"
      >
        <AppIcon name="info" /> {{ t('errors.repo.remote.none') }}
      </p>
      <dl class="facts">
        <dt>{{ t('repo.branch') }}</dt>
        <dd><code>{{ status.branch }}</code></dd>
        <dt>{{ t('repo.head') }}</dt>
        <dd><code>{{ short(status.head) }}</code></dd>
        <template v-if="status.remote">
          <dt>{{ t('repo.remote') }}</dt>
          <dd><code>{{ status.remote_host }}</code></dd>
          <dt>{{ t('repo.remoteHead') }}</dt>
          <dd><code>{{ short(status.remote_head) }}</code></dd>
          <dt>{{ t('repo.lastFetch') }}</dt>
          <dd><TimeText :iso="status.last_fetch" /></dd>
          <dt>{{ t('repo.lastChange') }}</dt>
          <dd><TimeText :iso="status.last_change" /></dd>
          <dt>{{ t('repo.push') }}</dt>
          <dd>
            <span
              v-if="status.push_pending"
              class="tag tag-warn"
            >{{ t('repo.pushPending', { count: status.unpushed }) }}</span>
            <span
              v-else
              class="tag tag-ok"
            >{{ t('repo.pushed') }}</span>
          </dd>
          <dt>{{ t('repo.poll') }}</dt>
          <dd>{{ status.poll_minutes > 0 ? t('repo.pollEvery', { minutes: status.poll_minutes }) : t('repo.pollOff') }}</dd>
        </template>
      </dl>
    </template>

    <template v-if="trust">
      <p
        v-if="trust.imported"
        class="banner warn"
      >
        <AppIcon name="warn" />
        <span>{{ t('repo.imported') }} <TimeText :iso="trust.imported" /></span>
        <button
          type="button"
          class="secondary"
          @click="decide(acknowledgeImport)"
        >
          {{ t('agent.acknowledge') }}
        </button>
      </p>
      <h2>{{ t('repo.pending') }}</h2>
      <p class="hint">
        {{ t('repo.pendingHint') }}
      </p>
      <p
        v-if="!trust.pending.length"
        class="muted"
      >
        {{ t('repo.noPending') }}
      </p>
      <table
        v-else
        class="table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('agents.name') }}
            </th>
            <th scope="col">
              {{ t('repo.change') }}
            </th>
            <th scope="col">
              {{ t('repo.detected') }}
            </th>
            <th scope="col">
              {{ t('repo.decision') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="p in trust.pending"
            :key="p.id"
          >
            <th
              scope="row"
              :data-label="t('agents.name')"
            >
              {{ p.agent }}
            </th>
            <td :data-label="t('repo.change')">
              {{ p.old_key_id ? t('repo.keyChanged', { old: p.old_key_id, new: p.new_key_id }) : t('repo.keyNew', { new: p.new_key_id }) }}
              <span class="hint">{{ t('repo.commit', { commit: short(p.commit) }) }}</span>
            </td>
            <td :data-label="t('repo.detected')">
              <TimeText :iso="p.detected" />
            </td>
            <td :data-label="t('repo.decision')">
              <div class="actions start">
                <button
                  type="button"
                  class="danger"
                  @click="decide(() => acceptChange(p.id))"
                >
                  {{ t('repo.accept') }}
                </button>
                <button
                  type="button"
                  class="secondary"
                  @click="decide(() => rejectChange(p.id))"
                >
                  {{ t('repo.reject') }}
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </template>
  </section>
</template>
