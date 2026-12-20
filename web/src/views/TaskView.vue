<script setup lang="ts">
// One task (6.26, D-160): its text with check boxes to click, its links, done or open again,
// edit and delete. A repeating task done outside the UI offers its next one.
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import TaskLinks from '../components/TaskLinks.vue'
import TaskMarkdown from '../components/TaskMarkdown'
import TimeText from '../components/TimeText.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiChip from '../components/ui/UiChip.vue'
import UiDialog, { type DialogHandle } from '../components/ui/UiDialog.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import { ApiError } from '../api'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { addNext, checkBox, deleteTask, dueState, formatDay, getTask, listTasks, setDone, type Task } from '../tasks'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const id = useId()
const task = ref<Task | null>(null)
const today = ref('')
const error = ref<unknown>(null)
const busy = ref(false)
const next = ref('')
const dialog = ref<DialogHandle>()

const taskID = computed(() => String(route.params.id ?? ''))

async function load() {
  try {
    const [tk, list] = await Promise.all([getTask(taskID.value), listTasks()])
    task.value = tk
    today.value = list.today
  } catch (e) {
    error.value = e
    if (e instanceof ApiError && e.code === 'task.not_found') {
      task.value = null
    }
  }
}
watch(taskID, () => {
  task.value = null
  next.value = ''
  error.value = null
  void load()
}, { immediate: true })
const offs = [on('repo', () => { if (!busy.value) void load() })]
onBeforeUnmount(() => offs.forEach((off) => off()))

/** run sends one change; a conflict loads the new state, which the notice explains. */
async function run(fn: () => Promise<unknown>) {
  busy.value = true
  try {
    await fn()
    error.value = null
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
    await load()
  }
}

const done = computed(() => task.value?.status === 'done')
const due = computed(() => (task.value ? dueState(task.value, today.value) : 'none'))
const dueText = computed(() => {
  const d = task.value?.due
  if (!d) {
    return ''
  }
  if (due.value === 'overdue') {
    return t('tasks.due.overdue', { date: formatDay(d, locale.value) })
  }
  return due.value === 'today' ? t('tasks.due.today') : t('tasks.due.on', { date: formatDay(d, locale.value) })
})
// A repeating task that is done keeps its repeat only when it was done outside the UI (D-160).
const missingNext = computed(() => done.value && !!task.value?.repeat)

function toggleDone() {
  const tk = task.value!
  void run(async () => {
    const r = await setDone(tk, !done.value)
    next.value = r.next
  })
}

function createNext() {
  const tk = task.value!
  void run(async () => {
    next.value = (await addNext(tk)).next
  })
}

function toggleBox(line: number, want: boolean, checked: boolean) {
  const tk = task.value!
  void run(() => checkBox(tk, line, want, checked))
}

