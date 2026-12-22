<script setup lang="ts">
// Taking a stack over into the repository (prompt 6.4, D-161), in two steps: choose the files,
// then decide about each file in which gitleaks found something that looks like a password:
// leave it out, take it over with a reason, or move the password into the encrypted .env of the
// stack (D-163). A file named like YAML and like a password, which rosdock does not read, can be
// named as a Compose file: it then goes into compose_files of the stack (D-169). The host itself
// is not changed.
import { computed, ref, useId } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import {
  MORE, UNCHECKED, adoptStack, canTake, isEnv, offered, suggested, unsureCompose, validSecretName,
  type AdoptResult, type EnvMode, type Leak, type MoveChoice, type Stack, type StackFile,
} from '../stacks'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField from './ui/UiSelectField.vue'
import UiTextArea from './ui/UiTextArea.vue'
import UiTextField from './ui/UiTextField.vue'
import { RouterLink } from 'vue-router'

type Choice = 'take' | 'skip' | 'ignore'
type Decision = 'ignore' | 'reason' | 'secret'

const props = defineProps<{
  host: string
  stack: Stack
  envMode: EnvMode
}>()
const emit = defineEmits<{ done: [result: AdoptResult] }>()
const { t, te, locale } = useText()
const id = useId()
const dialog = ref<DialogHandle>()

const step = ref<'choose' | 'decide'>('choose')
const only = ref<string[] | null>(null)
const choice = ref<Record<string, Choice>>({})
const leaks = ref<Leak[]>([])
const decision = ref<Record<string, Decision>>({})
const reasons = ref<Record<string, string>>({})
/** The name of each password to move, by path and line. */
const names = ref<Record<string, string>>({})
/** The files named like YAML and like a password that the person says are Compose files (D-169). */
const composeMarks = ref<string[]>([])
/** Why no password can go into the .env now, as the server said; '' when it can. */
const moveWhy = ref('')
const busy = ref(false)
const failure = ref('')

/** The files the dialog lists: all that a takeover can see, or the one of a row. */
const files = computed<StackFile[]>(() => {
  const all = offered(props.stack)
  return only.value ? all.filter((f) => only.value!.includes(f.path)) : all
})
const hasEnv = computed(() => files.value.some((f) => f.kind === 'secret' && isEnv(f.path)))
const leakFiles = computed(() => [...new Set(leaks.value.map((l) => l.path))])
const title = computed(() => (only.value ? t('stacks.adopt.titleFile') : t('stacks.adopt.title', { stack: props.stack.name })))

/**
 * open shows the dialog: for the whole stack with the proposal of prompt 6.4, or for one file
 * of a row with what its button says.
 */
function open(file?: { path: string; choice: Choice }) {
  only.value = file ? [file.path] : null
  const next: Record<string, Choice> = {}
  for (const f of files.value) {
    next[f.path] = file ? file.choice : suggested(f, props.envMode) ? 'take' : 'skip'
  }
  choice.value = next
  step.value = 'choose'
  leaks.value = []
  decision.value = {}
  reasons.value = {}
  names.value = {}
  composeMarks.value = []
  moveWhy.value = ''
  failure.value = ''
  dialog.value?.open()
}
defineExpose({ open })

const options = computed(() => [
  { value: 'take', label: t('stacks.adopt.choices.take') },
  { value: 'skip', label: t('stacks.adopt.choices.skip') },
  { value: 'ignore', label: t('stacks.adopt.choices.ignore') },
])

/** Why a file cannot be taken over now. */
function why(f: StackFile): string {
  if (f.reserved) {
    return t('stacks.reserved')
  }
  if (f.kind === 'secret' && isEnv(f.path)) {
    return t(`stacks.adopt.env.${props.envMode}`)
  }
  if (f.kind === 'secret') {
    return t('stacks.adopt.secretLater')
  }
  return t('stacks.tooLarge')
}

/** The paths of the listed files with the choice c; only those that can go in are taken. */
function chosen(c: Choice) {
  return files.value.filter((f) => choice.value[f.path] === c && canTake(f, props.envMode)).map((f) => f.path)
}

