<script setup lang="ts">
// Deploying a stack (B2.1): the host first checks the files of the repository (D-183); the
// dialog then shows what Compose said of them, the access the services would get on the host
// with what is new since the last deploy (D-176), and the services someone stopped, which stay
// stopped unless the person asks (D-179). A deploy that gains access asks for the password
// again. The page of the job follows the deploy.
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError } from '../api'
import { deploy, dockerSocket, holdsDir, previewDeploy, sameAccess, type Access, type Overwrite, type Preview } from '../deploy'
import { defaultDir } from '../stacks'
import { errorText } from '../format'
import { useText } from '../i18n'
import UiBadge from './ui/UiBadge.vue'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'

const props = defineProps<{
  host: string
  stack: string
  /** The stacks directory of the host, as its last scan named it. */
  stacksDir?: string
}>()
const { t, te, locale } = useText()
const router = useRouter()
const dialog = ref<DialogHandle>()

const preview = ref<Preview | null>(null)
const checking = ref(false)
const busy = ref(false)
const failure = ref('')
const startStopped = ref(false)
/** The containers of services the files no longer have go too (D-189): only when ticked. */
const removeOrphans = ref(false)
/** The last deploy changed between the check and the click: the dialog checked again. */
const changed = ref(false)
/** Counts the openings, so that the answer of an earlier check does not land in a later one. */
let round = 0

/** Files changed on the host that this deploy overwrites with the repository (O-17). */
const overwrite = ref<Overwrite[]>([])
/** The commits the files to overwrite were compared with. */
const compared = ref<string[]>([])

/** open shows the dialog and lets the host check the files; files names those changed on the
 *  host that the deploy is to overwrite, with the checksum of what the host has, commits the
 *  commits they were compared with. */
function open(files: Overwrite[] = [], commits: string[] = []) {
  overwrite.value = files
  compared.value = [...commits]
  startStopped.value = false
  removeOrphans.value = false
  changed.value = false
  busy.value = false
  dialog.value?.open()
  void check()
}
defineExpose({ open })

/** check lets the host check the files and shows what it found. */
async function check() {
  const mine = ++round
  preview.value = null
  failure.value = ''
  checking.value = true
  try {
    const p = await previewDeploy(props.host, props.stack)
    if (mine === round) {
      preview.value = p
    }
  } catch (e) {
    if (mine === round) {
      failure.value = errorText(e, t, te, locale.value)
    }
  } finally {
    if (mine === round) {
      checking.value = false
    }
  }
}

function close() {
  round++
  dialog.value?.close()
}

const short = (c?: string) => (c ?? '').slice(0, 7)
const gained = (a: Access) => !!preview.value?.gained.some((g) => sameAccess(a, g))
/** A bind of the stacks directory or of a folder above it: the service may change every stack.
 *  Before the first scan the host has named no folder: then the usual one counts. */
const allStacks = (a: Access) => a.kind === 'bind' && !dockerSocket(a.detail) && holdsDir(a.detail ?? '', props.stacksDir || defaultDir)
const socket = (a: Access) => a.kind === 'bind' && dockerSocket(a.detail)
const accessText = (a: Access) => t(`stacks.deploy.kinds.${a.kind}`, { detail: a.detail ?? '' })
/** Every service is stopped: without the box the deploy writes the files and starts nothing (D-179). */
const allStopped = computed(() => !!preview.value?.stopped.length && !preview.value.running.length)
/** Every service stays stopped: without up, leftover containers stay too (D-189). */
const nothingStarts = computed(() => allStopped.value && !startStopped.value)
const canSend = computed(() => !!preview.value && !preview.value.error && !checking.value)

