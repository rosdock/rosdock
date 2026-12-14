<script setup lang="ts">
// Box with a header bar (D-106, from draft B): title, a quiet note beside it (for example
// "read 18 min ago"), actions on the right, an optional explanation below. `flush` lets a
// table or tabs run to the edges. `part` is one part of a bigger box (the IP plan below the
// tabs of a host): no frame of its own, a line between it and the part before. The slot
// "title" takes a title that is more than text (a link, a chip).
withDefaults(
  defineProps<{
    title?: string
    /** Quiet text beside the title. */
    meta?: string
    flush?: boolean
    part?: boolean
    /** Level of the title, for the outline of the page. */
    level?: 2 | 3
  }>(),
  { title: undefined, meta: undefined, level: 2 },
)
</script>

<template>
  <section :class="['ui-box', { 'ui-box-flush': flush, 'ui-box-part': part }]">
    <header
      v-if="title || $slots.title || $slots.actions || $slots.intro"
      class="ui-box-head"
    >
      <component
        :is="`h${level}`"
        v-if="title || $slots.title"
        class="ui-box-title"
      >
        <slot name="title">
          {{ title }}
        </slot>
      </component>
      <span
        v-if="meta"
        class="ui-box-meta"
      >{{ meta }}</span>
      <div
        v-if="$slots.actions"
        class="ui-box-actions"
      >
        <slot name="actions" />
      </div>
      <div
        v-if="$slots.intro"
        class="ui-box-intro"
      >
        <slot name="intro" />
      </div>
    </header>
    <div class="ui-box-body">
      <slot />
    </div>
  </section>
</template>

<style scoped>
.ui-box {
  min-width: 0;
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.ui-box-part {
  border: 0;
  border-radius: 0;
  background: transparent;
}

.ui-box-part + .ui-box-part {
  border-top: 1px solid var(--color-line);
}

.ui-box-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--space-1) var(--space-3);
  padding: var(--space-3) var(--space-4) 0;
}

.ui-box-flush > .ui-box-head {
  padding-bottom: var(--space-2);
}

.ui-box-title {
  margin: 0;
  font-size: var(--text-lg);
}

.ui-box-meta {
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.ui-box-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-left: auto;
  align-self: center;
}

.ui-box-intro {
  flex: 1 1 100%;
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.ui-box-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4) var(--space-4);
}

.ui-box-flush > .ui-box-body {
  padding: 0;
  gap: 0;
}

.ui-box-flush {
  overflow: hidden;
}
</style>
