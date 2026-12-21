<script setup lang="ts">
// A list of findings (D-122), on the page "Findings" and in the tab of a host: per finding the
// level as symbol and word, title, where, what it means and what to do; for a shown finding
// the button "Hide" with a dialog that asks for the reason (D-118), for a hidden one where
// and why it was hidden and, if the file of the host hides it, "Show again".
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { RouterLink } from 'vue-router'
import { on } from '../events'
import { errorText } from '../format'
import { entryOf, findingLink, findingText, hideFinding, hideable, levelLook, sameEntry, showFinding, type Finding } from '../findings'
import { useText } from '../i18n'
import { secretPlace } from '../stacks'
import { listTasks, newTaskQuery, openFor, type Link, type Task } from '../tasks'
import SecretMove from './SecretMove.vue'
import TimeText from './TimeText.vue'
import UiBadge from './ui/UiBadge.vue'
import UiButton from './ui/UiButton.vue'
import UiDialog, { type DialogHandle } from './ui/UiDialog.vue'
import UiNotice from './ui/UiNotice.vue'
import UiTextArea from './ui/UiTextArea.vue'

const props = withDefaults(
  defineProps<{
    items: Finding[]
    /** The hidden findings of the same hosts: a new reason replaces theirs for one entry. */
    hidden?: Finding[]
    /** Name the host of each finding: on the page of all hosts. */
    withHost?: boolean
    /** Level of the titles in the outline of the page. */
    level?: 3 | 4
  }>(),
  { hidden: () => [], level: 3 },
)
const emit = defineEmits<{ changed: [] }>()
const { t, te, locale } = useText()
const id = useId()

// Tasks for findings (6.26, D-160): a finding with an open task links to it, else a button
// starts a new one, linked to the finding and its object.
const tasks = ref<Task[]>([])
async function loadTasks() {
  try {
    tasks.value = (await listTasks()).tasks ?? []
  } catch {
    // without the tasks every finding offers a new one
  }
}
onMounted(() => void loadTasks())
const offs = [on('repo', () => void loadTasks())]
onBeforeUnmount(() => offs.forEach((off) => off()))

function taskLinks(f: Finding): Link[] {
  const ref: Link = { finding: { code: f.code, kind: f.kind, object: f.object, ...(f.agent ? { host: f.agent } : {}) } }
  const host = f.agent
  switch (f.kind) {
    case 'container':
    case 'network':
    case 'volume':
      return host ? [ref, { host, [f.kind]: f.object }] : [ref]
    case 'machine':
      return [ref, { machine: f.object }]
  }
  return host ? [ref, { host }] : [ref]
}
function taskOf(f: Finding): Task | undefined {
  return openFor(tasks.value, taskLinks(f)[0]!)[0]
}
function newTask(f: Finding) {
  return { path: '/tasks/new', query: newTaskQuery(taskLinks(f), findingText(f, 'title', t, te), 'finding') }
}

// A password in a Compose file in the repository can go into the .env of its stack (D-163).
const mover = ref<{ open: (p: NonNullable<ReturnType<typeof secretPlace>>) => void } | null>(null)

const key = (f: Finding) => `${f.agent}\u0000${f.code}\u0000${f.kind}\u0000${f.object}`
const heading = computed(() => `h${props.level}`)

/** What the finding is about, as the kind and the name. */
function where(f: Finding): string {
  return t(`findings.kinds.${f.kind}`, { name: f.object })
}

// Hiding: the reason is required (D-118). One entry of the host's file has one reason for all
// its codes, so an earlier reason of the same container or network is offered again.
const dialog = ref<DialogHandle>()
const target = ref<Finding | null>(null)
const reason = ref('')
const earlier = ref('')
const failure = ref('')
const busy = ref(false)

function entryName(f: Finding): string {
  return entryOf(f)
}

function openHide(f: Finding) {
  target.value = f
  const had = props.hidden.find((h) => h.hidden?.by === 'agent' && sameEntry(h, f))
  earlier.value = had?.hidden?.reason ?? ''
  reason.value = earlier.value
  failure.value = ''
  dialog.value?.open()
}

async function submitHide() {
  const f = target.value
  if (!f || busy.value) {
    return
  }
  if (!reason.value.trim()) {
    failure.value = t('findings.reasonMissing')
    return
  }
  busy.value = true
  failure.value = ''
  try {
    await hideFinding(f, reason.value.trim())
    dialog.value?.close()
    emit('changed')
  } catch (e) {
    failure.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = false
  }
}

const showing = ref('')
const showError = ref<{ key: string; text: string } | null>(null)
async function show(f: Finding) {
  showing.value = key(f)
  showError.value = null
  try {
    await showFinding(f)
    emit('changed')
  } catch (e) {
    showError.value = { key: key(f), text: errorText(e, t, te, locale.value) }
  } finally {
    showing.value = ''
  }
}
</script>

