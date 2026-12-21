<script setup lang="ts">
// Cards of sites (D-99, D-106): hosts, containers (running of all) and machines; unreachable
// agents and hosts without Docker as problems, problems first; the errors among the findings
// of its hosts with a link to them (D-94, D-122); the containers with a newer image, with a
// link to the updates (D-85, D-129). An agent that was never
// connected is no problem: it waits to be set up, in a quiet line of its own (D-110).
// The state stands as symbol and word; colour is never the only sign.
import { computed } from 'vue'
import { formatNumber } from '../format'
import { useText } from '../i18n'
import { NONE, problems, type SiteCard } from '../view'
import AppIcon from './AppIcon.vue'
import UiBadge from './ui/UiBadge.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import { RouterLink } from 'vue-router'

const props = defineProps<{ cards: SiteCard[]; withoutSite?: SiteCard }>()
const { t, locale } = useText()
const n = (v: number) => formatNumber(v, locale.value)

const all = computed(() => [...props.cards, ...(props.withoutSite ? [props.withoutSite] : [])])

function facts(c: SiteCard): Fact[] {
  return [
    { key: 'hosts', label: t('sites.hosts'), value: n(c.hosts) },
    { key: 'containers', label: t('sites.containers'), value: c.containers ? t('hosts.running', { running: n(c.running), total: n(c.containers) }) : null },
    { key: 'machines', label: t('sites.machines'), value: c.machines ? n(c.machines) : null },
    { key: 'unreachable', label: t('sites.unreachable'), value: c.unreachable ? n(c.unreachable) : null },
    { key: 'docker', label: t('sites.dockerMissing'), value: c.docker_missing ? n(c.docker_missing) : null },
    { key: 'muted', label: t('sites.muted'), value: c.muted ? n(c.muted) : null },
    { key: 'errors', label: t('sites.errors'), value: c.errors ? n(c.errors) : null },
    { key: 'updates', label: t('sites.updates'), value: c.updates || c.upgrades ? n((c.updates ?? 0) + (c.upgrades ?? 0)) : null },
  ]
}

/** The findings page with the errors of a site; the hosts without site have no filter there. */
const errorsLink = (site: string) => ({ path: '/findings', query: { site, level: 'error' } })
</script>

<template>
  <ul class="site-cards">
    <li
      v-for="c in all"
      :key="c.name || NONE"
      class="site-card"
      :class="{ 'site-card-problem': problems(c) > 0 }"
    >
      <div class="site-card-head">
        <span class="site-card-icon"><AppIcon name="site" /></span>
        <h2>
          <RouterLink :to="`/sites/${encodeURIComponent(c.name || NONE)}`">
            {{ c.name || t('sites.without') }}
          </RouterLink>
        </h2>
        <UiBadge
          v-if="problems(c)"
          tone="error"
          :label="t('sites.problems', { count: problems(c) })"
        />
        <UiBadge
          v-else
          tone="ok"
          :label="t('sites.ok')"
        />
      </div>
      <UiFacts :facts="facts(c)">
        <template
          v-if="c.unreachable"
          #unreachable
        >
          <UiBadge
            tone="error"
            variant="plain"
            :label="n(c.unreachable)"
          />
        </template>
        <template
          v-if="c.errors"
          #errors
        >
          <RouterLink
            v-if="c.name"
            :to="errorsLink(c.name)"
          >
            <UiBadge
              tone="error"
              variant="plain"
              :label="t('findings.count.errors', { count: c.errors })"
            />
          </RouterLink>
          <UiBadge
            v-else
            tone="error"
            variant="plain"
            :label="t('findings.count.errors', { count: c.errors })"
          />
        </template>
        <template
          v-if="c.updates || c.upgrades"
          #updates
        >
          <RouterLink
            class="site-card-updates"
            to="/updates"
          >
            <UiBadge
              v-if="c.updates"
              tone="warn"
              icon="refresh"
              variant="plain"
              :label="t('updates.count.update', { count: c.updates })"
            />
            <UiBadge
              v-if="c.upgrades"
              tone="info"
              icon="arrowRight"
              variant="plain"
              :label="t('updates.count.newer', { count: c.upgrades })"
            />
          </RouterLink>
        </template>
        <template
          v-if="c.docker_missing"
          #docker
        >
          <UiBadge
            tone="warn"
            variant="plain"
            :label="n(c.docker_missing)"
          />
        </template>
      </UiFacts>
      <p
        v-if="c.waiting"
        class="site-card-waiting"
      >
        <AppIcon name="clock" />
        {{ t('sites.waiting', { count: c.waiting }) }}
      </p>
    </li>
  </ul>
</template>

<style scoped>
.site-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 18rem), 1fr));
  gap: var(--space-3);
  margin: 0;
  padding: 0;
  list-style: none;
}

.site-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  background: var(--color-surface);
}

.site-card-problem {
  border-color: var(--color-red-line);
}

.site-card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2) var(--space-3);
}

.site-card-icon {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: var(--radius);
  background: var(--color-navy-tint);
  color: var(--color-navy);
}

.site-card h2 {
  flex: 1 1 8rem;
  min-width: 0;
  margin: 0;
  font-size: var(--text-lg);
}

.site-card h2 a {
  color: var(--color-text);
  text-decoration: none;
}

.site-card h2 a:hover {
  color: var(--color-navy);
  text-decoration: underline;
}

.site-card-updates {
  display: inline-flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-3);
}

.site-card-waiting {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-line-soft);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
