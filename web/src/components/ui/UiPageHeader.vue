<script setup lang="ts">
// Head of every page (D-106, D-108). Above it the path, if the page lies below an area.
// "detail" (a host, an agent, a machine): a box with a symbol, the state beside the title
// and a summary in plain words below it (draft C). "list" (hosts, agents, tokens): title,
// a short introduction and the actions, without a box.
import AppIcon, { type IconName } from '../AppIcon.vue'
import UiPath, { type PathPart } from './UiPath.vue'

withDefaults(
  defineProps<{
    title: string
    variant?: 'detail' | 'list'
    icon?: IconName
    path?: PathPart[]
  }>(),
  { variant: 'list', icon: undefined, path: undefined },
)
</script>

<template>
  <div class="ui-page-header-wrap">
    <UiPath
      v-if="path && path.length"
      :parts="path"
    />
    <header :class="['ui-page-header', `ui-page-header-${variant}`]">
      <span
        v-if="icon && variant === 'detail'"
        class="ui-page-header-icon"
      ><AppIcon :name="icon" /></span>
      <div class="ui-page-header-text">
        <div class="ui-page-header-title">
          <h1>{{ title }}</h1>
          <slot name="status" />
        </div>
        <div
          v-if="$slots.default"
          class="ui-page-header-summary"
        >
          <slot />
        </div>
      </div>
      <div
        v-if="$slots.actions"
        class="ui-page-header-actions"
      >
        <slot name="actions" />
      </div>
    </header>
  </div>
</template>

<style scoped>
.ui-page-header-wrap {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.ui-page-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3) var(--space-4);
}

.ui-page-header-detail {
  padding: var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.ui-page-header-icon {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 2.75rem;
  height: 2.75rem;
  border-radius: 12px;
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.ui-page-header-icon :deep(.icon) {
  width: 1.5rem;
  height: 1.5rem;
  stroke-width: 1.7;
}

.ui-page-header-text {
  display: flex;
  flex: 1 1 14rem;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;
}

.ui-page-header-title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1) var(--space-3);
}

.ui-page-header-title h1 {
  margin: 0;
  font-size: var(--text-2xl);
  overflow-wrap: anywhere;
}

.ui-page-header-summary {
  max-width: var(--layout-form-max);
  color: var(--color-text-muted);
  line-height: var(--leading);
}

.ui-page-header-detail .ui-page-header-summary {
  color: var(--color-text);
}

.ui-page-header-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
