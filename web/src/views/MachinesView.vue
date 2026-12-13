<script setup lang="ts">
// Machines (6.24, D-98): physical computers with their guests, filtered and sorted on the
// server. A new machine goes into the global settings file, as a commit.
import { onMounted, ref, useId } from 'vue'
import { useRouter } from 'vue-router'
import MachineForm from '../components/MachineForm.vue'
import MachineTable from '../components/MachineTable.vue'
import PageNav from '../components/PageNav.vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { useList } from '../useList'
import { listMachines, listSites, NONE } from '../view'

const { t, te, locale } = useText()
const id = useId()
const router = useRouter()
const { form, page, error, go, offset, limit } = useList(listMachines, { sort: 'site', site: '' })
const sites = ref<string[]>([])
const creating = ref(false)
onMounted(async () => {
  try {
    sites.value = (await listSites()).items.map((c) => c.name)
  } catch {
    // without the list the filter and the suggestions stay empty
  }
})

async function created(name: string) {
  creating.value = false
  await router.push(`/machines/${encodeURIComponent(name)}`)
}
</script>

<template>
  <section class="page">
    <div class="page-head">
      <h1>{{ t('machines.title') }}</h1>
      <button
        v-if="!creating"
        type="button"
        @click="creating = true"
      >
        {{ t('machines.create') }}
      </button>
    </div>
    <p class="muted">
      {{ t('machines.intro') }}
    </p>
    <section
      v-if="creating"
      class="card"
    >
      <h2>{{ t('machines.create') }}</h2>
      <MachineForm
        :sites="sites"
        @saved="created"
        @cancel="creating = false"
      />
    </section>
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
      <label :for="`${id}-sort`"><span>{{ t('list.sort') }}</span>
        <select
          :id="`${id}-sort`"
          v-model="form.sort"
        >
          <option value="site">{{ t('machines.sort.site') }}</option>
          <option value="name">{{ t('machines.sort.name') }}</option>
          <option value="-guests">{{ t('machines.sort.guests') }}</option>
        </select>
      </label>
      <label
        v-if="sites.length"
        :for="`${id}-site`"
      ><span>{{ t('hosts.site') }}</span>
        <select
          :id="`${id}-site`"
          v-model="form.site"
        >
          <option value="">{{ t('list.all') }}</option>
          <option
            v-for="s in sites"
            :key="s"
            :value="s"
          >{{ s }}</option>
          <option :value="NONE">{{ t('sites.without') }}</option>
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
        {{ form.q || form.site ? t('machines.noMatch') : t('machines.empty') }}
      </p>
      <MachineTable
        v-else
        :machines="page.items"
        show-site
      />
      <PageNav
        v-if="page.total > 0"
        :total="page.total"
        :offset="offset"
        :limit="limit"
        @go="go"
      />
    </template>
  </section>
</template>
