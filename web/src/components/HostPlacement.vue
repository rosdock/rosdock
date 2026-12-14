<script setup lang="ts">
// Where a host stands (6.24, D-93, D-98): its site and its machine, set only on the server.
// The site of a machine wins over the site of the host; each change is a commit.
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import { errorText } from '../format'
import type { HostDetail } from '../hosts'
import { useText } from '../i18n'
import { lowercase } from '../input'
import { deleteHostMachine, deleteHostSite, listMachines, listSites, putHostMachine, putHostSite, SITE_NAME, VMID, type MachineRow } from '../view'

const props = defineProps<{ host: HostDetail }>()
const emit = defineEmits<{ changed: [] }>()
const { t, te, locale } = useText()
const id = useId()

const editing = ref(false)
const busy = ref(false)
const error = ref<unknown>(null)
const invalid = ref('')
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
// which the server would refuse (issue #31).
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

function edit() {
  const m = props.host.machine
  Object.assign(form, { site: currentMachineSite.value ? '' : (props.host.site ?? ''), machine: m?.name ?? '', kind: m?.kind ?? '', vmid: m?.vmid ? String(m.vmid) : '' })
  error.value = null
  invalid.value = ''
  editing.value = true
}

async function save() {
  invalid.value = ''
  // With a machine that has a site the field is locked and not sent: its value does not count.
  if (!machineSite.value && form.site && !SITE_NAME.test(form.site)) {
    invalid.value = t('errors.agent.site.invalid')
    return
  }
  if (form.vmid && !VMID.test(form.vmid)) {
    invalid.value = t('machines.form.vmidInvalid')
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
  <dt>{{ t('hosts.site') }}</dt>
  <dd>
    <RouterLink
      v-if="host.site"
      :to="`/sites/${encodeURIComponent(host.site)}`"
    >
      {{ host.site }}
    </RouterLink>
    <span v-else>–</span>
    <span
      v-if="host.site && currentMachineSite === host.site"
      class="muted"
    > · {{ t('placement.fromMachine') }}</span>
  </dd>
  <dt>{{ t('hosts.machine') }}</dt>
  <dd>
    <template v-if="host.machine">
      <RouterLink :to="`/machines/${encodeURIComponent(host.machine.name)}`">
        {{ host.machine.name }}
      </RouterLink>
      <span
        v-if="host.machine.kind || host.machine.vmid"
        class="muted"
      > · {{ [host.machine.kind ? t(`machines.kind.${host.machine.kind}`) : '', host.machine.vmid ?? ''].filter(Boolean).join(' ') }}</span>
    </template>
    <span v-else>–</span>
    <button
      v-if="!editing"
      type="button"
      class="secondary placement-edit"
      @click="edit"
    >
      {{ t('placement.edit') }}
    </button>
  </dd>
  <dd
    v-if="editing"
    class="placement-form"
  >
    <form @submit.prevent="save">
      <label :for="`${id}-machine`">{{ t('hosts.machine') }}</label>
      <select
        :id="`${id}-machine`"
        v-model="form.machine"
      >
        <option value="">
          {{ t('machines.without') }}
        </option>
        <option
          v-for="m in machines"
          :key="m.name"
          :value="m.name"
        >
          {{ m.site ? t('placement.machineAt', { machine: m.name, site: m.site }) : m.name }}
        </option>
      </select>
      <p
        v-if="machines.length === 0"
        class="hint"
      >
        {{ t('placement.noMachines') }}
        <RouterLink to="/machines">
          {{ t('machines.title') }}
        </RouterLink>
      </p>
      <template v-if="form.machine">
        <label :for="`${id}-kind`">{{ t('machines.form.kind') }}</label>
        <select
          :id="`${id}-kind`"
          v-model="form.kind"
        >
          <option value="">
            –
          </option>
          <option value="vm">
            {{ t('machines.kind.vm') }}
          </option>
          <option value="lxc">
            {{ t('machines.kind.lxc') }}
          </option>
          <option value="bare-metal">
            {{ t('machines.kind.bare-metal') }}
          </option>
        </select>
        <template v-if="form.kind !== 'bare-metal'">
          <label :for="`${id}-vmid`">{{ t('machines.form.vmid') }}</label>
          <input
            :id="`${id}-vmid`"
            v-model.trim="form.vmid"
            type="text"
            inputmode="numeric"
            autocomplete="off"
          >
        </template>
      </template>
      <label :for="`${id}-site`">{{ t('agents.siteOptional') }}</label>
      <input
        :id="`${id}-site`"
        v-model.trim="form.site"
        type="text"
        autocomplete="off"
        autocapitalize="off"
        :list="`${id}-sites`"
        :disabled="!!machineSite"
        :aria-describedby="`${id}-site-hint`"
        @input="form.site = lowercase($event, form.site)"
      >
      <datalist :id="`${id}-sites`">
        <option
          v-for="s in sites"
          :key="s"
          :value="s"
        />
      </datalist>
      <p
        :id="`${id}-site-hint`"
        class="hint"
      >
        {{ machineSite ? t('placement.siteOfMachine', { site: machineSite }) : t('placement.siteHint') }}
      </p>
      <p
        v-if="invalid"
        class="error"
        role="alert"
      >
        {{ invalid }}
      </p>
      <p
        v-if="error"
        class="error"
        role="alert"
      >
        {{ errorText(error, t, te, locale) }}
      </p>
      <div class="actions start">
        <button
          type="button"
          class="secondary"
          @click="editing = false"
        >
          {{ t('common.cancel') }}
        </button>
        <button
          type="submit"
          :disabled="busy"
        >
          {{ t('placement.save') }}
        </button>
      </div>
    </form>
  </dd>
</template>
