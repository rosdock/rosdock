<script setup lang="ts">
// The integrations of one host (D-158): for each, as global, on or off. "As global" names what
// the global switch says, so nobody has to look it up; every save is a commit of the file of
// the host and an entry in the log. With more than one DNS server the host can leave some out,
// for example a public one for a host that only the home network knows. With the check on, the
// host can name where its names lead (its reverse proxy, say) and names of its own to check. A
// host with an agent of its own can let it look the names up at its own DNS server (D-171).
import { computed, reactive, ref, watch } from 'vue'
import { errorText } from '../format'
import type { HostDetail } from '../hosts'
import { useText } from '../i18n'
import { dnsKey, MAX_NAMES, putHostDNSAgent, putHostDNSCheck, putHostDNSNames, putHostDNSSkip, validDNSName, validTarget } from '../dnscheck'
import { INTEGRATIONS, putHostIntegrations, type Integration, type IntegrationOverrides } from '../integrations'
import UiBox from './ui/UiBox.vue'
import UiButton from './ui/UiButton.vue'
import UiCheck from './ui/UiCheck.vue'
import UiCheckGroup from './ui/UiCheckGroup.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiTextField from './ui/UiTextField.vue'

const props = defineProps<{ host: HostDetail }>()
const emit = defineEmits<{ changed: [] }>()

const { t, te, locale } = useText()

type Choice = 'inherit' | 'on' | 'off'
const choiceOf = (v: boolean | null | undefined): Choice => (v === true ? 'on' : v === false ? 'off' : 'inherit')
const valueOf = (c: Choice): boolean | null => (c === 'on' ? true : c === 'off' ? false : null)

const form = reactive<Record<Integration | 'dns_check' | 'dns_agent', Choice>>({
  sablier: 'inherit',
  dnsweaver: 'inherit',
  dns_check: 'inherit',
  dns_agent: 'inherit',
})
/** The DNS servers that this host asks: those of the global settings it does not leave out. */
const asked = ref<string[]>([])
const servers = computed(() => props.host.integrations?.dns_servers ?? [])
const askedNow = () => servers.value.filter((s) => !(props.host.integrations?.dns_skip ?? []).includes(s))
/** The target of the host and its names entered by hand, as being edited. */
const target = ref('')
interface NameRow {
  key: number
  name: string
  target: string
}
const names = ref<NameRow[]>([])
let nextKey = 0
const storedNames = () => (props.host.integrations?.dns_names ?? []).map((n) => ({ key: nextKey++, name: n.name, target: n.target }))
const busy = ref(false)
const error = ref<unknown>(null)
const saved = ref(false)
/** Save was pressed: from then on wrong names show their error. */
const tried = ref(false)

function reset() {
  for (const k of INTEGRATIONS) {
    form[k] = choiceOf(props.host.integrations?.own[k])
  }
  form.dns_check = choiceOf(props.host.integrations?.dns_check)
  form.dns_agent = choiceOf(props.host.integrations?.dns_agent)
  asked.value = askedNow()
  target.value = props.host.integrations?.dns_target ?? ''
  names.value = storedNames()
  tried.value = false
}
// The page loads the host again on every event of it; only a change of the stored switches
// replaces what is being chosen.
watch(
  () =>
    JSON.stringify([
      props.host.integrations?.own ?? {},
      props.host.integrations?.dns_check ?? null,
      props.host.integrations?.dns_agent ?? null,
      props.host.integrations?.dns_servers ?? [],
      props.host.integrations?.dns_skip ?? [],
      props.host.integrations?.dns_target ?? '',
      props.host.integrations?.dns_names ?? [],
    ]),
  reset,
  { immediate: true },
)

