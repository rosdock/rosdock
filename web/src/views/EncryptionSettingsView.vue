<script setup lang="ts">
// Settings "Encryption" (prompt 6.8, D-152): the way to an encrypted repository in two steps
// (create the key, save it), who can decrypt, keys that came with a change from the Git remote
// and wait for a person, and the .env files of the repository. The private key is never shown
// here; a command on the server prints it (M-API-05).
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { debounce } from '../agents'
import EncryptionResult from '../components/EncryptionResult.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiCode from '../components/ui/UiCode.vue'
import UiDetails from '../components/ui/UiDetails.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import UiTextArea from '../components/ui/UiTextArea.vue'
import UiTextField from '../components/ui/UiTextField.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import {
  addRecipient, canEncrypt, checkPublicKey, confirmKey, createKey, decideRecipients, encryptFiles, getEncryption, isPrivateKey, NEW_KEY,
  removeRecipient, SHOW_KEY, shortID, type Encryption, type FileState, type KeyResult, type Recipient, type SecretFile,
} from '../secrets'

const { t, te, locale } = useText()
const page = ref<Encryption | null>(null)
const loadError = ref<unknown>(null)
const path = computed(() => [{ label: t('settings.title'), to: '/settings' }])

async function load() {
  try {
    page.value = await getEncryption()
    loadError.value = null
  } catch (e) {
    loadError.value = e
  }
}
const later = debounce(() => void load())
let off = () => {}
onMounted(() => {
  void load()
  off = on('repo', later)
})
onBeforeUnmount(() => off())

// One action at a time; its result stands at the box it belongs to, with the files that could
// not be encrypted again.
type Place = 'key' | 'review' | 'people' | 'files'
const action = reactive<{ busy: string; place: Place; error: unknown; done: string; skipped: string[] }>({ busy: '', place: 'key', error: null, done: '', skipped: [] })
async function run(place: Place, name: string, fn: () => Promise<KeyResult | void>, done: string): Promise<boolean> {
  if (action.busy) {
    return false
  }
  Object.assign(action, { busy: name, place, error: null, done: '', skipped: [] })
  try {
    const res = await fn()
    action.skipped = res?.skipped ?? []
    action.done = done
    return true
  } catch (e) {
    action.error = e
    return false
  } finally {
    await load()
    action.busy = ''
  }
}

const idsOf = (list: Recipient[]) => list.map((r) => r.id)
const create = () => run('key', 'create', createKey, t('encryption.key.created'))
const confirm = () => run('key', 'confirm', () => confirmKey(idsOf(page.value?.recipients ?? [])), t('encryption.key.confirmed'))

// Keys from a change of .sops.yaml ------------------------------------------------------

const review = computed(() => page.value?.review)
const decide = (accept: boolean) => {
  const r = review.value
  const shown = idsOf([...(r?.added ?? []), ...(r?.removed ?? [])])
  return run('review', accept ? 'accept' : 'reject', () => decideRecipients(accept, shown), t(accept ? 'encryption.review.accepted' : 'encryption.review.rejected'))
}
const canAccept = computed(() => Boolean(review.value && !review.value.problem && !review.value.added.some((r) => r.refused) && !review.value.removed.some((r) => r.own)))
const changes = computed(() => [
  ...(review.value?.added ?? []).map((r) => ({ ...r, kind: 'added' as const })),
  ...(review.value?.removed ?? []).map((r) => ({ ...r, kind: 'removed' as const })),
])

// Who can decrypt ------------------------------------------------------------------------

const nameOf = (r: Recipient) => (r.own ? t('encryption.people.own') : r.name || t('encryption.people.unnamed'))
const peopleColumns = computed<Column[]>(() => [
  { key: 'name', label: t('encryption.people.name'), wrap: true },
  { key: 'id', label: t('encryption.people.id'), mono: true },
  ...(page.value?.state === 'ready'
    ? [
        { key: 'added', label: t('encryption.people.added') },
        { key: 'action', label: t('encryption.people.action'), hideLabel: true, action: true },
      ]
    : []),
])
const form = reactive({ name: '', key: '' })
const keyProblem = computed(() => (form.key.trim() ? checkPublicKey(form.key) : ''))
const nameProblem = computed(() => isPrivateKey(form.name))
const canAdd = computed(() => Boolean(form.name.trim() && form.key.trim() && !keyProblem.value && !nameProblem.value))
async function add() {
  const name = form.name.trim()
  if (canAdd.value && (await run('people', 'add', () => addRecipient(name, form.key.trim()), t('encryption.people.addedDone', { name })))) {
    Object.assign(form, { name: '', key: '' })
  }
}
const remove = (r: Recipient) => run('people', `remove ${r.id}`, () => removeRecipient(r.id), t('encryption.people.removedDone', { name: nameOf(r) }))

