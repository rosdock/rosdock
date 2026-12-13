<script setup lang="ts">
// One machine (6.24): its guests with their state (agent connected, not reachable, without
// rosdock), joined by VMID with the guests entered by hand. Change and delete (D-98); a
// machine that hosts point to is not deleted, the answer names them. Prometheus values
// follow in A5.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { debounce, tone } from '../agents'
import { ApiError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import MachineForm from '../components/MachineForm.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { deleteMachine, getMachine, listSites, noteText, type GuestRow, type MachinePage } from '../view'

const { t, te, locale } = useText()
const route = useRoute()
const router = useRouter()
const name = computed(() => String(route.params.machine ?? ''))
const machine = ref<MachinePage | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
const editing = ref(false)
const sites = ref<string[]>([])
const deleteError = ref<unknown>(null)
const deleting = ref(false)
const confirming = ref(false)

async function load() {
  try {
    machine.value = await getMachine(name.value)
    error.value = null
    missing.value = false
  } catch (e) {
    missing.value = e instanceof ApiError && e.status === 404
    error.value = e
  }
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(async () => {
  void load()
  off = on('host', () => {
    if (!editing.value) {
      later()
    }
  })
  try {
    sites.value = (await listSites()).items.map((c) => c.name)
  } catch {
    // only the suggestions are missing
  }
})
onBeforeUnmount(() => off?.())
watch(name, () => {
  machine.value = null
  editing.value = false
  void load()
})

function guestState(g: GuestRow): { text: string; tone: string } {
  if (!g.host) {
    return { text: t('machines.withoutRosdock'), tone: 'muted' }
  }
  const tn = tone({ reach: g.reach ?? 'never', muted: g.muted ? { until: '9999-12-31T00:00:00Z' } : undefined })
  return { text: g.muted && g.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${g.reach ?? 'never'}`), tone: tn }
}

async function saved() {
  editing.value = false
  await load()
}

async function remove() {
  confirming.value = false
  deleting.value = true
  try {
    await deleteMachine(name.value)
    await router.push('/machines')
  } catch (e) {
    deleteError.value = e
  } finally {
    deleting.value = false
  }
}

const deleteText = computed(() => {
  const e = deleteError.value
  if (e instanceof ApiError && e.code === 'machine.in_use') {
    return t('errors.machine.in_use', { agents: e.params.agents ?? '' })
  }
  return e ? errorText(e, t, te, locale.value) : ''
})
</script>

<template>
  <section class="page">
    <p>
      <RouterLink to="/machines">
        {{ t('machines.back') }}
      </RouterLink>
    </p>
    <div class="page-head">
      <h1>{{ name }}</h1>
      <div
        v-if="machine && !editing"
        class="actions start"
      >
        <button
          type="button"
          class="secondary"
          @click="editing = true"
        >
          {{ t('machines.edit') }}
        </button>
        <button
          type="button"
          class="danger"
          :disabled="deleting"
          @click="confirming = true; deleteError = null"
        >
          {{ t('machines.delete') }}
        </button>
      </div>
    </div>
    <div
      v-if="confirming"
      class="banner warn"
      role="alertdialog"
      :aria-label="t('machines.delete')"
    >
      <AppIcon name="warn" /> {{ t('machines.deleteConfirm', { name }) }}
      <div class="actions start">
        <button
          type="button"
          class="secondary"
          @click="confirming = false"
        >
          {{ t('common.cancel') }}
        </button>
        <button
          type="button"
          class="danger"
          @click="remove"
        >
          {{ t('machines.delete') }}
        </button>
      </div>
    </div>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ missing ? t('errors.machine.not_found') : errorText(error, t, te, locale) }}
    </p>
    <p
      v-if="deleteText"
      class="error"
      role="alert"
    >
      {{ deleteText }}
    </p>
    <template v-if="machine">
      <ul
        v-if="machine.notes.length"
        class="notices"
      >
        <li
          v-for="(note, i) in machine.notes"
          :key="i"
          class="banner warn"
        >
          <AppIcon name="warn" /> {{ noteText(note, t, te) }}
        </li>
      </ul>
      <section
        v-if="editing"
        class="card"
      >
        <h2>{{ t('machines.edit') }}</h2>
        <MachineForm
          :name="name"
          :settings="machine.settings"
          :sites="sites"
          @saved="saved"
          @cancel="editing = false"
        />
      </section>
      <dl class="facts">
        <dt>{{ t('hosts.site') }}</dt>
        <dd>
          <RouterLink
            v-if="machine.site"
            :to="`/sites/${encodeURIComponent(machine.site)}`"
          >
            {{ machine.site }}
          </RouterLink>
          <span v-else>{{ t('sites.without') }}</span>
        </dd>
      </dl>
      <h2>{{ t('machines.guests') }}</h2>
      <p
        v-if="machine.guests.length === 0"
        class="hint"
      >
        {{ t('machines.noGuests') }}
      </p>
      <table
        v-else
        class="table agents-table"
      >
        <thead>
          <tr>
            <th scope="col">
              {{ t('machines.guest') }}
            </th>
            <th scope="col">
              {{ t('machines.form.kind') }}
            </th>
            <th scope="col">
              {{ t('machines.form.vmid') }}
            </th>
            <th scope="col">
              {{ t('agents.status') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="g in machine.guests"
            :key="`${g.host}:${g.name}`"
            :class="`reach-${guestState(g).tone}`"
          >
            <th
              scope="row"
              :data-label="t('machines.guest')"
            >
              <RouterLink
                v-if="g.host"
                :to="`/hosts/${encodeURIComponent(g.name)}`"
              >
                {{ g.name }}
              </RouterLink>
              <span v-else>{{ g.name }}</span>
              <span
                v-if="g.entered && g.entered !== g.name"
                class="muted"
              > ({{ t('machines.entered', { name: g.entered }) }})</span>
            </th>
            <td :data-label="t('machines.form.kind')">
              {{ g.kind ? t(`machines.kind.${g.kind}`) : '–' }}
            </td>
            <td :data-label="t('machines.form.vmid')">
              {{ g.vmid ?? '–' }}
            </td>
            <td :data-label="t('agents.status')">
              <span :class="`tag tag-${guestState(g).tone}`">{{ guestState(g).text }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p
        v-if="machine.guests.length"
        class="hint"
      >
        {{ t('machines.noSum') }}
      </p>
    </template>
  </section>
</template>