async function remove() {
  const tk = task.value!
  busy.value = true
  try {
    await deleteTask(tk)
    dialog.value?.close()
    await router.push('/tasks')
  } catch (e) {
    error.value = e
    dialog.value?.close()
    await load()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="page task">
    <UiPageHeader
      :title="task?.title ?? t('tasks.title')"
      variant="detail"
      icon="task"
      :path="[{ label: t('tasks.title'), to: '/tasks' }]"
    >
      <template
        v-if="task"
        #status
      >
        <span :class="['state', { done }]">{{ done ? t('tasks.status.done') : t('tasks.status.open') }}</span>
      </template>
      <template
        v-if="task"
        #actions
      >
        <UiButton
          :variant="done ? 'secondary' : 'primary'"
          :icon="done ? 'refresh' : 'ok'"
          :busy="busy"
          @click="toggleDone"
        >
          {{ done ? t('tasks.reopen') : t('tasks.done') }}
        </UiButton>
        <UiButton
          variant="secondary"
          :to="`/tasks/${encodeURIComponent(task.id)}/edit`"
        >
          {{ t('tasks.edit') }}
        </UiButton>
        <UiButton
          variant="danger"
          @click="dialog?.open()"
        >
          {{ t('tasks.delete') }}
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
      v-if="next"
      tone="ok"
      role="status"
    >
      {{ t('tasks.next.created') }}
      <template #action>
        <UiButton
          variant="secondary"
          size="sm"
          :to="`/tasks/${encodeURIComponent(next)}`"
        >
          {{ t('tasks.next.open') }}
        </UiButton>
      </template>
    </UiNotice>
    <UiNotice
      v-else-if="missingNext"
      tone="info"
      :title="t('tasks.next.title')"
    >
      {{ t('tasks.next.text') }}
      <template #action>
        <UiButton
          variant="secondary"
          size="sm"
          :busy="busy"
          @click="createNext"
        >
          {{ t('tasks.next.create') }}
        </UiButton>
      </template>
    </UiNotice>
    <template v-if="task">
      <div class="facts">
        <span :class="['prio', task.priority]">{{ t('tasks.filter.priority') }}: {{ t(`tasks.priority.${task.priority}`) }}</span>
        <span
          v-if="dueText"
          :class="['due', due]"
        >{{ dueText }}</span>
        <span v-if="task.repeat">{{ t(`tasks.repeat.${task.repeat}`) }}</span>
        <UiChip
          v-for="tag in task.tags"
          :key="tag"
          :label="tag"
        />
      </div>
      <UiBox
        v-if="task.links.length"
        :title="t('tasks.links')"
      >
        <TaskLinks
          :links="task.links"
          :gone="task.gone"
        />
      </UiBox>
      <UiBox :title="t('tasks.text')">
        <TaskMarkdown
          v-if="task.body"
          :source="task.body"
          interactive
          :busy="busy"
          @toggle="toggleBox"
        />
        <p
          v-else
          class="muted"
        >
          {{ t('tasks.noText') }}
        </p>
      </UiBox>
      <p class="stamps">
        <span>{{ t('tasks.created', { by: task.created.by, time: '' }) }}<TimeText :iso="task.created.at" /></span>
        <span v-if="task.done">{{ t('tasks.doneBy', { by: task.done.by, time: '' }) }}<TimeText :iso="task.done.at" /></span>
      </p>
      <UiDialog
        ref="dialog"
        :title="t('tasks.deleteTitle')"
        @close="dialog?.close()"
      >
        <p :id="`${id}-text`">
          {{ t('tasks.deleteText', { title: task.title }) }}
        </p>
        <template #actions>
          <UiButton
            variant="secondary"
            @click="dialog?.close()"
          >
            {{ t('tasks.cancel') }}
          </UiButton>
          <UiButton
            variant="danger"
            :busy="busy"
            @click="remove"
          >
            {{ t('tasks.delete') }}
          </UiButton>
        </template>
      </UiDialog>
    </template>
  </section>
</template>

<style scoped>
.task {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.facts {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-3);
  align-items: center;
  color: var(--color-text-muted);
}

.prio.high,
.due.overdue {
  color: var(--color-red-text);
  font-weight: var(--weight-medium);
}

.due.today {
  color: var(--color-amber-text);
  font-weight: var(--weight-medium);
}

.state.done {
  color: var(--color-green-text);
}

.stamps {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-4);
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.muted {
  margin: 0;
  color: var(--color-text-muted);
}

:deep(.task-md) {
  overflow-wrap: anywhere;
}

:deep(.task-md > :first-child) {
  margin-top: 0;
}

:deep(.task-md > :last-child) {
  margin-bottom: 0;
}

:deep(.task-md .md-h) {
  margin: var(--space-4) 0 var(--space-2);
  font-size: var(--text-md);
}

:deep(.task-md .md-h1) {
  font-size: var(--text-lg);
}

/* A step is at least as high as its box (44 px by touch), so that boxes never overlap; the
   first line of its text stands in the middle of the box. */
:deep(.task-md li.md-task) {
  position: relative;
  padding-block: max(0px, calc((var(--control-min) - 1lh) / 2));
  padding-left: calc(var(--control-min) + var(--space-1));
  list-style: none;
}

:deep(.task-md ul:has(> li.md-task)) {
  padding-left: var(--space-2);
}

:deep(.task-md li.md-task > .md-box) {
  position: absolute;
  top: max(0px, calc((1lh - var(--control-min)) / 2));
  left: 0;
}

:deep(.task-md pre) {
  overflow-x: auto;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background: var(--color-surface-sunken);
}

:deep(.task-md code) {
  font-family: var(--font-mono);
  font-size: var(--text-mono);
}

:deep(.task-md blockquote) {
  margin: var(--space-2) 0;
  padding-left: var(--space-3);
  border-left: 3px solid var(--color-line);
  color: var(--color-text-muted);
}

:deep(.task-md table) {
  border-collapse: collapse;
}

:deep(.task-md th),
:deep(.task-md td) {
  padding: var(--space-1) var(--space-2);
  border: 1px solid var(--color-line-soft);
  text-align: left;
}

:deep(.task-md .md-right) {
  text-align: right;
}

:deep(.task-md .md-center) {
  text-align: center;
}
</style>