async function send() {
  const p = preview.value
  if (!p || busy.value || p.error) {
    return
  }
  busy.value = true
  failure.value = ''
  const orphans = removeOrphans.value && !!p.orphans?.length && !nothingStarts.value
  const input = { commit: p.commit, allowed: p.access, start_stopped: startStopped.value, overwrite: overwrite.value, ...(orphans ? { remove_orphans: true } : {}) }
  try {
    const res = await deploy(props.host, props.stack, input, p.gained.length > 0)
    close()
    await router.push({ name: 'job', params: { id: res.job } })
  } catch (e) {
    if (e instanceof ApiError && e.code === 'deploy.confirm_needed') {
      // The last deploy changed since the check, and now this one gains access: check again,
      // so that the dialog marks what is new before anyone confirms it (D-176).
      busy.value = false
      changed.value = true
      await check()
      return
    }
    failure.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiDialog
    ref="dialog"
    wide
    :title="t('stacks.deploy.title', { stack })"
    @close="close"
  >
    <p
      v-if="checking"
      role="status"
    >
      {{ t('stacks.deploy.checking', { host }) }}
    </p>
    <UiNotice
      v-if="changed"
      tone="warn"
      role="alert"
    >
      {{ t('stacks.deploy.changed') }}
    </UiNotice>
    <UiNotice
      v-if="overwrite.length"
      tone="warn"
      :title="t('stacks.deploy.overwriteTitle', { count: overwrite.length })"
    >
      <span class="lines">
        <span>{{ t('stacks.deploy.overwrite') }}</span>
        <code
          v-for="o in overwrite"
          :key="o.path"
        >{{ o.path }}</code>
      </span>
    </UiNotice>
    <template v-if="preview">
      <UiNotice
        v-if="overwrite.length && compared.some((c) => c !== preview?.commit)"
        tone="warn"
        :title="t('stacks.deploy.newerTitle')"
      >
        {{ t('stacks.deploy.newer', { commit: short(preview.commit) }) }}
      </UiNotice>
      <p>{{ t('stacks.deploy.intro', { commit: short(preview.commit), host }) }}</p>
      <p class="quiet">
        {{ preview.last_commit ? t('stacks.deploy.last', { commit: short(preview.last_commit) }) : t('stacks.deploy.never') }}
      </p>
      <UiNotice
        v-if="preview.error"
        tone="error"
        :title="t('stacks.deploy.configError')"
      >
        <pre class="deploy-error">{{ preview.error }}</pre>
      </UiNotice>
      <template v-else>
        <h3 class="deploy-head">
          {{ t('stacks.deploy.accessTitle') }}
        </h3>
        <p v-if="!preview.access.length">
          {{ t('stacks.deploy.accessNone') }}
        </p>
        <template v-else>
          <p>{{ t('stacks.deploy.accessIntro') }}</p>
          <ul class="deploy-access">
            <li
              v-for="a in preview.access"
              :key="`${a.service}|${a.kind}|${a.detail ?? ''}`"
            >
              <span><strong>{{ a.service }}</strong>: {{ accessText(a) }}</span>
              <UiBadge
                v-if="gained(a)"
                tone="warn"
                :label="t('stacks.deploy.gained')"
              />
              <span
                v-if="allStacks(a)"
                class="deploy-all"
              >{{ t('stacks.deploy.allStacks', { service: a.service }) }}</span>
              <span
                v-if="socket(a)"
                class="deploy-all"
              >{{ t('stacks.deploy.socket', { service: a.service }) }}</span>
            </li>
          </ul>
        </template>
        <UiNotice
          v-if="preview.gained.length"
          tone="warn"
        >
          {{ t('stacks.deploy.gainedNotice', { count: preview.gained.length }) }}
        </UiNotice>
        <template v-if="preview.stopped.length">
          <h3 class="deploy-head">
            {{ t('stacks.deploy.stoppedTitle') }}
          </h3>
          <p>{{ t('stacks.deploy.stopped', { services: preview.stopped.join(', ') }) }}</p>
          <p v-if="allStopped && !startStopped">
            {{ t('stacks.deploy.allStopped') }}
          </p>
          <UiCheck
            v-model="startStopped"
            :label="t('stacks.deploy.startStopped')"
            :hint="t('stacks.deploy.startStoppedHint')"
          />
        </template>
        <template v-if="preview.orphans?.length">
          <h3 class="deploy-head">
            {{ t('stacks.deploy.orphansTitle') }}
          </h3>
          <p>{{ t('stacks.deploy.orphans', { services: preview.orphans.join(', ') }) }}</p>
          <p v-if="nothingStarts">
            {{ t('stacks.deploy.orphansStay') }}
          </p>
          <UiCheck
            v-else
            v-model="removeOrphans"
            :label="t('stacks.deploy.removeOrphans')"
            :hint="t('stacks.deploy.removeOrphansHint')"
          />
        </template>
      </template>
    </template>
    <UiNotice
      v-if="failure"
      tone="error"
      role="alert"
    >
      {{ failure }}
    </UiNotice>
    <template #actions>
      <UiButton
        variant="quiet"
        @click="close"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        variant="primary"
        icon="refresh"
        :disabled="!canSend"
        :busy="busy || checking"
        @click="send"
      >
        {{ t('stacks.deploy.submit') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.deploy-head {
  margin: 0;
  font-size: var(--text-md);
}

.deploy-access {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding-inline-start: var(--space-5);
}

.deploy-access li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.deploy-all {
  flex-basis: 100%;
  color: var(--color-amber-text);
}

.deploy-error {
  max-height: 16rem;
  margin: var(--space-2) 0 0;
  overflow: auto;
  font-family: var(--font-mono);
  font-size: var(--text-mono);
  white-space: pre-wrap;
}
</style>
