<script setup lang="ts">
// One task in a list (6.26): a box to mark it done, the title as a link, priority, due date,
// repeat, tags and links with how their objects are now (D-167); on the right the steps and
// when it was made, below the rest on a narrow screen. The box sends toggle; the list writes
// the change.
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useText } from '../i18n'
import type { LinkData } from '../taskinfo'
import { dueState, formatDay, type Task } from '../tasks'
import AppIcon from './AppIcon.vue'
import TaskLinks from './TaskLinks.vue'
import TimeText from './TimeText.vue'
import UiBadge from './ui/UiBadge.vue'
import UiCheck from './ui/UiCheck.vue'
import UiChip from './ui/UiChip.vue'

const props = defineProps<{ task: Task; today: string; busy?: boolean; compact?: boolean; data?: LinkData }>()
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
          word
        />
      </div>
      <TaskLinks
        v-if="!compact && task.links.length"
        :links="task.links"
        :gone="task.gone"
        :data="data"
      />
    </div>
    <div
      v-if="!compact"
      class="task-side"
    >
      <span
        v-if="task.steps"
        :class="['task-steps', { all: task.steps.done === task.steps.total }]"
      ><AppIcon name="task" />{{ t('tasks.steps', { done: task.steps.done, total: task.steps.total }) }}</span>
      <span class="task-made">{{ t('tasks.made') }} <TimeText :iso="task.created.at" /></span>
    </div>
  </div>
</template>

<style scoped>
.task-line {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: var(--space-1) var(--space-3);
  align-items: start;
  min-width: 0;
}

.task-side {
  display: flex;
  flex-wrap: wrap;
  grid-column: 2;
  gap: var(--space-1) var(--space-4);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

/* On a wide screen the steps and the date stand on the right, at the height of the title. */
@media (min-width: 1024px) {
  .task-line {
    grid-template-columns: auto minmax(0, 1fr) minmax(10rem, max-content);
  }

  .task-side {
    flex-direction: column;
    grid-column: 3;
    align-items: flex-end;
    padding-top: max(0px, calc((var(--control-min) - 1lh) / 2));
    text-align: right;
  }
}

.task-steps {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
}

.task-steps :deep(.icon) {
  width: 1rem;
  height: 1rem;
}

.task-steps.all {
  color: var(--color-green-text);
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
