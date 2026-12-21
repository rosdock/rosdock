<script setup lang="ts">
// The links of a task (6.26): each with its kind and a link to its page; one whose object is
// gone stays, marked as no longer there. With data each shows how its object is now (D-167),
// and with stacked each link stands on a line of its own.
import { RouterLink } from 'vue-router'
import { useText } from '../i18n'
import { linkFacts, type LinkData } from '../taskinfo'
import { linkKind, linkName, linkTarget, type Link } from '../tasks'
import UiBadge from './ui/UiBadge.vue'

const props = defineProps<{ links: Link[]; gone?: number[]; data?: LinkData; stacked?: boolean }>()
const { t, te } = useText()

const facts = (l: Link, i: number) => (props.data && !props.gone?.includes(i) ? linkFacts(l, props.data, t, te) : [])

function host(l: Link): string | undefined {
  const k = linkKind(l)
  if (k === 'host' || k === 'site' || k === 'machine') {
    return undefined
  }
  return l.host ?? l.finding?.host
}
</script>

<template>
  <ul :class="['task-links', { stacked }]">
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
      <span
        v-if="facts(l, i).length"
        class="facts"
      >
        <UiBadge
          v-for="f in facts(l, i)"
          :key="f.label"
          :tone="f.tone"
          :icon="f.icon"
          :label="f.label"
          variant="plain"
        />
      </span>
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

.stacked {
  flex-direction: column;
  gap: var(--space-3);
}

.facts {
  display: inline-flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-3);
}

.stacked .facts {
  flex-basis: 100%;
}

.gone > span:nth-child(2) {
  text-decoration: line-through;
}
</style>
