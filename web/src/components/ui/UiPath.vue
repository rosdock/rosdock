<script setup lang="ts">
// Path to the current page (D-108), in place of back links: "Hosts / web-01". The last
// part is the page itself and no link.
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import { useI18n } from 'vue-i18n'

export interface PathPart {
  label: string
  to?: RouteLocationRaw
}

defineProps<{ parts: PathPart[] }>()
const { t } = useI18n()
</script>

<template>
  <nav
    class="ui-path"
    :aria-label="t('ui.path')"
  >
    <ol>
      <li
        v-for="(part, i) in parts"
        :key="i"
      >
        <RouterLink
          v-if="part.to && i < parts.length - 1"
          :to="part.to"
        >
          {{ part.label }}
        </RouterLink>
        <span
          v-else
          :aria-current="i === parts.length - 1 ? 'page' : undefined"
        >{{ part.label }}</span>
      </li>
    </ol>
  </nav>
</template>

<style scoped>
.ui-path ol {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.ui-path li + li::before {
  content: '/';
  margin-right: var(--space-1);
  color: var(--color-text-muted);
}

.ui-path a {
  color: var(--color-blue-text);
  text-decoration: none;
}

.ui-path a:hover {
  text-decoration: underline;
}

.ui-path [aria-current] {
  color: var(--color-text);
  font-weight: var(--weight-medium);
}
</style>