<template>
  <ul class="finding-list">
    <li
      v-for="f in items"
      :key="key(f)"
      class="finding"
      :class="`finding-${f.level}`"
    >
      <div class="finding-head">
        <UiBadge
          variant="plain"
          :tone="levelLook[f.level].tone"
          :icon="levelLook[f.level].icon"
          :label="t(`findings.levels.${f.level}`)"
        />
        <component
          :is="heading"
          class="finding-title"
        >
          {{ findingText(f, 'title', t, te) }}
        </component>
        <code class="finding-code">{{ f.code }}</code>
      </div>
      <p class="finding-where">
        <span v-if="withHost && f.agent">
          <RouterLink :to="`/hosts/${encodeURIComponent(f.agent)}`">{{ f.agent }}</RouterLink>
        </span>
        <span v-else-if="withHost">{{ t('findings.settings') }}</span>
        <span>
          <RouterLink
            v-if="findingLink(f)"
            :to="findingLink(f) ?? ''"
          >{{ where(f) }}</RouterLink>
          <template v-else>{{ where(f) }}</template>
        </span>
        <span>{{ t('findings.since') }} <TimeText
          :iso="f.first_seen"
          :relative="false"
          :icon="false"
        /></span>
      </p>
      <p class="finding-text">
        {{ findingText(f, 'text', t, te) }}
      </p>
      <p
        v-if="findingText(f, 'fix', t, te)"
        class="finding-fix"
      >
        <strong>{{ t('findings.fix') }}</strong> {{ findingText(f, 'fix', t, te) }}
      </p>
      <p
        v-if="f.params.suggest"
        class="finding-fix"
      >
        <strong>{{ t('findings.suggestion') }}</strong> {{ t('findings.suggest', { suggest: f.params.suggest }) }}
      </p>
      <UiNotice
        v-if="f.params.ignore_reason_missing === 'true'"
        tone="warn"
      >
        {{ t('findings.labelWithoutReason') }}
      </UiNotice>
      <p
        v-if="f.hidden"
        class="finding-hidden"
      >
        <strong>{{ t(`findings.hiddenBy.${f.hidden.by}`) }}</strong> {{ f.hidden.reason }}
      </p>
      <div class="finding-actions">
        <RouterLink
          v-if="taskOf(f)"
          :to="`/tasks/${encodeURIComponent(taskOf(f)!.id)}`"
        >
          {{ t('tasks.openTask') }}
        </RouterLink>
        <UiButton
          v-else
          size="sm"
          icon="task"
          :to="newTask(f)"
        >
          {{ t('tasks.create') }}
        </UiButton>
        <UiButton
          v-if="secretPlace(f)"
          size="sm"
          icon="lock"
          @click="mover?.open(secretPlace(f)!)"
        >
          {{ t('stacks.move.open') }}
        </UiButton>
        <UiButton
          v-if="!f.hidden && hideable(f)"
          size="sm"
          icon="eyeOff"
          @click="openHide(f)"
        >
          {{ t('findings.hide') }}
        </UiButton>
        <UiButton
          v-else-if="f.hidden?.by === 'agent'"
          size="sm"
          icon="eye"
          :busy="showing === key(f)"
          @click="show(f)"
        >
          {{ t('findings.show') }}
        </UiButton>
      </div>
      <UiNotice
        v-if="showError?.key === key(f)"
        tone="error"
        role="alert"
      >
        {{ showError.text }}
      </UiNotice>
    </li>
  </ul>

  <SecretMove
    ref="mover"
    @done="emit('changed')"
  />

  <UiDialog
    ref="dialog"
    :title="t('findings.hideTitle')"
    @close="dialog?.close()"
  >
    <!-- [html-validate-disable-next wcag/h32 -- the submit button in the footer of the dialog names this form with its attribute form] -->
    <form
      v-if="target"
      :id="`${id}-hide`"
      class="finding-form"
      @submit.prevent="submitHide"
    >
      <p>{{ t('findings.hideText', { title: findingText(target, 'title', t, te), name: entryName(target), host: target.agent }) }}</p>
      <UiTextArea
        v-model="reason"
        :label="t('findings.reason')"
        :hint="t('findings.reasonHint')"
        maxlength="500"
        required
      />
      <UiNotice
        v-if="earlier"
        tone="info"
      >
        {{ t('findings.reasonShared', { name: entryName(target) }) }}
      </UiNotice>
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
        variant="quiet"
        @click="dialog?.close()"
      >
        {{ t('common.cancel') }}
      </UiButton>
      <UiButton
        variant="primary"
        type="submit"
        :form="`${id}-hide`"
        :busy="busy"
      >
        {{ t('findings.hide') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.finding-list {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  list-style: none;
}

.finding {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-4);
  border-left: 3px solid var(--color-line);
}

.finding + .finding {
  border-top: 1px solid var(--color-line-soft);
}

.finding-error {
  border-left-color: var(--color-red);
}

.finding-warning {
  border-left-color: var(--color-amber);
}

.finding-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--space-1) var(--space-3);
}

.finding-title {
  flex: 1 1 14rem;
  min-width: 0;
  margin: 0;
  font-size: var(--text-md);
  font-weight: var(--weight-strong);
}

.finding-code {
  color: var(--color-text-muted);
  font-size: var(--text-xs);
}

.finding-where {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-4);
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.finding-text,
.finding-fix,
.finding-hidden {
  margin: 0;
  overflow-wrap: anywhere;
}

.finding-hidden {
  color: var(--color-text-muted);
}

.finding-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-3);
  align-items: center;
}

.finding-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}
</style>
