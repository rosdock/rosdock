<script setup lang="ts">
// One task as a card on the page of the tasks: the title and its tags on top, when it is
// due, the links with how their objects are now (D-167), and below the steps, when it was
// made and the buttons "Done" and "Open" (D-173). "Done" sends toggle; the list writes the
// change.
import { computed, useId } from 'vue'
import { RouterLink } from 'vue-router'
import { useText } from '../i18n'
import type { LinkData } from '../taskinfo'
import { dueState, dueText, type Task } from '../tasks'
import AppIcon from './AppIcon.vue'
import TaskLinks from './TaskLinks.vue'
import TimeText from './TimeText.vue'
import UiBadge from './ui/UiBadge.vue'
import UiButton from './ui/UiButton.vue'
import UiChip from './ui/UiChip.vue'

const props = defineProps<{ task: Task; today: string; busy?: boolean; data?: LinkData }>()
const emit = defineEmits<{ toggle: [task: Task] }>()
const { t, locale } = useText()
const id = useId()

const due = computed(() => dueState(props.task, props.today))
const dueLine = computed(() => dueText(props.task, props.today, t, locale.value))
const done = computed(() => props.task.status === 'done')
const link = computed(() => `/tasks/${encodeURIComponent(props.task.id)}`)
</script>

<template>
  <article
    :class="['task-card', { done }]"
    :aria-labelledby="id"
  >
    <div class="task-card-head">
      <RouterLink
        :id="id"
        class="task-card-title"
        :to="link"
      >
        {{ task.title }}
      </RouterLink>
      <span
        v-if="task.tags.length"
        class="task-card-tags"
      >
        <UiChip
          v-for="tag in task.tags"
          :key="tag"
          :label="tag"
          word
        />
      </span>
    </div>
    <div
      v-if="dueLine || task.repeat || task.priority !== 'normal'"
      class="task-card-meta"
    >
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
        v-if="dueLine"
        :class="['due', due]"
      >{{ dueLine }}</span>
      <span v-if="task.repeat">{{ t(`tasks.repeat.${task.repeat}`) }}</span>
    </div>
    <TaskLinks
      v-if="task.links.length"
      :links="task.links"
      :gone="task.gone"
      :data="data"
    />
    <div class="task-card-foot">
      <span class="task-card-side">
        <span
          v-if="task.steps"
          :class="['task-card-steps', { all: task.steps.done === task.steps.total }]"
        ><AppIcon name="task" />{{ t('tasks.steps', { done: task.steps.done, total: task.steps.total }) }}</span>
        <span>{{ t('tasks.made') }} <TimeText :iso="task.created.at" /></span>
      </span>
      <span class="task-card-actions">
        <UiButton
          size="sm"
          :busy="busy"
          @click="emit('toggle', task)"
        >
          {{ done ? t('tasks.reopen') : t('tasks.card.done') }}
        </UiButton>
        <UiButton
          size="sm"
          :to="link"
        >
          {{ t('tasks.card.open') }}
        </UiButton>
      </span>
    </div>
  </article>
</template>

<style scoped>
.task-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.task-card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-1) var(--space-2);
}

.task-card-title {
  min-width: 0;
  font-weight: var(--weight-strong);
  overflow-wrap: anywhere;
}

.done .task-card-title {
  color: var(--color-text-muted);
  text-decoration: line-through;
}

.task-card-tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.task-card-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.due.overdue {
  color: var(--color-red-text);
  font-weight: var(--weight-medium);
}

.due.today {
  color: var(--color-amber-text);
  font-weight: var(--weight-medium);
}

/* The buttons at the bottom of every card, also of a short one beside a long one. */
.task-card-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-top: auto;
  padding-top: var(--space-1);
}

.task-card-side {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-3);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.task-card-steps {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
}

.task-card-steps :deep(.icon) {
  width: 1rem;
  height: 1rem;
}

.task-card-steps.all {
  color: var(--color-green-text);
}

.task-card-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-left: auto;
}
</style>