async function send() {
  if (busy.value) {
    return
  }
  let paths = chosen('take')
  let ignore = chosen('ignore')
  const why: Record<string, string> = {}
  const secrets: Record<string, MoveChoice[]> = {}
  if (step.value === 'decide') {
    for (const p of leakFiles.value) {
      if (decision.value[p] === 'secret') {
        const list: MoveChoice[] = []
        for (const l of linesOf(p)) {
          const n = (names.value[key(l)] ?? '').trim()
          if (!validSecretName(n)) {
            failure.value = t('stacks.adopt.nameInvalid', { path: p, line: l.line })
            return
          }
          list.push({ line: l.line, name: n })
        }
        secrets[p] = list
      } else if (decision.value[p] === 'reason') {
        const r = (reasons.value[p] ?? '').trim()
        if (!r) {
          failure.value = t('stacks.adopt.reasonMissing', { path: p })
          return
        }
        why[p] = r
      } else {
        paths = paths.filter((x) => x !== p)
        ignore = [...ignore, p]
      }
    }
  }
  if (paths.length + ignore.length === 0) {
    failure.value = t('stacks.adopt.nothing')
    return
  }
  // The .env of the host comes along, or the one in the repository would hold only the moved passwords.
  const env = envOfHost.value
  if (Object.keys(secrets).length && env && !paths.includes(env) && !ignore.includes(env)) {
    paths = [...paths, env]
  }
  busy.value = true
  failure.value = ''
  try {
    const marks = composeMarks.value.filter((p) => files.value.some((f) => f.path === p && unsureCompose(f)))
    const res = await adoptStack(props.host, props.stack.name, { paths, ignore, reasons: why, secrets, compose_files: marks })
    if (res.leaks.length) {
      leaks.value = res.leaks
      moveWhy.value = res.move_why ?? ''
      for (const l of res.leaks) {
        names.value[key(l)] ??= l.name ?? ''
      }
      const next: Record<string, Decision> = {}
      for (const p of leakFiles.value) {
        const was = decision.value[p]
        next[p] = was && (was !== 'secret' || canMove(p)) ? was : canMove(p) ? 'secret' : 'ignore'
      }
      decision.value = next
      step.value = 'decide'
      return
    }
    dialog.value?.close()
    emit('done', res)
  } catch (e) {
    failure.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}

const linesOf = (p: string) => leaks.value.filter((l) => l.path === p)
const key = (l: Leak) => `${l.path}:${l.line}`
/** How the Compose file in the repository names the password: ${NAME}. */
const reference = (n?: string) => `\${${(n ?? '').trim() || 'NAME'}}`
/** Every place gitleaks found in the file p can go into the .env. */
const movable = (p: string) => linesOf(p).every((l) => l.movable)
/** rosdock, not Compose, fills the passwords of the file p in again (D-165). */
const onDeploy = (p: string) => linesOf(p).some((l) => l.on_deploy)
/** movable, and the server can encrypt now. */
const canMove = (p: string) => movable(p) && !moveWhy.value
/** The .env next to the Compose files of the stack, on the host and not in the repository yet. */
const envOfHost = computed(() => {
  const f = offered(props.stack).find((x) => x.path === '.env' && x.state === 'only-host')
  return f && canTake(f, props.envMode) ? f.path : ''
})
</script>

<template>
  <UiDialog
    ref="dialog"
    wide
    :title="title"
    @close="dialog?.close()"
  >
    <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
    <form
      :id="`${id}-adopt`"
      class="adopt"
      novalidate
      @submit.prevent="send"
    >
      <template v-if="step === 'choose'">
        <p>{{ t('stacks.adopt.intro', { stack: stack.name, host }) }}</p>
        <UiNotice
          v-if="hasEnv && envMode === 'no-key'"
          tone="info"
        >
          {{ t('stacks.adopt.envNoKey') }}
          <RouterLink to="/settings/encryption">
            {{ t('stacks.adopt.envSetup') }}
          </RouterLink>
        </UiNotice>
        <UiNotice
          v-if="hasEnv && envMode === 'plaintext'"
          tone="warn"
        >
          {{ t('stacks.adopt.envPlain') }}
        </UiNotice>
        <ul class="adopt-files">
          <li
            v-for="f in files"
            :key="f.path"
            class="adopt-file"
          >
            <span class="adopt-name">
              <code>{{ f.path }}</code>
              <span class="quiet">{{ t(`stacks.kinds.${f.kind}`) }}</span>
            </span>
            <UiSelectField
              v-if="canTake(f, envMode)"
              v-model="choice[f.path]"
              :label="t('stacks.adopt.choiceFor', { path: f.path })"
              hide-label
              :options="options"
              width="16rem"
            />
            <span
              v-else
              class="quiet adopt-why"
            >{{ why(f) }}</span>
            <UiCheck
              v-if="unsureCompose(f)"
              v-model="composeMarks"
              class="adopt-compose"
              :value="f.path"
              :label="t('stacks.compose.mark', { path: f.path })"
              :hint="t('stacks.compose.markHint', { path: f.path })"
            />
          </li>
        </ul>
        <p class="quiet">
          {{ t('stacks.adopt.checked') }}
        </p>
      </template>
      <template v-else>
        <UiNotice tone="warn">
          {{ t('stacks.adopt.leaksIntro', { count: leakFiles.length }) }}
        </UiNotice>
        <UiCheckGroup
          v-for="p in leakFiles"
          :key="p"
          :label="p"
        >
          <ul class="adopt-lines">
            <li
              v-for="l in linesOf(p)"
              :key="`${l.line}-${l.rule}`"
            >
              {{ l.rule === UNCHECKED ? t('stacks.adopt.unchecked') : l.rule === MORE ? t('stacks.adopt.moreLeaks') : t('stacks.adopt.leakLine', { line: l.line, rule: l.rule }) }}
            </li>
          </ul>
          <UiCheck
            v-if="movable(p)"
            v-model="decision[p]"
            type="radio"
            :name="`${id}-${p}`"
            value="secret"
            :disabled="!!moveWhy"
            :label="t('stacks.adopt.decide.secret')"
            :hint="moveWhy ? t(`stacks.adopt.secretWhy.${moveWhy}`) : t(onDeploy(p) ? 'stacks.adopt.decide.secretHintConfig' : 'stacks.adopt.decide.secretHint')"
          />
          <p
            v-if="movable(p) && moveWhy === 'no-key'"
            class="adopt-setup"
          >
            <RouterLink to="/settings/encryption">
              {{ t('stacks.adopt.envSetup') }}
            </RouterLink>
          </p>
          <template v-if="decision[p] === 'secret'">
            <UiTextField
              v-for="l in linesOf(p)"
              :key="key(l)"
              v-model="names[key(l)]"
              :label="t('stacks.adopt.secretName', { line: l.line })"
              :hint="t('stacks.adopt.secretNameHint', { ref: reference(names[key(l)]) })"
              :error="names[key(l)] && !validSecretName(names[key(l)]!.trim()) ? t('stacks.adopt.nameForm') : undefined"
              autocomplete="off"
              maxlength="64"
              required
              width="20rem"
            />
          </template>
          <UiCheck
            v-model="decision[p]"
            type="radio"
            :name="`${id}-${p}`"
            value="ignore"
            :label="t('stacks.adopt.decide.ignore')"
            :hint="t('stacks.adopt.decide.ignoreHint')"
          />
          <UiCheck
            v-model="decision[p]"
            type="radio"
            :name="`${id}-${p}`"
            value="reason"
            :label="t('stacks.adopt.decide.reason')"
            :hint="t('stacks.adopt.decide.reasonHint')"
          />
          <UiTextArea
            v-if="decision[p] === 'reason'"
            v-model="reasons[p]"
            :label="t('stacks.adopt.reason', { path: p })"
            :hint="t('findings.reasonHint')"
            maxlength="500"
            required
          />
        </UiCheckGroup>
      </template>
      <UiNotice
        v-if="failure"
        tone="error"
        role="alert"
      >
        {{ failure }}
      </UiNotice>
    </form>
    <template #actions>
      <UiButton
        v-if="step === 'decide'"
        variant="quiet"
        @click="step = 'choose'"
      >
        {{ t('common.back') }}
      </UiButton>
      <UiButton
        variant="quiet"
        @click="dialog?.close()"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        variant="primary"
        type="submit"
        icon="git"
        :form="`${id}-adopt`"
        :busy="busy"
      >
        {{ t('stacks.adopt.submit') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.adopt {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.adopt > p {
  margin: 0;
}

.adopt-files,
.adopt-lines {
  margin: 0;
  padding: 0;
  list-style: none;
}

.adopt-files {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.adopt-file {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-1) var(--space-3);
  min-width: 0;
}

.adopt-name {
  display: flex;
  flex-direction: column;
  min-width: 0;
  overflow-wrap: anywhere;
}

.adopt-why {
  max-width: 24rem;
}

.adopt-compose {
  flex-basis: 100%;
}

.adopt-lines {
  font-family: var(--font-mono);
  font-size: var(--text-sm);
}

.adopt-setup {
  margin: 0;
}
</style>
