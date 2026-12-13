<script setup lang="ts">
// Cards of sites (D-99): hosts, unreachable agents, hosts without Docker and containers
// (running of all), problems first. The numbers stand as text; colour is never the only sign.
import { formatNumber } from '../format'
import { useText } from '../i18n'
import { NONE, problems, type SiteCard } from '../view'

defineProps<{ cards: SiteCard[]; withoutSite?: SiteCard }>()
const { t, locale } = useText()
const n = (v: number) => formatNumber(v, locale.value)
</script>

<template>
  <ul class="site-cards">
    <li
      v-for="c in [...cards, ...(withoutSite ? [withoutSite] : [])]"
      :key="c.name || NONE"
      class="site-card"
      :class="{ problem: problems(c) > 0 }"
    >
      <h2>
        <RouterLink :to="`/sites/${encodeURIComponent(c.name || NONE)}`">
          {{ c.name || t('sites.without') }}
        </RouterLink>
      </h2>
      <dl>
        <dt>{{ t('sites.hosts') }}</dt>
        <dd>{{ n(c.hosts) }}</dd>
        <template v-if="c.unreachable">
          <dt>{{ t('sites.unreachable') }}</dt>
          <dd class="tag-error">
            {{ n(c.unreachable) }}
          </dd>
        </template>
        <template v-if="c.docker_missing">
          <dt>{{ t('sites.dockerMissing') }}</dt>
          <dd class="tag-warn">
            {{ n(c.docker_missing) }}
          </dd>
        </template>
        <template v-if="c.muted">
          <dt>{{ t('sites.muted') }}</dt>
          <dd class="tag-muted">
            {{ n(c.muted) }}
          </dd>
        </template>
        <dt>{{ t('sites.containers') }}</dt>
        <dd>{{ t('hosts.running', { running: n(c.running), total: n(c.containers) }) }}</dd>
        <template v-if="c.machines">
          <dt>{{ t('sites.machines') }}</dt>
          <dd>{{ n(c.machines) }}</dd>
        </template>
      </dl>
      <p
        class="state"
        :class="problems(c) ? 'tag-error' : 'tag-ok'"
      >
        {{ problems(c) ? t('sites.problems', { count: problems(c) }) : t('sites.ok') }}
      </p>
    </li>
  </ul>
</template>
