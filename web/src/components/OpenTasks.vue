<script setup lang="ts">
// "Open tasks" on the start page (6.26): at most five, overdue first, then by priority and
// due date. Nothing is shown while there is no open task. The start page loads the tasks and
// loads them again on changed.
import { computed, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useText } from '../i18n'
import { openBox, setDone, type Task, type TasksPage } from '../tasks'
import TaskLine from './TaskLine.vue'
import UiBox from './ui/UiBox.vue'

const props = defineProps<{ page: TasksPage | null }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useText()
const busy = ref('')

const open = computed(() => props.page?.tasks.filter((x) => x.status === 'open') ?? [])
const shown = computed(() => (props.page ? openBox(props.page.tasks, props.page.today) : []))

async function toggle(task: Task) {
  busy.value = task.id
  try {
    await setDone(task, true)
  } catch {
    // the list loads again and shows the state of the repository
  } finally {
    busy.value = ''
    emit('changed')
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
