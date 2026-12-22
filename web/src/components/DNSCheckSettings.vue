<script setup lang="ts">
// The DNS check for all hosts (D-162): on or off, how often, which DNS servers (up to five, by
// UDP and TCP, over TLS or HTTPS), each with a target and a switch of findings, and what the last
// questions brought. Off from the start, as the names go to the DNS servers. Every save is a
// commit of /_rosdock.yml and an entry in the log; "Check now" and "Test" are neither. The agents
// can look the names up too, at the DNS server of their own system (D-171): off from the start,
// and their answers only show unless their switch of findings is on.
import { computed, onMounted, reactive, ref } from 'vue'
import {
  checkDNSNow,
  codeText,
  DNS_SYSTEM,
  getDNSCheck,
  INTERVALS,
  kindOf,
  MAX_SERVERS,
  putDNSCheck,
  testDNS,
  toneOf,
  validServerAddress,
  validTarget,
  type DNSCheckPage,
  type DNSKind,
  type DNSServer,
  type DNSServerStatus,
  type DNSTestResult,
  type DNSViewStatus,
} from '../dnscheck'
import { errorText, formatAgo, formatNumber } from '../format'
import { useText } from '../i18n'
import UiBadge from './ui/UiBadge.vue'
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

/** One DNS server as the form holds it: the address without tls://, the URL of DoH whole. */
interface Row {
  key: number
  kind: DNSKind
  address: string
  name: string
  target: string
  findings: boolean
  test: { busy: boolean; error: unknown; missing: boolean; result: DNSTestResult | null }
}

const loaded = ref<DNSCheckPage | null>(null)
const form = reactive<{ enabled: boolean; minutes: string; servers: Row[]; agents: boolean; agentFindings: boolean }>({
  enabled: false,
  minutes: '60',
  servers: [],
  agents: false,
  agentFindings: false,
})
const state = reactive<{ busy: boolean; error: unknown; saved: boolean }>({ busy: false, error: null, saved: false })
const now = reactive<{ busy: boolean; error: unknown; started: boolean }>({ busy: false, error: null, started: false })
const tried = ref(false)
const testName = ref('')
let nextKey = 0

const rowOf = (s: DNSServer): Row => {
  const kind = kindOf(s.address)
  const address = kind === 'system' ? '' : kind === 'tls' ? s.address.slice('tls://'.length) : s.address
  return { key: nextKey++, kind, address, name: s.name, target: s.target, findings: s.findings, test: { busy: false, error: null, missing: false, result: null } }
}

