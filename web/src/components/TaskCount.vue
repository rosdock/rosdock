<script setup lang="ts">
// At a host, a stack or a container (6.26): the number of its open tasks with a link, and a
// small button with a symbol for a new task that is already linked to it; its name shows on
// hover and on focus.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { on } from '../events'
import { useText } from '../i18n'
import { listTasks, newTaskQuery, openFor, type Link, type Task } from '../tasks'
import UiIconButton from './ui/UiIconButton.vue'

const props = defineProps<{ target: Link }>()
const { t } = useText()
const tasks = ref<Task[]>([])

async function load() {
  try {
    tasks.value = (await listTasks()).tasks ?? []
  } catch {
    // without the list only the button shows
  }
}
onMounted(() => void load())
const offs = [on('repo', () => void load())]
onBeforeUnmount(() => offs.forEach((off) => off()))

const open = computed(() => openFor(tasks.value, props.target))
const listLink = computed(() =>
  open.value.length === 1 ? `/tasks/${encodeURIComponent(open.value[0]!.id)}` : { path: '/tasks', query: props.target.host ? { host: props.target.host } : {} },
)
</script>

<template>
  <div class="task-count">
    <RouterLink
      v-if="open.length"
      :to="listLink"
    >
      {{ t('tasks.count', { count: open.length }) }}
    </RouterLink>
    <UiIconButton
      icon="taskAdd"
      size="md"
      :label="t('tasks.create')"
      :to="{ path: '/tasks/new', query: newTaskQuery([target]) }"
    />
  </div>
</template>

<style scoped>
.task-count {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-3);
  align-items: center;
}
</style>
