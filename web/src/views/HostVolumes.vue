<script setup lang="ts">
// The volumes of a host (prompt 6.18): with their size from system/df and the containers
// that use them; a filter shows the orphaned ones.
import { computed, useId } from 'vue'
import { useRoute } from 'vue-router'
import { formatBytes } from '../agents'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import { errorText } from '../format'
import { listVolumes } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const id = useId()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listVolumes(host.value, q), { orphaned: '', sort: 'name' }, host)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.volumes') }}
    </h2>
    <form
      class="filters"
      role="search"
      @submit.prevent
    >
      <label :for="`${id}-q`"><span>{{ t('list.search') }}</span>
        <input
          :id="`${id}-q`"
          v-model="form.q"
          type="search"
          autocomplete="off"
        >
      </label>
      <label :for="`${id}-orphaned`"><span>{{ t('volumes.use') }}</span>
        <select
          :id="`${id}-orphaned`"
          v-model="form.orphaned"
        >
          <option value="">{{ t('list.all') }}</option>
          <option value="true">{{ t('volumes.orphaned') }}</option>
          <option value="false">{{ t('volumes.used') }}</option>
        </select>
      </label>
      <label :for="`${id}-sort`"><span>{{ t('list.sort') }}</span>
        <select
          :id="`${id}-sort`"
          v-model="form.sort"
        >
          <option value="name">{{ t('volumes.sort.name') }}</option>
          <option value="-size">{{ t('volumes.sort.size') }}</option>
          <option value="-created">{{ t('volumes.sort.created') }}</option>
        </select>
      </label>
    </form>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </p>
    <template v-if="page">
      <p
        v-if="page.total === 0"
        class="hint"
      >
        {{ t('volumes.empty') }}
      </p>
      <table
        v-else
        class="table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('volumes.name') }}
            </th>
            <th scope="col">
              {{ t('volumes.size') }}
            </th>
            <th scope="col">
              {{ t('volumes.usedBy') }}
            </th>
            <th scope="col">
              {{ t('volumes.created') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="v in page.items"
            :key="v.name"
          >
            <th
              scope="row"
              :data-label="t('volumes.name')"
            >
              <code class="wrap">{{ v.name }}</code>
              <span
                v-if="v.project"
                class="muted"
              > · {{ v.project }}</span>
              <span
                v-if="v.driver !== 'local'"
                class="muted"
              > · {{ v.driver }}</span>
            </th>
            <td :data-label="t('volumes.size')">
              {{ v.size_bytes >= 0 ? formatBytes(v.size_bytes, locale) : '–' }}
            </td>
            <td :data-label="t('volumes.usedBy')">
              <span
                v-if="v.orphaned"
                class="tag tag-warn"
              >{{ t('volumes.orphanedTag') }}</span>
              <RouterLink
                v-for="c in v.used_by"
                :key="c"
                :to="containerLink(c)"
                class="item"
              >
                {{ c }}
              </RouterLink>
            </td>
            <td :data-label="t('volumes.created')">
              <TimeText :iso="v.created" />
            </td>
          </tr>
        </tbody>
      </table>
      <PageNav
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
    </template>
  </section>
</template>
