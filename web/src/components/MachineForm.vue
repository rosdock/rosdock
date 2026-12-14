<script setup lang="ts">
// Form of a machine (D-98): name (only when new), site and the guests without rosdock with
// kind and VMID. Each save is a commit and an audit entry.
import { reactive, ref, useId } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { lowercase } from '../input'
import { putMachine, SITE_NAME, VMID, type Guest, type MachineSettings } from '../view'

const props = defineProps<{ name?: string; settings?: MachineSettings; sites: string[] }>()
const emit = defineEmits<{ saved: [name: string]; cancel: [] }>()
const { t, te, locale } = useText()
const id = useId()

const form = reactive({
  name: props.name ?? '',
  site: props.settings?.site ?? '',
  guests: (props.settings?.guests ?? []).map((g) => ({ name: g.name, kind: g.kind ?? '', vmid: g.vmid ? String(g.vmid) : '' })),
})
const error = ref<unknown>(null)
const busy = ref(false)
const invalid = ref('')

function addGuest() {
  form.guests.push({ name: '', kind: '', vmid: '' })
}

function check(): string {
  if (!SITE_NAME.test(form.name)) {
    return t('machines.form.nameInvalid')
  }
  if (form.site && !SITE_NAME.test(form.site)) {
    return t('errors.agent.site.invalid')
  }
  for (const g of form.guests) {
    if (!g.name.trim()) {
      return t('machines.form.guestName')
    }
    if (g.vmid && !VMID.test(g.vmid)) {
      return t('machines.form.vmidInvalid')
    }
  }
  return ''
}

async function save() {
  invalid.value = check()
  if (invalid.value) {
    return
  }
  busy.value = true
  try {
    const guests: Guest[] = form.guests.map((g) => ({
      name: g.name.trim(),
      ...(g.kind ? { kind: g.kind } : {}),
      ...(g.vmid ? { vmid: Number(g.vmid) } : {}),
    }))
    await putMachine(form.name, { ...(form.site ? { site: form.site } : {}), guests })
    error.value = null
    emit('saved', form.name)
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <form
    class="machine-form"
    @submit.prevent="save"
  >
    <label
      v-if="!props.name"
      :for="`${id}-name`"
    >{{ t('machines.name') }}</label>
    <input
      v-if="!props.name"
      :id="`${id}-name`"
      v-model.trim="form.name"
      type="text"
      autocomplete="off"
      autocapitalize="off"
      required
      :aria-describedby="`${id}-name-hint`"
      @input="form.name = lowercase($event, form.name)"
    >
    <p
      v-if="!props.name"
      :id="`${id}-name-hint`"
      class="hint"
    >
      {{ t('machines.form.nameHint') }}
    </p>
    <label :for="`${id}-site`">{{ t('agents.siteOptional') }}</label>
    <input
      :id="`${id}-site`"
      v-model.trim="form.site"
      type="text"
      autocomplete="off"
      autocapitalize="off"
      :list="`${id}-sites`"
      @input="form.site = lowercase($event, form.site)"
    >
    <datalist :id="`${id}-sites`">
      <option
        v-for="s in sites"
        :key="s"
        :value="s"
      />
    </datalist>
    <fieldset>
      <legend>{{ t('machines.form.guests') }}</legend>
      <p class="hint">
        {{ t('machines.form.guestsHint') }}
      </p>
      <div
        v-for="(g, i) in form.guests"
        :key="i"
        class="guest-row"
      >
        <label :for="`${id}-g${i}-name`">{{ t('machines.form.guestNameLabel') }}
          <input
            :id="`${id}-g${i}-name`"
            v-model="g.name"
            type="text"
            autocomplete="off"
          ></label>
        <label :for="`${id}-g${i}-kind`">{{ t('machines.form.kind') }}
          <select
            :id="`${id}-g${i}-kind`"
            v-model="g.kind"
          >
            <option value="">–</option>
            <option value="vm">{{ t('machines.kind.vm') }}</option>
            <option value="lxc">{{ t('machines.kind.lxc') }}</option>
          </select></label>
        <label :for="`${id}-g${i}-vmid`">{{ t('machines.form.vmid') }}
          <input
            :id="`${id}-g${i}-vmid`"
            v-model="g.vmid"
            type="text"
            inputmode="numeric"
            autocomplete="off"
          ></label>
        <button
          type="button"
          class="secondary"
          :aria-label="t('machines.form.removeGuest', { name: g.name || i + 1 })"
          @click="form.guests.splice(i, 1)"
        >
          {{ t('machines.form.remove') }}
        </button>
      </div>
      <button
        type="button"
        class="secondary"
        @click="addGuest"
      >
        {{ t('machines.form.addGuest') }}
      </button>
    </fieldset>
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
    <div class="actions">
      <button
        type="button"
        class="secondary"
        @click="emit('cancel')"
      >
        {{ t('common.cancel') }}
      </button>
      <button
        type="submit"
        :disabled="busy"
      >
        {{ t('machines.form.save') }}
      </button>
    </div>
  </form>
</template>
