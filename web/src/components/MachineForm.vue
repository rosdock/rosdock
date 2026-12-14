<script setup lang="ts">
// Form of a machine (D-98): name (only when new), site and the guests without rosdock with
// kind and VMID. Each save is a commit and an audit entry.
import { computed, reactive, ref, useId } from 'vue'
import { errorText } from '../format'
import { useText } from '../i18n'
import { lowercase } from '../input'
import { putMachine, SITE_NAME, VMID, type Guest, type MachineSettings } from '../view'
import UiButton from './ui/UiButton.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiTextField from './ui/UiTextField.vue'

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
const kinds = computed<Option[]>(() => [
  { value: '', label: '–' },
  { value: 'vm', label: t('machines.kind.vm') },
  { value: 'lxc', label: t('machines.kind.lxc') },
])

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
    <UiTextField
      v-if="!props.name"
      v-model.trim="form.name"
      :label="t('machines.name')"
      :hint="t('machines.form.nameHint')"
      autocomplete="off"
      autocapitalize="off"
      required
      @input="form.name = lowercase($event, form.name)"
    />
    <UiTextField
      v-model.trim="form.site"
      :label="t('agents.siteOptional')"
      autocomplete="off"
      autocapitalize="off"
      :list="`${id}-sites`"
      @input="form.site = lowercase($event, form.site)"
    />
    <datalist :id="`${id}-sites`">
      <option
        v-for="s in sites"
        :key="s"
        :value="s"
      />
    </datalist>
    <fieldset class="machine-form-guests">
      <legend>{{ t('machines.form.guests') }}</legend>
      <p class="machine-form-hint">
        {{ t('machines.form.guestsHint') }}
      </p>
      <div
        v-for="(g, i) in form.guests"
        :key="i"
        class="machine-form-guest"
      >
        <UiTextField
          v-model="g.name"
          :label="t('machines.form.guestNameLabel')"
          autocomplete="off"
        />
        <UiSelectField
          v-model="g.kind"
          :label="t('machines.form.kind')"
          :options="kinds"
        />
        <UiTextField
          v-model="g.vmid"
          :label="t('machines.form.vmid')"
          inputmode="numeric"
          autocomplete="off"
        />
        <UiButton
          variant="quiet"
          :aria-label="t('machines.form.removeGuest', { name: g.name || i + 1 })"
          @click="form.guests.splice(i, 1)"
        >
          {{ t('machines.form.remove') }}
        </UiButton>
      </div>
      <div>
        <UiButton
          icon="plus"
          @click="addGuest"
        >
          {{ t('machines.form.addGuest') }}
        </UiButton>
      </div>
    </fieldset>
    <UiNotice
      v-if="invalid"
      tone="error"
      role="alert"
    >
      {{ invalid }}
    </UiNotice>
    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ errorText(error, t, te, locale) }}
    </UiNotice>
    <div class="machine-form-actions">
      <UiButton
        variant="primary"
        type="submit"
        :busy="busy"
      >
        {{ t('machines.form.save') }}
      </UiButton>
      <UiButton @click="emit('cancel')">
        {{ t('common.cancel') }}
      </UiButton>
    </div>
  </form>
</template>

<style scoped>
.machine-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: var(--layout-form-max);
}

.machine-form-guests {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.machine-form-guests legend {
  margin-bottom: var(--space-1);
  padding: 0;
  font-weight: var(--weight-strong);
}

.machine-form-hint {
  margin: 0;
  font-size: var(--text-sm);
  color: var(--color-text-muted);
}

.machine-form-guest {
  display: grid;
  grid-template-columns: minmax(10rem, 2fr) minmax(6rem, 1fr) minmax(6rem, 1fr) auto;
  align-items: end;
  gap: var(--space-2) var(--space-3);
}

.machine-form-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

@media (max-width: 639.98px) {
  .machine-form-guest {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    padding-bottom: var(--space-3);
    border-bottom: 1px solid var(--color-line-soft);
  }

  .machine-form-guest > :first-child {
    grid-column: 1 / -1;
  }
}
</style>