// The files -------------------------------------------------------------------------------

const files = computed(() => page.value?.files ?? [])
const open = computed(() => files.value.filter(canEncrypt))
const readable = computed(() => files.value.some((f) => f.readable || f.state === 'plain' || f.state === 'partly'))
const lost = computed(() => files.value.some((f) => f.state === 'unreadable' || f.state === 'foreign' || f.state === 'invalid'))
const ready = computed(() => page.value?.state === 'ready')
const stray = computed(() => page.value?.stray_configs ?? [])
const fileColumns = computed<Column[]>(() => [
  { key: 'path', label: t('encryption.files.path'), mono: true, wrap: true },
  { key: 'state', label: t('encryption.files.state'), wrap: true },
  { key: 'action', label: t('encryption.files.action'), hideLabel: true, action: true },
])
const tones: Record<FileState, Tone> = { encrypted: 'ok', plain: 'warn', partly: 'warn', outdated: 'info', unreadable: 'error', foreign: 'error', invalid: 'error' }
const encrypt = (list: SecretFile[]) =>
  run('files', list.length === 1 ? `encrypt ${list[0]?.path}` : 'encrypt', () => encryptFiles(list.map((f) => f.path)), t('encryption.files.done', { count: list.length }))
</script>

<template>
  <section class="page encryption">
    <UiPageHeader
      :title="t('encryption.title')"
      :path="path"
    >
      {{ t('encryption.intro') }}
    </UiPageHeader>
    <UiNotice
      v-if="loadError"
      tone="error"
      role="alert"
    >
      {{ errorText(loadError, t, te, locale) }}
    </UiNotice>

    <template v-if="page">
      <UiBox :title="t('encryption.key.title')">
        <div class="enc-stack">
          <UiNotice
            v-if="page.state === 'off'"
            :tone="page.mode === 'plaintext' ? 'warn' : 'info'"
            :title="t(page.mode === 'plaintext' ? 'encryption.key.plaintextTitle' : 'encryption.key.offTitle')"
          >
            {{ t(page.mode === 'plaintext' ? 'encryption.key.plaintext' : 'encryption.key.off') }}
          </UiNotice>

          <template v-else-if="page.state === 'none'">
            <p>{{ t('encryption.key.none') }}</p>
            <p class="quiet">
              {{ t('encryption.key.noneNext') }}
            </p>
            <div>
              <UiButton
                variant="primary"
                icon="key"
                :busy="action.busy === 'create'"
                @click="create"
              >
                {{ t('encryption.key.create') }}
              </UiButton>
            </div>
          </template>

          <UiNotice
            v-else-if="page.state === 'key_missing'"
            tone="error"
            :title="t('encryption.key.missingTitle')"
          >
            {{ t('encryption.key.missing') }}
          </UiNotice>

          <UiNotice
            v-else-if="page.state === 'classic'"
            tone="error"
            :title="t('encryption.key.classicTitle')"
          >
            {{ t('encryption.key.classic') }}
          </UiNotice>

          <template v-else-if="page.state === 'unconfirmed'">
            <UiNotice
              tone="warn"
              :title="t('encryption.key.saveTitle')"
            >
              {{ t('encryption.key.save') }}
            </UiNotice>
            <ol class="enc-steps">
              <li>
                {{ t('encryption.key.stepShow') }}
                <UiCode
                  :code="SHOW_KEY"
                  :copy-label="t('encryption.copyCommand')"
                  :copied-label="t('secret.copied')"
                />
              </li>
              <li>{{ t('encryption.key.stepStore') }}</li>
              <li>{{ t('encryption.key.stepConfirm') }}</li>
            </ol>
            <template v-if="page.recipients.length > 1">
              <UiNotice tone="warn">
                {{ t('encryption.key.others') }}
              </UiNotice>
              <UiTable
                :columns="peopleColumns"
                :rows="page.recipients"
                :row-key="(r) => r.id"
                :caption="t('encryption.people.title')"
              >
                <template #cell-name="{ row }">
                  {{ nameOf(row) }}
                </template>
                <template #cell-id="{ row }">
                  {{ shortID(row.id) }}
                </template>
              </UiTable>
            </template>
            <div>
              <UiButton
                variant="primary"
                icon="ok"
                :busy="action.busy === 'confirm'"
                @click="confirm"
              >
                {{ t('encryption.key.confirm') }}
              </UiButton>
            </div>
          </template>

          <template v-else>
            <div>
              <UiBadge
                tone="ok"
                :label="t('encryption.key.ready')"
              />
            </div>
            <p>{{ t(page.key_source === 'variable' ? 'encryption.key.readyVariable' : 'encryption.key.readyFile') }}</p>
            <UiNotice v-if="page.classic">
              {{ t('encryption.key.alsoClassic') }}
            </UiNotice>
            <UiDetails :summary="t('encryption.key.again')">
              <UiCode
                :code="SHOW_KEY"
                :copy-label="t('encryption.copyCommand')"
                :copied-label="t('secret.copied')"
              />
              <p class="quiet">
                {{ t('encryption.key.againHint') }}
              </p>
            </UiDetails>
          </template>

          <EncryptionResult
            v-if="action.place === 'key'"
            :error="action.error"
            :done="action.done"
            :skipped="action.skipped"
          />
        </div>
      </UiBox>

      <UiBox
        v-if="review || (action.place === 'review' && (action.done || action.error))"
        :title="t('encryption.review.title')"
      >
        <div class="enc-stack">
          <UiNotice
            v-if="review?.problem"
            tone="warn"
            :title="t('encryption.review.problemTitle')"
          >
            {{ t(`encryption.review.${review.problem}`) }}
          </UiNotice>
          <template v-else-if="review">
            <UiNotice
              tone="warn"
              :title="t('encryption.review.askTitle')"
            >
              {{ t('encryption.review.ask') }}
            </UiNotice>
            <ul
              class="enc-changes"
              :aria-label="t('encryption.review.title')"
            >
              <li
                v-for="r in changes"
                :key="r.id"
              >
                <UiBadge
                  :tone="r.kind === 'added' ? 'warn' : 'info'"
                  :icon="r.kind === 'added' ? 'plus' : 'minus'"
                  variant="plain"
                  :label="t(`encryption.review.${r.kind}`, { name: r.kind === 'added' ? t('encryption.people.unnamed') : nameOf(r) })"
                />
                <code>{{ shortID(r.id) }}</code>
                <span
                  v-if="r.kind === 'added' && r.refused"
                  class="enc-refused"
                >{{ t('encryption.review.refused') }}</span>
              </li>
            </ul>
            <div class="enc-buttons">
              <UiButton
                :busy="action.busy === 'reject'"
                @click="decide(false)"
              >
                {{ t('encryption.review.reject') }}
              </UiButton>
              <UiButton
                v-if="canAccept"
                variant="danger"
                :busy="action.busy === 'accept'"
                @click="decide(true)"
              >
                {{ t('encryption.review.accept') }}
              </UiButton>
            </div>
          </template>
          <EncryptionResult
            v-if="action.place === 'review'"
            :error="action.error"
            :done="action.done"
            :skipped="action.skipped"
          />
        </div>
      </UiBox>

      <UiBox
        v-if="ready"
        :title="t('encryption.people.title')"
      >
        <div class="enc-stack">
          <p>{{ t('encryption.people.intro') }}</p>
          <UiNotice v-if="page.recipients.length === 1">
            {{ t('encryption.people.onlyOwn') }}
          </UiNotice>
          <UiTable
            :columns="peopleColumns"
            :rows="page.recipients"
            :row-key="(r) => r.id"
            :caption="t('encryption.people.title')"
          >
            <template #cell-name="{ row }">
              {{ nameOf(row) }}
            </template>
            <template #cell-id="{ row }">
              {{ shortID(row.id) }}
            </template>
            <template #cell-added="{ row }">
              <TimeText :iso="row.added" />
            </template>
            <template #cell-action="{ row }">
              <UiButton
                v-if="!row.own"
                size="sm"
                variant="quiet"
                :busy="action.busy === `remove ${row.id}`"
                :aria-label="t('encryption.people.remove', { name: nameOf(row) })"
                @click="remove(row)"
              >
                {{ t('machines.form.remove') }}
              </UiButton>
            </template>
          </UiTable>
          <h3 class="enc-sub">
            {{ t('encryption.people.addTitle') }}
          </h3>
          <p>{{ t('encryption.people.addIntro') }}</p>
          <UiCode
            :code="NEW_KEY"
            :copy-label="t('encryption.copyCommand')"
            :copied-label="t('secret.copied')"
          />
          <form
            class="enc-stack"
            novalidate
            @submit.prevent="add"
          >
            <UiTextField
              v-model="form.name"
              :label="t('encryption.people.newName')"
              :hint="t('encryption.people.newNameHint')"
              :error="nameProblem ? t('encryption.people.nameProblem') : undefined"
              autocomplete="off"
              maxlength="64"
            />
            <UiTextArea
              v-model="form.key"
              :label="t('encryption.people.newKey')"
              :hint="t('encryption.people.newKeyHint')"
              :error="keyProblem ? t(`encryption.people.keyProblem.${keyProblem}`) : undefined"
              mono
              spellcheck="false"
            />
            <div>
              <UiButton
                type="submit"
                icon="plus"
                :busy="action.busy === 'add'"
                :disabled="!canAdd"
              >
                {{ t('encryption.people.add') }}
              </UiButton>
            </div>
          </form>
          <EncryptionResult
            v-if="action.place === 'people'"
            :error="action.error"
            :done="action.done"
            :skipped="action.skipped"
          />
        </div>
      </UiBox>

      <UiBox
        :title="t('encryption.files.title')"
        :meta="files.length ? t('encryption.files.count', { count: files.length }) : undefined"
      >
        <div class="enc-stack">
          <p>{{ t('encryption.files.intro') }}</p>
          <UiNotice
            v-if="readable"
            tone="warn"
            :title="t('encryption.files.readableTitle')"
          >
            {{ t(ready ? 'encryption.files.readable' : 'encryption.files.readableLater') }}
          </UiNotice>
          <UiNotice
            v-if="lost"
            tone="warn"
            :title="t('encryption.files.lostTitle')"
          >
            {{ t('encryption.files.lost') }}
          </UiNotice>
          <UiNotice
            v-if="stray.length"
            tone="warn"
            :title="t('encryption.files.strayTitle')"
          >
            {{ t('encryption.files.stray') }}
            <template
              v-for="(p, i) in stray"
              :key="p"
            >
              {{ i ? ', ' : ' ' }}<code class="enc-stray">{{ p }}</code>
            </template>
          </UiNotice>
          <UiTable
            :columns="fileColumns"
            :rows="files"
            :row-key="(f) => f.path"
            :caption="t('encryption.files.title')"
            :empty="t('encryption.files.empty')"
          >
            <template #cell-state="{ row }">
              <UiBadge
                :tone="tones[row.state] ?? 'quiet'"
                variant="plain"
                :label="t(`encryption.files.states.${row.state}`)"
              />
            </template>
            <template #cell-action="{ row }">
              <UiButton
                v-if="ready && canEncrypt(row)"
                size="sm"
                icon="key"
                :busy="action.busy === `encrypt ${row.path}`"
                :aria-label="t('encryption.files.encryptOne', { path: row.path })"
                @click="encrypt([row])"
              >
                {{ t('encryption.files.encrypt') }}
              </UiButton>
            </template>
          </UiTable>
          <div v-if="ready && open.length > 1">
            <UiButton
              variant="primary"
              icon="key"
              :busy="action.busy === 'encrypt'"
              @click="encrypt(open)"
            >
              {{ t('encryption.files.encryptAll', { count: open.length }) }}
            </UiButton>
          </div>
          <EncryptionResult
            v-if="action.place === 'files'"
            :error="action.error"
            :done="action.done"
            :skipped="action.skipped"
          />
        </div>
      </UiBox>
    </template>
    <p
      v-else-if="!loadError"
      class="quiet"
    >
      {{ t('common.loading') }}
    </p>
  </section>
</template>

<style scoped>
.enc-stray {
  overflow-wrap: anywhere;
}

.encryption,
.enc-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.enc-stack > p {
  max-width: 70ch;
  margin: 0;
}

.enc-steps {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin: 0;
  padding-inline-start: var(--space-5);
}

.enc-changes {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.enc-changes li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2) var(--space-3);
}

.enc-refused {
  color: var(--color-text-muted);
}

.enc-buttons {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.enc-sub {
  margin: 0;
  font-size: var(--text-md);
}
</style>
