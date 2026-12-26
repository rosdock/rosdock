<script setup lang="ts">
// The repository (prompt 6.1, 5.7, architecture 6.3): the state of the Git remote, fetching
// now (D-45), and changes of agent keys from the remote that wait for a person. Accepting and
// rejecting need a reconfirmation (5.2).
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  acceptChange, acknowledgeImport, debounce, fetchNow, rejectChange, repoStatus, trustState, type RepoStatus, type TrustState,
} from '../agents'
import TimeText from '../components/TimeText.vue'
import UiBadge from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { getEncryption } from '../secrets'

const { t, te, locale } = useText()
const status = ref<RepoStatus | null>(null)
const trust = ref<TrustState | null>(null)
const error = ref<unknown>(null)
const actionError = ref('')
const fetching = ref(false)
/** A change of who can decrypt waits for a person, on a page of its own (D-153). */
const keysChanged = ref(false)

async function load() {
  try {
    const [s, tr] = await Promise.all([repoStatus(), trustState()])
    status.value = s
    trust.value = tr
    error.value = null
  } catch (e) {
    error.value = e
  }
  try {
    keysChanged.value = Boolean((await getEncryption()).review)
  } catch {
    // The page of the encryption says what is wrong; this one works without it.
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
const short = (sha?: string) => (sha ? sha.slice(0, 12) : undefined)

// Facts without a value are left out: without a remote there is only the local state.
const facts = computed<Fact[]>(() => {
  const s = status.value
  if (!s) {
    return []
  }
  const time = (key: string, label: string, iso?: string): Fact[] => (iso ? [{ key, label }] : [])
  return [
    { key: 'branch', label: t('repo.branch'), value: s.branch, mono: true },
    { key: 'head', label: t('repo.head'), value: short(s.head), mono: true },
    ...(s.remote
      ? [
          { key: 'remote', label: t('repo.remote'), value: s.remote_host, mono: true },
          { key: 'remoteHead', label: t('repo.remoteHead'), value: short(s.remote_head), mono: true },
          ...time('lastFetch', t('repo.lastFetch'), s.last_fetch),
          ...time('lastChange', t('repo.lastChange'), s.last_change),
          { key: 'push', label: t('repo.push') },
          { key: 'poll', label: t('repo.poll'), value: s.poll_minutes > 0 ? t('repo.pollEvery', { minutes: s.poll_minutes }) : t('repo.pollOff') },
        ]
      : []),
  ]
})

const columns = computed<Column[]>(() => [
  { key: 'agent', label: t('agents.name') },
  { key: 'change', label: t('repo.change'), wrap: true },
  { key: 'detected', label: t('repo.detected') },
  { key: 'decision', label: t('repo.decision'), hideLabel: true },
])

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
  <section class="page repo">
    <UiPageHeader :title="t('repo.title')">
      {{ t('repo.intro') }}
      <template #actions>
        <UiButton
          icon="archive"
          to="/archive"
        >
          {{ t('archive.title') }}
        </UiButton>
        <UiButton
          v-if="status?.remote"
          icon="refresh"
          :busy="fetching"
          @click="refresh"
        >
          {{ fetching ? t('repo.fetching') : t('repo.fetch') }}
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
    <UiNotice
      v-if="actionError"
      tone="error"
      role="alert"
    >
      {{ actionError }}
    </UiNotice>
    <template v-if="status">
      <UiNotice
        v-if="stateText && status.remote"
        tone="warn"
        role="status"
      >
        {{ stateText }}
      </UiNotice>
      <UiNotice v-if="!status.remote">
        {{ t('errors.repo.remote.none') }}
      </UiNotice>
      <UiBox :title="t('repo.state')">
        <UiFacts :facts="facts">
          <template #lastFetch>
            <TimeText :iso="status.last_fetch" />
          </template>
          <template #lastChange>
            <TimeText :iso="status.last_change" />
          </template>
          <template #push>
            <UiBadge
              v-if="status.push_pending"
              tone="warn"
              variant="plain"
              :label="t('repo.pushPending', { count: status.unpushed })"
            />
            <UiBadge
              v-else
              tone="ok"
              variant="plain"
              :label="t('repo.pushed')"
            />
          </template>
        </UiFacts>
      </UiBox>
    </template>

    <UiNotice
      v-if="keysChanged"
      tone="warn"
    >
      {{ t('repo.secretsReview') }}
      <template #action>
        <UiButton
          size="sm"
          to="/settings/encryption"
        >
          {{ t('repo.secretsLink') }}
        </UiButton>
      </template>
    </UiNotice>
    <template v-if="trust">
      <UiNotice
        v-if="trust.imported"
        tone="warn"
      >
        {{ t('repo.imported') }} <TimeText
          :iso="trust.imported"
          :icon="false"
        />
        <template #action>
          <UiButton
            size="sm"
            @click="decide(acknowledgeImport)"
          >
            {{ t('agent.acknowledge') }}
          </UiButton>
        </template>
      </UiNotice>
      <UiBox
        :title="t('repo.pending')"
        :flush="trust.pending.length > 0"
      >
        <template #intro>
          {{ t('repo.pendingHint') }}
        </template>
        <p
          v-if="!trust.pending.length"
          class="quiet"
        >
          {{ t('repo.noPending') }}
        </p>
        <UiTable
          v-else
          :columns="columns"
          :rows="trust.pending"
          :row-key="(p) => p.id"
          :caption="t('repo.pending')"
        >
          <template #cell-change="{ row }">
            {{ row.old_key_id ? t('repo.keyChanged', { old: row.old_key_id, new: row.new_key_id }) : t('repo.keyNew', { new: row.new_key_id }) }}
            <span class="quiet">· {{ t('repo.commit', { commit: short(row.commit) ?? '' }) }}</span>
          </template>
          <template #cell-detected="{ row }">
            <TimeText :iso="row.detected" />
          </template>
          <template #cell-decision="{ row }">
            <span class="repo-decision">
              <UiButton
                variant="danger"
                size="sm"
                @click="decide(() => acceptChange(row.id))"
              >
                {{ t('repo.accept') }}
              </UiButton>
              <UiButton
                size="sm"
                @click="decide(() => rejectChange(row.id))"
              >
                {{ t('repo.reject') }}
              </UiButton>
            </span>
          </template>
        </UiTable>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.repo {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.repo-decision {
  display: inline-flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