function fill(p: DNSCheckPage) {
  const list = p.servers.length ? p.servers : [{ name: 'System', address: DNS_SYSTEM, target: '', findings: true }]
  Object.assign(form, {
    enabled: p.enabled,
    minutes: String(p.interval_minutes),
    servers: list.map(rowOf),
    agents: !!p.agents,
    agentFindings: !!p.agent_findings,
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

/** addressOf is the address as the server takes it. */
function addressOf(r: Row): string {
  const a = r.address.trim()
  switch (r.kind) {
    case 'system':
      return DNS_SYSTEM
    case 'tls':
      return 'tls://' + a.replace(/^tls:\/\//, '')
    case 'https':
      return a.startsWith('https://') ? a : 'https://' + a
    default:
      return a
  }
}
/** nameOf is the name given, else System or the host of the address, at most 40 characters. */
function nameOf(r: Row): string {
  const n = r.name.trim()
  if (n) {
    return n
  }
  if (r.kind === 'system') {
    return 'System'
  }
  const host = r.address.trim().replace(/^(tls|https):\/\//, '').replace(/\/.*$/, '')
  return [...(host || t('dnsCheck.ownName'))].slice(0, 40).join('')
}
const servers = computed<DNSServer[]>(() =>
  form.servers.map((r) => ({ name: nameOf(r), address: addressOf(r), target: r.target.trim(), findings: r.findings })),
)

const changed = computed(() => {
  const p = loaded.value
  if (!p) {
    return false
  }
  const before = p.servers.length ? p.servers : [{ name: 'System', address: DNS_SYSTEM, target: '', findings: true }]
  return (
    p.enabled !== form.enabled ||
    String(p.interval_minutes) !== form.minutes ||
    JSON.stringify(before) !== JSON.stringify(servers.value) ||
    !!p.agents !== form.agents ||
    !!p.agent_findings !== form.agentFindings
  )
})

function addressError(r: Row): string | undefined {
  if (!tried.value || r.kind === 'system' || validServerAddress(addressOf(r))) {
    return undefined
  }
  return t(r.kind === 'tls' ? 'dnsCheck.tlsInvalid' : r.kind === 'https' ? 'dnsCheck.urlInvalid' : 'dnsCheck.addressInvalid')
}
function nameError(r: Row, i: number): string | undefined {
  if (!tried.value) {
    return undefined
  }
  const n = nameOf(r)
  if ([...n].length > 40) {
    return t('dnsCheck.nameTooLong')
  }
  return servers.value.some((s, j) => j < i && s.name.toLowerCase() === n.toLowerCase()) ? t('dnsCheck.nameTwice') : undefined
}
const targetError = (r: Row) => (tried.value && !validTarget(r.target) ? t('dnsCheck.targetInvalid') : undefined)
const invalid = () => form.servers.some((r, i) => addressError(r) || nameError(r, i) || targetError(r))

const intervals = computed<Option[]>(() =>
  INTERVALS.map((m) => ({ value: String(m), label: m < 60 ? t('dnsCheck.minutes', { count: m }) : t('dnsCheck.hours', { count: m / 60 }) })),
)
const kinds = computed<Option[]>(() => [
  { value: 'system', label: loaded.value?.system ? t('dnsCheck.system', { address: loaded.value.system }) : t('dnsCheck.systemNone') },
  { value: 'dns', label: t('dnsCheck.kind.dns') },
  { value: 'tls', label: t('dnsCheck.kind.tls') },
  { value: 'https', label: t('dnsCheck.kind.https') },
])
const fieldOf = (k: DNSKind) =>
  k === 'tls'
    ? { label: t('dnsCheck.tlsAddress'), hint: t('dnsCheck.tlsHint'), placeholder: 'dns.example.org' }
    : k === 'https'
      ? { label: t('dnsCheck.url'), hint: t('dnsCheck.urlHint'), placeholder: 'https://dns.example.org/dns-query' }
      : { label: t('dnsCheck.address'), hint: t('dnsCheck.addressHint'), placeholder: '192.168.1.1' }

function add() {
  form.servers.push({ key: nextKey++, kind: 'dns', address: '', name: '', target: '', findings: false, test: { busy: false, error: null, missing: false, result: null } })
}
function remove(i: number) {
  form.servers.splice(i, 1)
}

async function save() {
  tried.value = true
  if (invalid()) {
    return
  }
  Object.assign(state, { busy: true, error: null, saved: false })
  try {
    await putDNSCheck({
      enabled: form.enabled,
      interval_minutes: Number(form.minutes),
      servers: servers.value,
      agents: form.agents,
      agent_findings: form.agentFindings,
    })
    await load()
    state.saved = true
    tried.value = false
  } catch (e) {
    state.error = e
  } finally {
    state.busy = false
  }
}

async function test(r: Row) {
  r.test.result = null
  r.test.error = null
  r.test.missing = !testName.value.trim()
  if (r.test.missing) {
    return
  }
  tried.value = true
  if (addressError(r) || targetError(r)) {
    return
  }
  r.test.busy = true
  try {
    r.test.result = await testDNS(addressOf(r), testName.value.trim(), r.target.trim())
  } catch (e) {
    r.test.error = e
  } finally {
    r.test.busy = false
  }
}
function testText(res: DNSTestResult): string {
  const s = t(`dnsCheck.state.${res.state}`)
  return res.code ? `${s}: ${codeText(res, t, te)}` : s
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
    { key: 'failed', label: t('dnsCheck.status.failed'), value: s.failed ? t('dnsCheck.status.failedText', { count: s.failed, code: s.code ? codeText(s, t, te) : '' }) : t('dnsCheck.status.none') },
    { key: 'last', label: t('dnsCheck.status.last'), value: s.last ? formatAgo(s.last, Date.now(), locale.value) : t('dnsCheck.status.never') },
  ]
}
const running = computed(() => (loaded.value?.status ?? []).filter((s) => s.names > 0))

/** viewFacts: what the agent of a host asked the last time, like a DNS server above. */
function viewFacts(v: DNSViewStatus): Fact[] {
  return [
    { key: 'address', label: t('dnsCheck.status.address'), value: v.address || t('dnsCheck.agents.noAddress'), mono: !!v.address },
    { key: 'names', label: t('dnsCheck.status.names'), value: formatNumber(v.names, locale.value) },
    { key: 'failed', label: t('dnsCheck.status.failed'), value: v.failed ? t('dnsCheck.agents.failedNames', { count: v.failed }) : t('dnsCheck.status.none') },
    { key: 'last', label: t('dnsCheck.status.last'), value: v.last ? formatAgo(v.last, Date.now(), locale.value) : t('dnsCheck.status.never') },
  ]
}
const views = computed(() => loaded.value?.views ?? [])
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
        <UiTextField
          v-model="testName"
          :label="t('dnsCheck.testName')"
          :hint="t('dnsCheck.testNameHint')"
          placeholder="app.example.org"
          autocomplete="off"
          width="20rem"
        />
        <fieldset
          v-for="(r, i) in form.servers"
          :key="r.key"
          class="dns-server"
        >
          <legend class="dns-server-title">
            {{ t('dnsCheck.serverN', { n: i + 1, name: nameOf(r) }) }}
          </legend>
          <UiSelectField
            v-model="r.kind"
            :label="t('dnsCheck.server')"
            :hint="i === 0 ? t('dnsCheck.serverHint') : undefined"
            :options="kinds"
          />
          <UiTextField
            v-if="r.kind !== 'system'"
            v-model="r.address"
            :label="fieldOf(r.kind).label"
            :hint="fieldOf(r.kind).hint"
            :error="addressError(r)"
            :placeholder="fieldOf(r.kind).placeholder"
            autocomplete="off"
            width="24rem"
          />
          <UiTextField
            v-model="r.name"
            :label="t('dnsCheck.name')"
            :hint="t('dnsCheck.nameHint')"
            :error="nameError(r, i)"
            :placeholder="nameOf({ ...r, name: '' })"
            autocomplete="off"
            width="20rem"
          />
          <UiTextField
            v-model="r.target"
            :label="t('dnsCheck.target')"
            :hint="t('dnsCheck.targetHint')"
            :error="targetError(r)"
            autocomplete="off"
            width="20rem"
          />
          <UiSwitch
            v-model="r.findings"
            :label="t('dnsCheck.findings')"
            :tip="t(r.findings ? 'dnsCheck.findingsOff' : 'dnsCheck.findingsOn')"
            :hint="t('dnsCheck.findingsHint')"
          />
          <p
            v-if="r.test.result"
            class="dns-server-test"
            role="status"
          >
            <UiBadge
              variant="plain"
              :tone="toneOf({ container: '', name: '', server: '', ...r.test.result })"
              :label="testText(r.test.result)"
            />
            <code
              v-for="(a, n) in r.test.result.answers ?? []"
              :key="n"
            >{{ a }}</code>
          </p>
          <UiNotice
            v-if="r.test.missing"
            tone="warn"
            role="alert"
          >
            {{ t('dnsCheck.testNameMissing') }}
          </UiNotice>
          <UiNotice
            v-if="r.test.error"
            tone="error"
            role="alert"
          >
            {{ errorText(r.test.error, t, te, locale) }}
          </UiNotice>
          <div class="dns-server-actions">
            <UiButton
              size="sm"
              :busy="r.test.busy"
              @click="test(r)"
            >
              {{ t('dnsCheck.test') }}
            </UiButton>
            <UiButton
              v-if="form.servers.length > 1"
              size="sm"
              variant="quiet"
              @click="remove(i)"
            >
              {{ t('dnsCheck.remove') }}
            </UiButton>
          </div>
        </fieldset>
        <div v-if="form.servers.length < MAX_SERVERS">
          <UiButton
            size="sm"
            @click="add"
          >
            {{ t('dnsCheck.add') }}
          </UiButton>
        </div>
        <fieldset class="dns-agents">
          <legend class="dns-server-title">
            {{ t('dnsCheck.agents.title') }}
          </legend>
          <UiSwitch
            v-model="form.agents"
            :label="t('dnsCheck.agents.switch')"
            :tip="t(form.agents ? 'dnsCheck.agents.turnOff' : 'dnsCheck.agents.turnOn')"
            :hint="t('dnsCheck.agents.switchHint')"
          />
          <UiSwitch
            v-if="form.agents"
            v-model="form.agentFindings"
            :label="t('dnsCheck.agents.findings')"
            :tip="t(form.agentFindings ? 'dnsCheck.agents.findingsOff' : 'dnsCheck.agents.findingsOn')"
            :hint="t('dnsCheck.agents.findingsHint')"
          />
          <p
            v-if="form.agents && !loaded.remote"
            class="dns-check-text quiet"
          >
            {{ t('dnsCheck.agents.none') }}
          </p>
        </fieldset>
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
      <template v-if="loaded?.enabled || running.length || views.length">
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
          <h4 class="dns-server-title">
            {{ s.name }}
          </h4>
          <UiFacts :facts="facts(s)" />
          <UiNotice
            v-if="s.paused"
            tone="warn"
          >
            {{ t('dnsCheck.status.paused', { name: s.name }) }}
          </UiNotice>
        </div>
        <div
          v-for="v in views"
          :key="v.agent"
          class="dns-check"
        >
          <h4 class="dns-server-title">
            {{ t('dnsCheck.result.view', { host: v.agent }) }}
          </h4>
          <UiFacts :facts="viewFacts(v)" />
          <UiNotice
            v-if="v.code"
            tone="warn"
          >
            {{ v.code === 'dns.agent_old' ? t('dnsCheck.agents.old', { host: v.agent }) : t('dnsCheck.agents.failed', { reason: codeText(v, t, te) }) }}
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

.dns-server,
.dns-agents {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  margin: 0;
  padding: var(--space-3) var(--space-4) var(--space-4);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-md);
}

.dns-server-title {
  margin: 0;
  padding: 0 var(--space-1);
  font-size: var(--text-sm);
  font-weight: var(--weight-semibold);
}

.dns-server-test {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  align-items: baseline;
  margin: 0;
}

.dns-server-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
</style>
