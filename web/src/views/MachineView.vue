<script setup lang="ts">
// One machine (6.24): its guests with their state (agent connected, not reachable, without
// rosdock), joined by VMID with the guests entered by hand. Change and delete (D-98); a
// machine that hosts point to is not deleted, the answer names them. Prometheus values
// follow in A5. Above it the path back to the machines (D-108).
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { debounce, tone } from '../agents'
import { ApiError } from '../api'
import MachineForm from '../components/MachineForm.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import { on } from '../events'
import { errorText } from '../format'
import { useText } from '../i18n'
import { deleteMachine, getMachine, listSites, noteText, noteTone, type GuestRow, type MachinePage } from '../view'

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

const tones: Record<ReturnType<typeof tone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }

function guestState(g: GuestRow): { text: string; tone: Tone } {
  if (!g.host) {
    return { text: t('machines.withoutRosdock'), tone: 'quiet' }
  }
  const tn = tone({ reach: g.reach ?? 'never', muted: g.muted ? { until: '9999-12-31T00:00:00Z' } : undefined })
  return { text: g.muted && g.reach !== 'connected' ? t('agents.state.muted') : t(`agents.state.${g.reach ?? 'never'}`), tone: tones[tn] }
}

function rowTone(g: GuestRow): 'warn' | 'error' | undefined {
  const tn = guestState(g).tone
  return tn === 'error' || tn === 'warn' ? tn : undefined
}

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('machines.guest') },
  { key: 'kind', label: t('machines.form.kind') },
  // The VMID only where one is set: most machines are no Proxmox.
  ...(machine.value?.guests.some((g) => g.vmid) ? [{ key: 'vmid', label: t('machines.form.vmid'), mono: true }] : []),
  { key: 'state', label: t('agents.status') },
])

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
  <section class="page machine">
    <UiPageHeader
      :title="name"
      variant="detail"
      icon="machine"
      :path="[{ label: t('nav.machines'), to: '/machines' }, { label: name }]"
    >
      <template v-if="machine">
        {{ t('hosts.site') }}:
        <RouterLink
          v-if="machine.site"
          :to="`/sites/${encodeURIComponent(machine.site)}`"
        >
          {{ machine.site }}
        </RouterLink>
        <span v-else>{{ t('sites.without') }}</span>
      </template>
      <template
        v-if="machine && !editing"
        #actions
      >
        <UiButton @click="editing = true">
          {{ t('machines.edit') }}
        </UiButton>
        <UiButton
          variant="danger"
          :busy="deleting"
          @click="confirming = true; deleteError = null"
        >
          {{ t('machines.delete') }}
        </UiButton>
      </template>
    </UiPageHeader>
    <UiNotice
      v-if="confirming"
      tone="warn"
      role="alertdialog"
      :aria-label="t('machines.delete')"
    >
      {{ t('machines.deleteConfirm', { name }) }}
      <template #action>
        <UiButton @click="confirming = false">
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="danger"
          @click="remove"
        >
          {{ t('machines.delete') }}
        </UiButton>
      </template>
    </UiNotice>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.machine.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>
    <UiNotice
      v-if="deleteText"
      tone="error"
      role="alert"
    >
      {{ deleteText }}
    </UiNotice>
    <template v-if="machine">
      <ul
        v-if="machine.notes.length"
        class="machine-notes"
      >
        <li
          v-for="(note, i) in machine.notes"
          :key="i"
        >
          <UiNotice :tone="noteTone(note)">
            {{ noteText(note, t, te) }}
          </UiNotice>
        </li>
      </ul>
      <UiBox
        v-if="editing"
        :title="t('machines.edit')"
      >
        <MachineForm
          :name="name"
          :settings="machine.settings"
          :sites="sites"
          @saved="saved"
          @cancel="editing = false"
        />
      </UiBox>
      <UiBox
        flush
        :title="t('machines.guests')"
      >
        <template
          v-if="machine.guests.length"
          #intro
        >
          {{ t('machines.noSum') }}
        </template>
        <p
          v-if="machine.guests.length === 0"
          class="machine-empty"
        >
          {{ t('machines.noGuests') }}
        </p>
        <UiTable
          v-else
          :columns="columns"
          :rows="machine.guests"
          :row-key="(g) => `${g.host}:${g.name}`"
          :row-tone="rowTone"
          :caption="t('machines.guests')"
        >
          <template #cell-name="{ row: g }">
            <RouterLink
              v-if="g.host"
              :to="`/hosts/${encodeURIComponent(g.name)}`"
            >
              {{ g.name }}
            </RouterLink>
            <span v-else>{{ g.name }}</span>
            <span
              v-if="g.entered && g.entered !== g.name"
              class="machine-muted"
            > ({{ t('machines.entered', { name: g.entered }) }})</span>
          </template>
          <template #cell-kind="{ row: g }">
            {{ g.kind ? t(`machines.kind.${g.kind}`) : '–' }}
          </template>
          <template #cell-vmid="{ row: g }">
            {{ g.vmid ?? '–' }}
          </template>
          <template #cell-state="{ row: g }">
            <UiBadge
              :tone="guestState(g).tone"
              variant="plain"
              :label="guestState(g).text"
            />
          </template>
        </UiTable>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.machine {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.machine-notes {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.machine-empty {
  margin: 0;
  padding: var(--space-4);
  color: var(--color-text-muted);
}

.machine-muted {
  color: var(--color-text-muted);
}
</style>
