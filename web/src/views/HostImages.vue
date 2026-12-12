<script setup lang="ts">
// The images of a host (prompt 6.18): tags, size, age and the containers that use them; a
// filter shows the orphaned ones.
import { computed, useId } from 'vue'
import { useRoute } from 'vue-router'
import { formatBytes } from '../agents'
import PageNav from '../components/PageNav.vue'
import TimeText from '../components/TimeText.vue'
import { errorText } from '../format'
import { listImages, shortID } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const id = useId()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listImages(host.value, q), { orphaned: '', sort: 'name' }, host)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.images') }}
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
      <label :for="`${id}-orphaned`"><span>{{ t('images.use') }}</span>
        <select
          :id="`${id}-orphaned`"
          v-model="form.orphaned"
        >
          <option value="">{{ t('list.all') }}</option>
          <option value="true">{{ t('images.orphaned') }}</option>
          <option value="false">{{ t('images.used') }}</option>
        </select>
      </label>
      <label :for="`${id}-sort`"><span>{{ t('list.sort') }}</span>
        <select
          :id="`${id}-sort`"
          v-model="form.sort"
        >
          <option value="name">{{ t('images.sort.name') }}</option>
          <option value="-size">{{ t('images.sort.size') }}</option>
          <option value="created">{{ t('images.sort.created') }}</option>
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
        {{ t('images.empty') }}
      </p>
      <table
        v-else
        class="table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('images.name') }}
            </th>
            <th scope="col">
              {{ t('images.size') }}
            </th>
            <th scope="col">
              {{ t('images.usedBy') }}
            </th>
            <th scope="col">
              {{ t('images.created') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="i in page.items"
            :key="i.id"
          >
            <th
              scope="row"
              :data-label="t('images.name')"
            >
              <code
                v-for="tag in i.tags ?? []"
                :key="tag"
                class="wrap item"
              >{{ tag }}</code>
              <span
                v-if="!i.tags?.length"
                class="muted"
              >{{ t('images.untagged') }}</span>
              <span class="muted"> · {{ shortID(i.id) }}</span>
            </th>
            <td :data-label="t('images.size')">
              {{ formatBytes(i.size_bytes, locale) }}
            </td>
            <td :data-label="t('images.usedBy')">
              <span
                v-if="i.orphaned"
                class="tag tag-warn"
              >{{ t('images.orphanedTag') }}</span>
              <RouterLink
                v-for="c in i.used_by"
                :key="c"
                :to="containerLink(c)"
                class="item"
              >
                {{ c }}
              </RouterLink>
            </td>
            <td :data-label="t('images.created')">
              <TimeText :iso="i.created" />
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