const integrationsChanged = computed(() => INTEGRATIONS.some((k) => form[k] !== choiceOf(props.host.integrations?.own[k])))
const dnsChanged = computed(() => form.dns_check !== choiceOf(props.host.integrations?.dns_check))
const agentChanged = computed(() => form.dns_agent !== choiceOf(props.host.integrations?.dns_agent))
const skipChanged = computed(() => [...asked.value].sort().join('\n') !== [...askedNow()].sort().join('\n'))
const typed = () => names.value.map((n) => ({ name: n.name.trim(), target: n.target.trim() }))
const namesChanged = computed(
  () =>
    target.value.trim() !== (props.host.integrations?.dns_target ?? '') ||
    JSON.stringify(typed()) !== JSON.stringify((props.host.integrations?.dns_names ?? []).map((n) => ({ name: n.name, target: n.target }))),
)
const changed = computed(
  () => integrationsChanged.value || dnsChanged.value || agentChanged.value || skipChanged.value || namesChanged.value,
)
/** Whether the names of this host are checked with the switches as chosen: the check needs dnsweaver. */
const checked = computed(() => {
  const i = props.host.integrations
  const on = (c: Choice, global: boolean) => (c === 'inherit' ? global : c === 'on')
  return on(form.dnsweaver, i?.global.dnsweaver !== false) && on(form.dns_check, !!i?.global_dns_check)
})
const targetError = computed(() => (validTarget(target.value) ? undefined : t('dnsCheck.targetInvalid')))
function nameError(row: NameRow): string | undefined {
  if (!tried.value) {
    return undefined
  }
  if (!validDNSName(row.name)) {
    return t('host.integrations.dnsNameInvalid')
  }
  return names.value.some((n) => n !== row && dnsKey(n.name) === dnsKey(row.name)) ? t('host.integrations.dnsNameTwice') : undefined
}
const rowTargetError = (row: NameRow) => (validTarget(row.target) ? undefined : t('dnsCheck.targetInvalid'))
const namesWrong = computed(
  () =>
    !!targetError.value ||
    names.value.some((n, i) => !validDNSName(n.name) || !validTarget(n.target) || names.value.findIndex((m) => dnsKey(m.name) === dnsKey(n.name)) !== i),
)
function addName() {
  names.value.push({ key: nextKey++, name: '', target: '' })
}
function removeName(row: NameRow) {
  names.value = names.value.filter((n) => n !== row)
}
// Only a change to "none" is held back: a file that already leaves all out must not block the
// other switches.
const noneAsked = computed(() => skipChanged.value && servers.value.length > 1 && asked.value.length === 0)
const dnsOptions = computed<Option[]>(() => [
  { value: 'inherit', label: t('host.integrations.inherit', { state: props.host.integrations?.global_dns_check ? 'on' : 'off' }) },
  { value: 'on', label: t('host.integrations.on') },
  { value: 'off', label: t('host.integrations.off') },
])

const agentOptions = computed<Option[]>(() => [
  { value: 'inherit', label: t('host.integrations.inherit', { state: props.host.integrations?.global_dns_agent ? 'on' : 'off' }) },
  { value: 'on', label: t('host.integrations.on') },
  { value: 'off', label: t('host.integrations.off') },
])

const options = (k: Integration): Option[] => [
  { value: 'inherit', label: t('host.integrations.inherit', { state: props.host.integrations?.global[k] === false ? 'off' : 'on' }) },
  { value: 'on', label: t('host.integrations.on') },
  { value: 'off', label: t('host.integrations.off') },
]

async function save() {
  tried.value = true
  if (noneAsked.value || (namesChanged.value && namesWrong.value)) {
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
    if (agentChanged.value) {
      await putHostDNSAgent(props.host.name, valueOf(form.dns_agent))
    }
    if (skipChanged.value) {
      await putHostDNSSkip(
        props.host.name,
        servers.value.filter((s) => !asked.value.includes(s)),
      )
    }
    if (namesChanged.value) {
      await putHostDNSNames(props.host.name, target.value.trim(), typed())
    }
    saved.value = true
    tried.value = false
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
      <UiSelectField
        v-if="host.integrations?.remote"
        v-model="form.dns_agent"
        :label="t('host.integrations.dnsAgent')"
        :hint="t('host.integrations.dnsAgentHint')"
        :options="agentOptions"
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
      <template v-if="checked">
        <UiTextField
          v-model="target"
          :label="t('host.integrations.dnsTarget')"
          :hint="t('host.integrations.dnsTargetHint')"
          :error="targetError"
          placeholder="192.168.1.10"
          autocomplete="off"
          width="20rem"
        />
        <fieldset class="host-dns-names">
          <legend class="host-dns-names-title">
            {{ t('host.integrations.dnsNames') }}
          </legend>
          <p class="host-integrations-hint">
            {{ t('host.integrations.dnsNamesHint') }}
          </p>
          <div
            v-for="(row, i) in names"
            :key="row.key"
            class="host-dns-name"
          >
            <UiTextField
              v-model="row.name"
              :label="t('host.integrations.dnsName', { n: i + 1 })"
              :error="nameError(row)"
              placeholder="nas.example.org"
              autocomplete="off"
              width="18rem"
            />
            <UiTextField
              v-model="row.target"
              :label="t('host.integrations.dnsNameTarget', { n: i + 1 })"
              :error="rowTargetError(row)"
              :placeholder="target.trim() || undefined"
              autocomplete="off"
              width="14rem"
            />
            <UiButton
              size="sm"
              variant="quiet"
              @click="removeName(row)"
            >
              {{ t('host.integrations.dnsNameRemove', { n: i + 1 }) }}
            </UiButton>
          </div>
          <div v-if="names.length < MAX_NAMES">
            <UiButton
              size="sm"
              @click="addName"
            >
              {{ t('host.integrations.dnsNameAdd') }}
            </UiButton>
          </div>
        </fieldset>
      </template>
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
          :disabled="!changed || noneAsked || (tried && namesChanged && namesWrong)"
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

.host-dns-names {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: var(--space-3) var(--space-4) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
}

.host-dns-names-title {
  padding: 0 var(--space-1);
  font-size: var(--text-sm);
  font-weight: var(--weight-semibold);
}

/* Name, target and button side by side where there is room, else one below the other. */
.host-dns-name {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  align-items: flex-end;
}

.host-dns-name + .host-dns-name {
  padding-top: var(--space-3);
  border-top: 1px solid var(--color-line);
}
</style>
