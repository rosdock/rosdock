<script setup lang="ts">
// The links of a task (6.26): each with its kind and a link to its page; one whose object is
// gone stays, marked as no longer there.
import { RouterLink } from 'vue-router'
import { useText } from '../i18n'
import { linkKind, linkName, linkTarget, type Link } from '../tasks'

defineProps<{ links: Link[]; gone?: number[] }>()
const { t } = useText()

function host(l: Link): string | undefined {
  const k = linkKind(l)
  if (k === 'host' || k === 'site' || k === 'machine') {
    return undefined
  }
  return l.host ?? l.finding?.host
}
</script>

<template>
  <ul class="task-links">
    <li
      v-for="(l, i) in links"
      :key="i"
      :class="{ gone: gone?.includes(i) }"
    >
      <span class="kind">{{ t(`tasks.kind.${linkKind(l)}`) }}</span>
      <RouterLink
        v-if="linkTarget(l) && !gone?.includes(i)"
        :to="linkTarget(l)!"
      >
        {{ l.finding ? `${l.finding.code} · ${linkName(l)}` : linkName(l) }}
      </RouterLink>
      <span v-else>{{ l.finding ? `${l.finding.code} · ${linkName(l)}` : linkName(l) }}</span>
      <span
        v-if="host(l)"
        class="host"
      >{{ t('tasks.onHost', { host: host(l) }) }}</span>
      <span
        v-if="gone?.includes(i)"
        class="note"
      >{{ l.finding ? t('tasks.findingGone') : t('tasks.gone') }}</span>
    </li>
  </ul>
</template>

<style scoped>
.task-links {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-3);
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: var(--text-sm);
}

.task-links li {
  display: inline-flex;
  flex-wrap: wrap;
  gap: var(--space-1);
  align-items: baseline;
  min-width: 0;
  overflow-wrap: anywhere;
}

.kind,
.host,
.note {
  color: var(--color-text-muted);
}

.gone > span:nth-child(2) {
  text-decoration: line-through;
}
</style>
