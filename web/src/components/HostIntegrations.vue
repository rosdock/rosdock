<script setup lang="ts">
// The integrations of one host (D-158): for each, as global, on or off. "As global" names what
// the global switch says, so nobody has to look it up; every save is a commit of the file of
// the host and an entry in the log. With more than one DNS server the host can leave some out,
// for example a public one for a host that only the home network knows.
import { computed, reactive, ref, watch } from 'vue'
import { errorText } from '../format'
import type { HostDetail } from '../hosts'
import { useText } from '../i18n'
import { putHostDNSCheck, putHostDNSSkip } from '../dnscheck'
import { INTEGRATIONS, putHostIntegrations, type Integration, type IntegrationOverrides } from '../integrations'
import UiBox from './ui/UiBox.vue'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'

const props = defineProps<{ host: HostDetail }>()
const emit = defineEmits<{ changed: [] }>()

const { t, te, locale } = useText()

type Choice = 'inherit' | 'on' | 'off'
const choiceOf = (v: boolean | null | undefined): Choice => (v === true ? 'on' : v === false ? 'off' : 'inherit')
const valueOf = (c: Choice): boolean | null => (c === 'on' ? true : c === 'off' ? false : null)

const form = reactive<Record<Integration | 'dns_check', Choice>>({ sablier: 'inherit', dnsweaver: 'inherit', dns_check: 'inherit' })
/** The DNS servers that this host asks: those of the global settings it does not leave out. */
const asked = ref<string[]>([])
const servers = computed(() => props.host.integrations?.dns_servers ?? [])
const askedNow = () => servers.value.filter((s) => !(props.host.integrations?.dns_skip ?? []).includes(s))
const busy = ref(false)
const error = ref<unknown>(null)
const saved = ref(false)

function reset() {
  for (const k of INTEGRATIONS) {
    form[k] = choiceOf(props.host.integrations?.own[k])
  }
  form.dns_check = choiceOf(props.host.integrations?.dns_check)
  asked.value = askedNow()
}
// The page loads the host again on every event of it; only a change of the stored switches
// replaces what is being chosen.
watch(
  () =>
    JSON.stringify([
      props.host.integrations?.own ?? {},
      props.host.integrations?.dns_check ?? null,
      props.host.integrations?.dns_servers ?? [],
      props.host.integrations?.dns_skip ?? [],
    ]),
  reset,
  { immediate: true },
)

const integrationsChanged = computed(() => INTEGRATIONS.some((k) => form[k] !== choiceOf(props.host.integrations?.own[k])))
const dnsChanged = computed(() => form.dns_check !== choiceOf(props.host.integrations?.dns_check))
const skipChanged = computed(() => [...asked.value].sort().join('\n') !== [...askedNow()].sort().join('\n'))
const changed = computed(() => integrationsChanged.value || dnsChanged.value || skipChanged.value)
// Only a change to "none" is held back: a file that already leaves all out must not block the
// other switches.
const noneAsked = computed(() => skipChanged.value && servers.value.length > 1 && asked.value.length === 0)
const dnsOptions = computed<Option[]>(() => [
  { value: 'inherit', label: t('host.integrations.inherit', { state: props.host.integrations?.global_dns_check ? 'on' : 'off' }) },
  { value: 'on', label: t('host.integrations.on') },
  { value: 'off', label: t('host.integrations.off') },
])

const options = (k: Integration): Option[] => [
  { value: 'inherit', label: t('host.integrations.inherit', { state: props.host.integrations?.global[k] === false ? 'off' : 'on' }) },
  { value: 'on', label: t('host.integrations.on') },
  { value: 'off', label: t('host.integrations.off') },
]

async function save() {
  if (noneAsked.value) {
    return
  }
  busy.value = true
  error.value = null
  saved.value = false
  try {
    if (integrationsChanged.value) {
      const o = Object.fromEntries(INTEGRATIONS.map((k) => [k, valueOf(form[k])])) as IntegrationOverrides
      await putHostIntegrations(props.host.name, o)
    }
    if (dnsChanged.value) {
      await putHostDNSCheck(props.host.name, valueOf(form.dns_check))
    }
    if (skipChanged.value) {
      await putHostDNSSkip(
        props.host.name,
        servers.value.filter((s) => !asked.value.includes(s)),
      )
    }
    saved.value = true
    emit('changed')
  } catch (e) {
    error.value = e
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiBox :title="t('host.integrations.title')">
    <template #intro>
      {{ t('host.integrations.intro') }}
    </template>
    <form
      class="host-integrations"
      @submit.prevent="save"
    >
      <UiSelectField
        v-for="k in INTEGRATIONS"
        :key="k"
        v-model="form[k]"
        :label="t(`integrationSettings.${k}.title`)"
        :options="options(k)"
      />
      <UiSelectField
        v-model="form.dns_check"
        :label="t('dnsCheck.title')"
        :hint="t('host.integrations.dnsCheckHint')"
        :options="dnsOptions"
      />
      <UiCheckGroup
        v-if="servers.length > 1"
        :label="t('host.integrations.dnsServers')"
      >
        <UiCheck
          v-for="s in servers"
          :key="s"
          v-model="asked"
          :value="s"
          :label="s"
        />
        <p class="host-integrations-hint">
          {{ t('host.integrations.dnsServersHint') }}
        </p>
      </UiCheckGroup>
      <UiNotice
        v-if="noneAsked"
        tone="warn"
        role="alert"
      >
        {{ t('host.integrations.dnsServersNone') }}
      </UiNotice>
      <UiNotice
        v-if="error"
        tone="error"
        role="alert"
      >
        {{ errorText(error, t, te, locale) }}
      </UiNotice>
      <UiNotice
        v-if="saved && !changed"
        tone="ok"
        role="status"
      >
        {{ t('host.integrations.saved') }}
      </UiNotice>
      <div>
        <UiButton
          size="sm"
          variant="primary"
          type="submit"
          :busy="busy"
          :disabled="!changed || noneAsked"
        >
          {{ t('host.integrations.save') }}
        </UiButton>
      </div>
    </form>
  </UiBox>
</template>

<style scoped>
.host-integrations {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.host-integrations-hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}
</style>
