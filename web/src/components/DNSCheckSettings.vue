<script setup lang="ts">
// The DNS check for all hosts (D-162): on or off, how often, which DNS server, and what the
// last questions brought. Off from the start, as the names go to a DNS server. Every save is a
// commit of /_rosdock.yml and an entry in the log; "Check now" is neither.
import { computed, onMounted, reactive, ref } from 'vue'
import { checkDNSNow, DNS_SYSTEM, getDNSCheck, INTERVALS, putDNSCheck, validServerAddress, type DNSCheckPage, type DNSServerStatus } from '../dnscheck'
import { errorText, formatAgo, formatNumber } from '../format'
import { useText } from '../i18n'
import UiBox from './ui/UiBox.vue'
import UiButton from './ui/UiButton.vue'
import UiFacts, { type Fact } from './ui/UiFacts.vue'
import UiNotice from './ui/UiNotice.vue'
import UiSelectField, { type Option } from './ui/UiSelectField.vue'
import UiSwitch from './ui/UiSwitch.vue'
import UiTextField from './ui/UiTextField.vue'

/** dnsweaver: whether the integration is on for all hosts; the check needs it. */
defineProps<{ dnsweaver: boolean }>()
const { t, te, locale } = useText()

const loaded = ref<DNSCheckPage | null>(null)
const form = reactive<{ enabled: boolean; minutes: string; which: 'system' | 'own'; address: string; name: string }>({ enabled: false, minutes: '60', which: 'system', address: '', name: '' })
const state = reactive<{ busy: boolean; error: unknown; saved: boolean }>({ busy: false, error: null, saved: false })
const now = reactive<{ busy: boolean; error: unknown; started: boolean }>({ busy: false, error: null, started: false })
const tried = ref(false)

function fill(p: DNSCheckPage) {
  const s = p.servers[0] ?? { name: 'System', address: DNS_SYSTEM }
  Object.assign(form, {
    enabled: p.enabled,
    minutes: String(p.interval_minutes),
    which: s.address === DNS_SYSTEM ? 'system' : 'own',
    address: s.address === DNS_SYSTEM ? '' : s.address,
    name: s.address === DNS_SYSTEM ? '' : s.name,
  })
}
async function load() {
  loaded.value = await getDNSCheck()
  fill(loaded.value)
}
onMounted(async () => {
  try {
    await load()
  } catch (e) {
    state.error = e
  }
})

const server = computed(() =>
  form.which === 'system'
    ? { name: 'System', address: DNS_SYSTEM }
    : { name: form.name.trim() || t('dnsCheck.ownName'), address: form.address.trim() },
)
const changed = computed(() => {
  const p = loaded.value
  if (!p) {
    return false
  }
  const s = p.servers[0]
  return p.enabled !== form.enabled || String(p.interval_minutes) !== form.minutes || s?.name !== server.value.name || s?.address !== server.value.address
})
const addressError = computed(() =>
  tried.value && form.which === 'own' && !validServerAddress(form.address) ? t('dnsCheck.addressInvalid') : undefined,
)
const nameError = computed(() =>
  tried.value && form.which === 'own' && [...form.name.trim()].length > 40 ? t('dnsCheck.nameTooLong') : undefined,
)

const intervals = computed<Option[]>(() =>
  INTERVALS.map((m) => ({ value: String(m), label: m < 60 ? t('dnsCheck.minutes', { count: m }) : t('dnsCheck.hours', { count: m / 60 }) })),
)
const choices = computed<Option[]>(() => [
  { value: 'system', label: loaded.value?.system ? t('dnsCheck.system', { address: loaded.value.system }) : t('dnsCheck.systemNone') },
  { value: 'own', label: t('dnsCheck.own') },
])

async function save() {
  tried.value = true
  if (addressError.value || nameError.value) {
    return
  }
  Object.assign(state, { busy: true, error: null, saved: false })
  try {
    await putDNSCheck({ enabled: form.enabled, interval_minutes: Number(form.minutes), servers: [server.value] })
    await load()
    state.saved = true
    tried.value = false
  } catch (e) {
    state.error = e
  } finally {
    state.busy = false
  }
}

async function checkNow() {
  Object.assign(now, { busy: true, error: null, started: false })
  try {
    await checkDNSNow()
    now.started = true
    loaded.value = await getDNSCheck()
  } catch (e) {
    now.error = e
  } finally {
    now.busy = false
  }
}

const meta = computed(() => {
  const p = loaded.value
  if (!p) {
    return ''
  }
  const base = p.enabled ? t('dnsCheck.on') : t('dnsCheck.off')
  return p.own ? `${base} · ${t('integrationSettings.own', { count: p.own })}` : base
})

