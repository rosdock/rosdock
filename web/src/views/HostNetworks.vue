<script setup lang="ts">
// The networks of a host (prompt 6.18): driver, ranges and members, empty networks too.
import { computed, useId } from 'vue'
import { useRoute } from 'vue-router'
import PageNav from '../components/PageNav.vue'
import { errorText } from '../format'
import { listNetworks } from '../hosts'
import { useText } from '../i18n'
import { useList } from '../useList'

const { t, te, locale } = useText()
const id = useId()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const { form, page, error, go, offset, limit } = useList((q) => listNetworks(host.value, q), { empty: '', sort: 'name' }, host)
const containerLink = (name: string) => `/hosts/${encodeURIComponent(host.value)}/containers/${encodeURIComponent(name)}`
</script>

<template>
  <section>
    <h2 class="visually-hidden">
      {{ t('host.tabs.networks') }}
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
      <label :for="`${id}-empty`"><span>{{ t('networks.members') }}</span>
        <select
          :id="`${id}-empty`"
          v-model="form.empty"
        >
          <option value="">{{ t('list.all') }}</option>
          <option value="true">{{ t('networks.emptyOnly') }}</option>
          <option value="false">{{ t('networks.withMembers') }}</option>
        </select>
      </label>
      <label :for="`${id}-sort`"><span>{{ t('list.sort') }}</span>
        <select
          :id="`${id}-sort`"
          v-model="form.sort"
        >
          <option value="name">{{ t('networks.sort.name') }}</option>
          <option value="driver">{{ t('networks.sort.driver') }}</option>
          <option value="-members">{{ t('networks.sort.members') }}</option>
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
        {{ t('networks.empty') }}
      </p>
      <table
        v-else
        class="table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('networks.name') }}
            </th>
            <th scope="col">
              {{ t('networks.driver') }}
            </th>
            <th scope="col">
              {{ t('networks.subnets') }}
            </th>
            <th scope="col">
              {{ t('networks.members') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="n in page.items"
            :key="n.id"
          >
            <th
              scope="row"
              :data-label="t('networks.name')"
            >
              <code class="wrap">{{ n.name }}</code>
              <span
                v-if="n.internal"
                class="tag tag-muted"
              > {{ t('networks.internal') }}</span>
            </th>
            <td :data-label="t('networks.driver')">
              {{ n.driver }}<span
                v-if="n.scope && n.scope !== 'local'"
                class="muted"
              > · {{ n.scope }}</span>
            </td>
            <td :data-label="t('networks.subnets')">
              <span v-if="!n.subnets?.length">–</span>
              <span
                v-for="s in n.subnets ?? []"
                :key="s.subnet"
                class="item"
              ><code>{{ s.subnet }}</code><span
                v-if="s.gateway"
                class="muted"
              > · {{ t('networks.gateway', { gateway: s.gateway }) }}</span></span>
            </td>
            <td :data-label="t('networks.members')">
              <span
                v-if="n.empty"
                class="tag tag-muted"
              >{{ t('networks.emptyTag') }}</span>
              <span
                v-for="m in n.members"
                :key="m.container"
                class="item"
              >
                <RouterLink :to="containerLink(m.container)">{{ m.container }}</RouterLink>
                <code
                  v-if="m.ipv4"
                  class="muted"
                > {{ m.ipv4 }}</code>
                <code
                  v-if="m.ipv6"
                  class="muted"
                > {{ m.ipv6 }}</code>
              </span>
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
