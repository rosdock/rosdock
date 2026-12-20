<script setup lang="ts">
// Where a host stands (6.24, D-93, D-98): its site and its machine, set only on the server.
// The site of a machine wins over the site of the host; each change is a commit. A box of
// the host page (D-106): the facts, and the form in place of them while editing.
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import { errorText } from '../format'
import type { HostDetail } from '../hosts'
import { useText } from '../i18n'
import { lowercase } from '../input'
import { deleteHostMachine, deleteHostSite, listMachines, listSites, putHostMachine, putHostSite, SITE_NAME, VMID, type MachineRow } from '../view'
import UiBox from './ui/UiBox.vue'
import UiButton from './ui/UiButton.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiTextField from './ui/UiTextField.vue'
import { RouterLink } from 'vue-router'

const props = defineProps<{ host: HostDetail }>()
const emit = defineEmits<{ changed: [] }>()
const { t, te, locale } = useText()
const listId = `${useId()}-sites`

const editing = ref(false)
const busy = ref(false)
const error = ref<unknown>(null)
const invalidSite = ref('')
const invalidVmid = ref('')
const machines = ref<MachineRow[]>([])
const sites = ref<string[]>([])
const form = reactive({ site: '', machine: '', kind: '', vmid: '' })

onMounted(async () => {
  try {
    const [m, s] = await Promise.all([listMachines({ limit: 500, sort: 'name' }), listSites()])
    machines.value = m.items
    sites.value = s.items.map((c) => c.name)
  } catch {
    // the form still works with typed names
  }
})

// A host directly on its machine (bare metal) has no VMID: the field goes, and so does its value,
// which the server would refuse.
watch(
  () => form.kind,
  (kind) => {
    if (kind === 'bare-metal') {
      form.vmid = ''
    }
  },
)

const machineSite = computed(() => machines.value.find((m) => m.name === form.machine)?.site ?? '')
const currentMachineSite = computed(() => machines.value.find((m) => m.name === props.host.machine?.name)?.site ?? '')

const facts = computed<Fact[]>(() => [
  { key: 'site', label: t('hosts.site'), value: props.host.site ? props.host.site : '–' },
  { key: 'machine', label: t('hosts.machine'), value: props.host.machine ? props.host.machine.name : '–' },
])
const machineOptions = computed<Option[]>(() => [
  { value: '', label: t('machines.without') },
  ...machines.value.map((m) => ({ value: m.name, label: m.site ? t('placement.machineAt', { machine: m.name, site: m.site }) : m.name })),
])
const kindOptions = computed<Option[]>(() => [
  { value: '', label: '–' },
  ...(['vm', 'lxc', 'bare-metal'] as const).map((k) => ({ value: k, label: t(`machines.kind.${k}`) })),
])
/** "LXC 101": how the host runs on its machine. */
const how = computed(() => {
  const m = props.host.machine
  return m ? [m.kind ? t(`machines.kind.${m.kind}`) : '', m.vmid ?? ''].filter(Boolean).join(' ') : ''
})

function edit() {
  const m = props.host.machine
  Object.assign(form, { site: currentMachineSite.value ? '' : (props.host.site ?? ''), machine: m?.name ?? '', kind: m?.kind ?? '', vmid: m?.vmid ? String(m.vmid) : '' })
  error.value = null
  invalidSite.value = ''
  invalidVmid.value = ''
  editing.value = true
}

async function save() {
  invalidSite.value = ''
  invalidVmid.value = ''
  // With a machine that has a site the field is locked and not sent: its value does not count.
  if (!machineSite.value && form.site && !SITE_NAME.test(form.site)) {
    invalidSite.value = t('errors.agent.site.invalid')
    return
  }
  if (form.vmid && !VMID.test(form.vmid)) {
    invalidVmid.value = t('machines.form.vmidInvalid')
    return
  }
  busy.value = true
  try {
    const name = props.host.name
    const old = props.host.machine
    const next = { name: form.machine, ...(form.kind ? { kind: form.kind as 'vm' | 'lxc' | 'bare-metal' } : {}), ...(form.vmid ? { vmid: Number(form.vmid) } : {}) }
    if (!form.machine && old) {
      await deleteHostMachine(name)
    } else if (form.machine && (old?.name !== next.name || (old.kind ?? '') !== form.kind || String(old.vmid ?? '') !== form.vmid)) {
      await putHostMachine(name, next)
    }
    // A machine with a site gives the host its site: an own entry would only contradict it.
    const before = currentMachineSite.value ? '' : (props.host.site ?? '')
    if (machineSite.value) {
      if (before) {
        await deleteHostSite(name)
      }
    } else if (form.site !== before) {
      await (form.site ? putHostSite(name, form.site) : deleteHostSite(name))
    }
    editing.value = false
    emit('changed')
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiBox :title="t('host.place.title')">
    <template v-if="!editing">
      <UiFacts :facts="facts">
        <template
          v-if="host.site"
          #site
        >
          <RouterLink :to="`/sites/${encodeURIComponent(host.site)}`">
            {{ host.site }}
          </RouterLink>
          <span
            v-if="currentMachineSite === host.site"
            class="quiet"
          > · {{ t('placement.fromMachine') }}</span>
        </template>
        <template
          v-if="host.machine"
          #machine
        >
          <RouterLink :to="`/machines/${encodeURIComponent(host.machine.name)}`">
            {{ host.machine.name }}
          </RouterLink>
          <span
            v-if="how"
            class="quiet"
          > · {{ how }}</span>
        </template>
      </UiFacts>
      <div>
        <UiButton
          size="sm"
          @click="edit"
        >
          {{ t('placement.edit') }}
        </UiButton>
      </div>
    </template>
    <form
      v-else
      class="host-placement-form"
      @submit.prevent="save"
    >
      <UiSelectField
        v-model="form.machine"
        :label="t('hosts.machine')"
        :options="machineOptions"
      />
      <p
        v-if="machines.length === 0"
        class="host-placement-note"
      >
        {{ t('placement.noMachines') }}
        <RouterLink to="/machines">
          {{ t('machines.title') }}
        </RouterLink>
      </p>
      <template v-if="form.machine">
        <UiSelectField
          v-model="form.kind"
          :label="t('machines.form.kind')"
          :options="kindOptions"
        />
        <UiTextField
          v-if="form.kind !== 'bare-metal'"
          v-model.trim="form.vmid"
          :label="t('machines.form.vmid')"
          :error="invalidVmid || undefined"
          inputmode="numeric"
          autocomplete="off"
        />
      </template>
      <UiTextField
        v-model.trim="form.site"
        :label="t('agents.siteOptional')"
        :hint="machineSite ? t('placement.siteOfMachine', { site: machineSite }) : t('placement.siteHint')"
        :error="invalidSite || undefined"
        :disabled="!!machineSite"
        :list="listId"
        autocomplete="off"
        autocapitalize="off"
        @input="form.site = lowercase($event, form.site)"
      />
      <datalist :id="listId">
        <option
          v-for="s in sites"
          :key="s"
          :value="s"
        />
      </datalist>
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ errorText(error, t, te, locale) }}
      </UiNotice>
      <div class="host-placement-actions">
        <UiButton @click="editing = false">
          {{ t('common.cancel') }}
        </UiButton>
        <UiButton
          variant="primary"
          type="submit"
          :busy="busy"
        >
          {{ t('placement.save') }}
        </UiButton>
      </div>
    </form>
  </UiBox>
</template>

<style scoped>
.host-placement-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.host-placement-note {
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.host-placement-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