function facts(s: DNSServerStatus): Fact[] {
  return [
    { key: 'address', label: t('dnsCheck.status.address'), value: s.address || t('dnsCheck.status.noAddress'), mono: !!s.address },
    { key: 'names', label: t('dnsCheck.status.names'), value: formatNumber(s.names, locale.value) },
    { key: 'failed', label: t('dnsCheck.status.failed'), value: s.failed ? t('dnsCheck.status.failedText', { count: s.failed, code: s.code ? t(`dnsCheck.code.${s.code}`) : '' }) : t('dnsCheck.status.none') },
    { key: 'last', label: t('dnsCheck.status.last'), value: s.last ? formatAgo(s.last, Date.now(), locale.value) : t('dnsCheck.status.never') },
  ]
}
const running = computed(() => (loaded.value?.status ?? []).filter((s) => s.names > 0))
</script>

<template>
  <UiBox
    :title="t('dnsCheck.title')"
    :meta="meta"
  >
    <div class="dns-check">
      <p class="dns-check-text">
        {{ t('dnsCheck.text') }}
      </p>
      <UiNotice
        v-if="!dnsweaver"
        tone="info"
      >
        {{ t('dnsCheck.needsDNSWeaver') }}
      </UiNotice>
      <UiNotice
        v-if="loaded?.problem"
        tone="warn"
      >
        {{ t('agents.settingsProblem', { path: loaded.problem.path, message: loaded.problem.message }) }}
      </UiNotice>
      <!-- The form exists only with its values and its submit button, never empty while loading (wcag/h32). -->
      <form
        v-if="loaded"
        class="dns-check"
        novalidate
        @submit.prevent="save"
      >
        <UiSwitch
          v-model="form.enabled"
          :label="t('dnsCheck.switch')"
          :tip="t(form.enabled ? 'dnsCheck.turnOff' : 'dnsCheck.turnOn')"
          :hint="t('dnsCheck.switchHint')"
        />
        <UiSelectField
          v-model="form.minutes"
          :label="t('dnsCheck.interval')"
          :hint="t('dnsCheck.intervalHint')"
          :options="intervals"
          width="16rem"
        />
        <UiSelectField
          v-model="form.which"
          :label="t('dnsCheck.server')"
          :hint="t('dnsCheck.serverHint')"
          :options="choices"
        />
        <template v-if="form.which === 'own'">
          <UiTextField
            v-model="form.address"
            :label="t('dnsCheck.address')"
            :hint="t('dnsCheck.addressHint')"
            :error="addressError"
            placeholder="192.168.1.1"
            autocomplete="off"
            width="20rem"
          />
          <UiTextField
            v-model="form.name"
            :label="t('dnsCheck.name')"
            :hint="t('dnsCheck.nameHint')"
            :error="nameError"
            :placeholder="t('dnsCheck.ownName')"
            autocomplete="off"
            width="20rem"
          />
        </template>
        <UiNotice tone="info">
          {{ t('dnsCheck.privacy') }}
        </UiNotice>
        <UiNotice
          v-if="state.error"
          tone="error"
          role="alert"
        >
          {{ errorText(state.error, t, te, locale) }}
        </UiNotice>
        <UiNotice
          v-if="state.saved && !changed"
          tone="ok"
          role="status"
        >
          {{ t('dnsCheck.saved') }}
        </UiNotice>
        <div>
          <UiButton
            variant="primary"
            type="submit"
            :busy="state.busy"
            :disabled="!changed"
          >
            {{ t('dnsCheck.save') }}
          </UiButton>
        </div>
      </form>
      <template v-if="loaded?.enabled || running.length">
        <h3 class="dns-check-head">
          {{ t('dnsCheck.status.title') }}
        </h3>
        <p
          v-if="!running.length"
          class="dns-check-text quiet"
        >
          {{ t('dnsCheck.status.empty') }}
        </p>
        <div
          v-for="s in running"
          :key="s.name"
          class="dns-check"
        >
          <UiFacts :facts="facts(s)" />
          <UiNotice
            v-if="s.paused"
            tone="warn"
          >
            {{ t('dnsCheck.status.paused', { name: s.name }) }}
          </UiNotice>
        </div>
        <UiNotice
          v-if="now.error"
          tone="error"
          role="alert"
        >
          {{ errorText(now.error, t, te, locale) }}
        </UiNotice>
        <UiNotice
          v-if="now.started"
          tone="ok"
          role="status"
        >
          {{ t('dnsCheck.started') }}
        </UiNotice>
        <div>
          <UiButton
            :busy="now.busy"
            @click="checkNow"
          >
            {{ t('dnsCheck.now') }}
          </UiButton>
        </div>
      </template>
    </div>
  </UiBox>
</template>

<style scoped>
.dns-check {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  max-width: 48rem;
}

.dns-check-text {
  margin: 0;
}

.dns-check-head {
  margin: var(--space-2) 0 0;
  font-size: var(--text-md);
}
</style>
