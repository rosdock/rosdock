<script setup lang="ts">
// One task in a list (6.26): a box to mark it done, the title as a link, priority, due date,
// repeat, tags, steps and links. The box sends toggle; the list writes the change.
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useText } from '../i18n'
import { dueState, formatDay, type Task } from '../tasks'
import TaskLinks from './TaskLinks.vue'
import UiBadge from './ui/UiBadge.vue'
import UiCheck from './ui/UiCheck.vue'
import UiChip from './ui/UiChip.vue'

const props = defineProps<{ task: Task; today: string; busy?: boolean; compact?: boolean }>()
const emit = defineEmits<{ toggle: [task: Task] }>()
const { t, locale } = useText()

const due = computed(() => dueState(props.task, props.today))
const dueText = computed(() => {
  const d = props.task.due
  if (!d) {
    return ''
  }
  switch (due.value) {
    case 'overdue':
      return t('tasks.due.overdue', { date: formatDay(d, locale.value) })
    case 'today':
      return t('tasks.due.today')
  }
  return t('tasks.due.on', { date: formatDay(d, locale.value) })
})
const done = computed(() => props.task.status === 'done')
</script>

<template>
  <div :class="['task-line', { done, compact }]">
    <UiCheck
      class="task-done"
      :model-value="done"
      :disabled="busy"
      :label="done ? t('tasks.markOpen', { title: task.title }) : t('tasks.markDone', { title: task.title })"
      hide-label
      @update:model-value="emit('toggle', task)"
    />
    <div class="task-main">
      <RouterLink
        class="task-title"
        :to="`/tasks/${encodeURIComponent(task.id)}`"
      >
        {{ task.title }}
      </RouterLink>
      <div class="task-meta">
        <UiBadge
          v-if="task.priority === 'high'"
          tone="warn"
          :label="t('tasks.priority.high')"
        />
        <UiBadge
          v-else-if="task.priority === 'low'"
          tone="quiet"
          variant="plain"
          :label="t('tasks.priority.low')"
        />
        <span
          v-if="dueText"
          :class="['due', due]"
        >{{ dueText }}</span>
        <span
          v-if="task.repeat"
          class="repeat"
        >{{ t(`tasks.repeat.${task.repeat}`) }}</span>
        <UiChip
          v-for="tag in task.tags"
          :key="tag"
          :label="tag"
        />
      </div>
      <TaskLinks
        v-if="!compact && task.links.length"
        :links="task.links"
        :gone="task.gone"
      />
    </div>
  </div>
</template>

<style scoped>
.task-line {
  display: flex;
  gap: var(--space-3);
  align-items: flex-start;
  min-width: 0;
}

.task-done {
  flex: none;

  /* the box in the middle of the first line of the title, never above the line */
  margin-top: max(0px, calc((1lh - var(--control-min)) / 2));
}

.task-main {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;

  /* the first line of the title in the middle of a box higher than it (by touch) */
  padding-top: max(0px, calc((var(--control-min) - 1lh) / 2));
}

.task-title {
  font-weight: var(--weight-medium);
  overflow-wrap: anywhere;
}

.done .task-title {
  color: var(--color-text-muted);
  text-decoration: line-through;
}

.task-meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  align-items: center;
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.due.overdue {
  color: var(--color-red-text);
  font-weight: var(--weight-medium);
}

.due.today {
  color: var(--color-amber-text);
  font-weight: var(--weight-medium);
}
</style>
