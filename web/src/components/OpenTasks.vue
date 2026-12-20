<script setup lang="ts">
// "Open tasks" on the start page (6.26): at most five, overdue first, then by priority and
// due date. Nothing is shown while there is no open task.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { on } from '../events'
import { useText } from '../i18n'
import { listTasks, openBox, setDone, type Task, type TasksPage } from '../tasks'
import TaskLine from './TaskLine.vue'
import UiBox from './ui/UiBox.vue'

const { t } = useText()
const page = ref<TasksPage | null>(null)
const busy = ref('')

async function load() {
  try {
    const p = await listTasks()
    page.value = Array.isArray(p.tasks) ? p : null
  } catch {
    // the start page shows the hosts also without the tasks
  }
}
onMounted(() => void load())
const offs = [on('repo', () => void load())]
onBeforeUnmount(() => offs.forEach((off) => off()))

const open = computed(() => page.value?.tasks.filter((x) => x.status === 'open') ?? [])
const shown = computed(() => (page.value ? openBox(page.value.tasks, page.value.today) : []))

async function toggle(task: Task) {
  busy.value = task.id
  try {
    await setDone(task, true)
  } catch {
    // the list loads again and shows the state of the repository
  } finally {
    busy.value = ''
    await load()
  }
}
</script>

<template>
  <UiBox
    v-if="page && shown.length"
    :title="t('tasks.box.title')"
    class="open-tasks"
  >
    <template #actions>
      <RouterLink to="/tasks">
        {{ open.length > shown.length ? t('tasks.box.more', { count: open.length - shown.length }) : t('tasks.box.all') }}
      </RouterLink>
    </template>
    <ul class="open-list">
      <li
        v-for="task in shown"
        :key="task.id"
      >
        <TaskLine
          :task="task"
          :today="page.today"
          :busy="busy === task.id"
          compact
          @toggle="toggle"
        />
      </li>
    </ul>
  </UiBox>
</template>

<style scoped>
.open-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin: 0;
  padding: 0;
  list-style: none;
}
</style>
