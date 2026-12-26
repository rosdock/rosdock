<script setup lang="ts">
// One container (prompt 6.18): everything Docker tells about it. Hidden values show ***
// with an eye beside them; a click reveals the value through a job on the host, without a
// further question, and the next click hides it again. Revealed values live only in the
// memory of this page: leaving it forgets them (M-DOCKER-03). Built from the components
// (D-106): its findings, the overview beside security, limits, ports and logging, then the
// history, the networks with the further names of extra_hosts (D-124), the mounts and the
// configuration with its hidden values over the full width.
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { debounce, formatBytes } from '../agents'
import { ApiError } from '../api'
import TaskCount from '../components/TaskCount.vue'
import ContainerHistory from '../components/ContainerHistory.vue'
import ContainerMetrics from '../components/ContainerMetrics.vue'
import ContainerRoutes from '../components/ContainerRoutes.vue'
import ContainerUpdate from '../components/ContainerUpdate.vue'
import FindingList from '../components/FindingList.vue'
import SecretValue from '../components/SecretValue.vue'
import TimeText from '../components/TimeText.vue'
import UiBadge, { type Tone } from '../components/ui/UiBadge.vue'
import UiBox from '../components/ui/UiBox.vue'
import UiButton from '../components/ui/UiButton.vue'
import UiFacts, { type Fact } from '../components/ui/UiFacts.vue'
import UiNotice from '../components/ui/UiNotice.vue'
import UiPageHeader from '../components/ui/UiPageHeader.vue'
import UiTable, { type Column } from '../components/ui/UiTable.vue'
import WatchResult from '../components/WatchResult.vue'
import { lastDeploy, type Job, type JobEvent } from '../deploy'
import { on } from '../events'
import { errorText, formatNumber, formatTime } from '../format'
import { containerOf, getHostFindings, type Finding } from '../findings'
import { extraHost, getContainer, healthcheckOff, hiddenRefs, liveHealth, refKey, reveal, shortID, splitEnv, stateTone, zoneOf, type ContainerDetail, type Port, type ValueRef } from '../hosts'
import { useText } from '../i18n'
import { getStacks, stackOf } from '../stacks'
import { provideHostZone } from '../timezone'

const { t, te, locale } = useText()
const route = useRoute()
const host = computed(() => String(route.params.host ?? ''))
const key = computed(() => String(route.params.container ?? ''))
const detail = ref<ContainerDetail | null>(null)
const error = ref<unknown>(null)
const missing = ref(false)
const c = computed(() => detail.value?.container)
provideHostZone(computed(() => zoneOf(detail.value)))

async function load() {
  try {
    detail.value = await getContainer(host.value, key.value)
    error.value = null
    missing.value = false
  } catch (e) {
    missing.value = e instanceof ApiError && e.status === 404
    error.value = e
  }
  void loadFindings()
  void loadWatch()
}

// The findings of the container and of the routes to it (D-122); without them the page works.
const findings = ref<Finding[]>([])
const hiddenFindings = ref<Finding[]>([])
async function loadFindings() {
  try {
    const p = await getHostFindings(host.value)
    const name = c.value?.name ?? key.value
    findings.value = p.findings.filter((f) => containerOf(f) === name)
    hiddenFindings.value = p.hidden.filter((f) => containerOf(f) === name)
  } catch {
    findings.value = []
    hiddenFindings.value = []
  }
}
// What watching saw after the last deploy of its stack (D-187); without it the page works.
const lastJob = ref<Job | null>(null)
/** The stack of the container, as the server joins them (by its folder); '' outside one. */
const stackName = ref('')
const service = computed(() => c.value?.labels?.['com.docker.compose.service'] ?? '')
/** Counts the reads, so that an answer for an earlier container lands nowhere. */
let watchReads = 0
async function loadWatch() {
  const mine = ++watchReads
  if (!c.value?.labels?.['com.docker.compose.project'] || !service.value) {
    lastJob.value = null
    return
  }
  try {
    const name = stackOf((await getStacks(host.value)).stacks, c.value.labels)
    const j = name ? await lastDeploy(host.value, name) : null
    if (mine === watchReads) {
      stackName.value = name
      lastJob.value = j
    }
  } catch {
    if (mine === watchReads) {
      lastJob.value = null
    }
  }
}
/** The result of the last deploy that watched this service. */
const watched = computed(() => {
  const w = lastJob.value?.data?.watch
  return w?.services?.some((s) => s.service === service.value) ? w : undefined
})
const jobPath = computed(() => (lastJob.value ? `/jobs/${encodeURIComponent(lastJob.value.id)}` : ''))
const laterWatch = debounce(() => void loadWatch())

const later = debounce(() => void load())
const offs: (() => void)[] = []
onMounted(() => {
  void load()
  const changed = (d: unknown) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  }
  // fresh: only the time of the data moved (D-172).
  offs.push(on('host', changed), on('fresh', changed), on('findings', changed), on('updates', later))
  offs.push(on('job', (d) => {
    const ev = d as JobEvent | null
    if (ev?.agent === host.value && ev.stack && ev.stack === stackName.value) {
      laterWatch()
    }
  }))
})
onBeforeUnmount(() => {
  offs.forEach((off) => off())
  revealed.clear()
})
watch([host, key], () => {
  detail.value = null
  lastJob.value = null
  stackName.value = ''
  // An answer still on its way for the container before lands nowhere.
  watchReads++
  void load()
})

// Revealed values by refKey; a new container under the same name starts hidden again.
const revealed = reactive(new Map<string, string>())
const busy = ref('')
const revealError = ref('')
watch(() => c.value?.id, () => revealed.clear())

const hiddenCount = computed(() => (c.value ? hiddenRefs(c.value).length : 0))
const allShown = computed(() => hiddenCount.value > 0 && revealed.size >= hiddenCount.value)

async function fetchValues(target: ValueRef | 'all', busyKey: string) {
  const id = c.value?.id
  if (!id) {
    return
  }
  busy.value = busyKey
  revealError.value = ''
  try {
    const r = await reveal(host.value, id, target)
    if (c.value?.id === id) {
      for (const v of r.values) {
        revealed.set(refKey(v), v.value)
      }
    }
  } catch (e) {
    revealError.value = errorText(e, t, te, locale.value)
  } finally {
    busy.value = ''
  }
}

function toggle(r: ValueRef) {
  const k = refKey(r)
  if (revealed.has(k)) {
    revealed.delete(k)
    return
  }
  void fetchValues(r, k)
}

function toggleAll() {
  if (allShown.value) {
    revealed.clear()
    return
  }
  void fetchValues('all', 'all')
}

const env = computed(() => (c.value?.env ?? []).map((e) => splitEnv(e)))
const labels = computed(() => Object.entries(c.value?.labels ?? {}).sort(([a], [b]) => a.localeCompare(b)))
const args = computed(() =>
  (['entrypoint', 'cmd'] as const)
    .map((kind) => ({ kind, list: c.value?.[kind] ?? [] }))
    .filter((a) => a.list.length > 0),
)

function port(p: Port): string {
  const inner = `${p.port}/${p.proto}`
  if (!p.host_port) {
    return t('container.portNotPublished', { port: inner })
  }
  const ip = p.host_ip && p.host_ip.includes(':') ? `[${p.host_ip}]` : (p.host_ip ?? '')
  return `${ip ? `${ip}:` : ''}${p.host_port} → ${inner}`
}

const seconds = (ms?: number) => (ms ? new Intl.NumberFormat(locale.value, { style: 'unit', unit: 'second', unitDisplay: 'short' }).format(ms / 1000) : '–')

const resources = computed(() => {
  const r = c.value?.resources
  if (!r) {
    return []
  }
  const out: { label: string; value: string }[] = []
  if (r.nano_cpus) out.push({ label: t('container.res.cpus'), value: formatNumber(r.nano_cpus / 1e9, locale.value) })
  if (r.cpu_shares) out.push({ label: t('container.res.shares'), value: formatNumber(r.cpu_shares, locale.value) })
  if (r.cpu_quota) out.push({ label: t('container.res.quota'), value: `${formatNumber(r.cpu_quota, locale.value)} / ${formatNumber(r.cpu_period ?? 100000, locale.value)} µs` })
  if (r.cpuset_cpus) out.push({ label: t('container.res.cpuset'), value: r.cpuset_cpus })
  if (r.memory_bytes) out.push({ label: t('container.res.memory'), value: formatBytes(r.memory_bytes, locale.value) })
  if (r.memory_reservation_bytes) out.push({ label: t('container.res.reservation'), value: formatBytes(r.memory_reservation_bytes, locale.value) })
  if (r.memory_swap_bytes) out.push({ label: t('container.res.swap'), value: r.memory_swap_bytes < 0 ? t('container.res.unlimited') : formatBytes(r.memory_swap_bytes, locale.value) })
  if (r.pids_limit) out.push({ label: t('container.res.pids'), value: r.pids_limit < 0 ? t('container.res.unlimited') : formatNumber(r.pids_limit, locale.value) })
  if (r.shm_size_bytes) out.push({ label: t('container.res.shm'), value: formatBytes(r.shm_size_bytes, locale.value) })
  return out
})
const stateText = (s: string) => (te(`containers.states.${s}`) ? t(`containers.states.${s}`) : s)
const healthText = (s: string) => (te(`containers.health.${s}`) ? t(`containers.health.${s}`) : s)
const hostLink = computed(() => `/hosts/${encodeURIComponent(host.value)}`)
const tones: Record<ReturnType<typeof stateTone>, Tone> = { ok: 'ok', warn: 'warn', error: 'error', muted: 'quiet' }
/** "running, healthy": the state and, if there is one, the health. */
const state = computed(() => {
  const health = c.value ? liveHealth(c.value.state, c.value.health) : ''
  return c.value ? [stateText(c.value.state), health ? healthText(health) : ''].filter(Boolean).join(', ') : ''
})
const yesNo = (v?: boolean) => (v ? t('common.yes') : t('common.no'))

const overview = computed<Fact[]>(() => {
  const x = c.value
  if (!x) {
    return []
  }
  return [
    { key: 'started', label: t('container.started') },
    ...(x.state !== 'running' ? [{ key: 'finished', label: t('container.finished') }] : []),
    {
      key: 'restarts',
      label: t('container.restarts'),
      value: [
        formatNumber(x.restart_count ?? 0, locale.value),
        x.restart_policy ? t('container.policy', { policy: x.restart_policy }) : '',
        x.restart_max ? t('container.policyMax', { count: x.restart_max }) : '',
      ]
        .filter(Boolean)
        .join(' · '),
    },
    { key: 'image', label: t('containers.image') },
    { key: 'created', label: t('container.created') },
    { key: 'id', label: t('container.id'), value: x.id, mono: true },
    { key: 'network', label: t('container.networkMode'), value: x.network_mode, mono: true },
    { key: 'user', label: t('container.user'), value: x.user, mono: true },
    { key: 'workdir', label: t('container.workingDir'), value: x.working_dir, mono: true },
    { key: 'hostname', label: t('container.hostname'), value: x.hostname, mono: true },
  ]
})
const security = computed<Fact[]>(() => {
  const x = c.value
  if (!x) {
    return []
  }
  return [
    { key: 'privileged', label: t('container.privileged') },
    { key: 'readOnly', label: t('container.readOnly'), value: yesNo(x.read_only) },
    { key: 'capAdd', label: t('container.capAdd'), value: x.cap_add?.join(', '), mono: true },
    { key: 'capDrop', label: t('container.capDrop'), value: x.cap_drop?.join(', '), mono: true },
    ...(x.devices?.length ? [{ key: 'devices', label: t('container.devices') }] : []),
    ...(x.security_opt?.length ? [{ key: 'securityOpt', label: t('container.securityOpt') }] : []),
    { key: 'pid', label: t('container.pidMode'), value: x.pid_mode, mono: true },
    { key: 'ipc', label: t('container.ipcMode'), value: x.ipc_mode, mono: true },
  ]
})
const limits = computed<Fact[]>(() => resources.value.map((r) => ({ key: r.label, label: r.label, value: r.value })))
const logging = computed<Fact[]>(() => [
  { key: 'driver', label: t('container.logDriver'), value: c.value?.log_driver, mono: true },
  ...Object.entries(c.value?.log_options ?? {}).map(([k, v]) => ({ key: `option-${k}`, label: k, value: v, mono: true })),
])

const networkColumns = computed<Column[]>(() => [
  { key: 'network', label: t('networks.name'), mono: true, wrap: true },
  { key: 'addresses', label: t('container.addresses') },
  { key: 'aliases', label: t('container.aliases'), mono: true, wrap: true },
])
const mountColumns = computed<Column[]>(() => [
  { key: 'destination', label: t('container.mountDestination'), mono: true, wrap: true },
  { key: 'source', label: t('container.mountSource'), wrap: true },
  { key: 'mode', label: t('container.mountMode') },
])
const kvColumns = (name: string) => [
  { key: 'name', label: name, mono: true, wrap: true },
  { key: 'value', label: t('container.value'), wrap: true },
]
const envRows = computed(() => env.value.map(([name, value]) => ({ name, value })))
const labelRows = computed(() => labels.value.map(([name, value]) => ({ name, value })))
const aliases = (n: { aliases?: string[]; dns_names?: string[] }) => [...new Set([...(n.aliases ?? []), ...(n.dns_names ?? [])])].join(', ') || '–'
/** The addresses of an endpoint, each marked when the Compose file fixes it (D-124). */
const addresses = (n: { ipv4?: string; ipv6?: string; fixed_ipv4?: string; fixed_ipv6?: string }) =>
  [
    { address: n.ipv4, fixed: !!n.ipv4 && n.ipv4 === n.fixed_ipv4 },
    { address: n.ipv6, fixed: !!n.ipv6 && n.ipv6 === n.fixed_ipv6 },
  ].filter((a): a is { address: string; fixed: boolean } => !!a.address)
const extraColumns = computed<Column[]>(() => [
  { key: 'name', label: t('container.extraName'), mono: true, wrap: true },
  { key: 'address', label: t('container.extraAddress'), mono: true },
])
const extraRows = computed(() => (c.value?.extra_hosts ?? []).map((e, i) => ({ i, ...extraHost(e) })))
</script>

<template>
  <section class="page container">
    <UiPageHeader
      :title="c?.name ?? key"
      variant="detail"
      icon="box"
      :path="[{ label: t('nav.hosts'), to: '/hosts' }, { label: host, to: hostLink }, { label: c?.name ?? key }]"
    >
      <template
        v-if="c"
        #status
      >
        <UiBadge
          :tone="tones[stateTone(c.state, c.health)]"
          :label="state"
        />
        <UiBadge
          v-if="c.oom_killed"
          tone="error"
          :label="t('container.oomKilled')"
        />
      </template>
      <template
        v-if="detail"
        #default
      >
        {{ t('host.collected') }}: <TimeText :iso="detail.collected" />
      </template>
      <template
        v-if="c"
        #actions
      >
        <TaskCount :target="{ host, container: c.name }" />
      </template>
    </UiPageHeader>

    <UiNotice
      v-if="error"
      tone="error"
      role="alert"
    >
      {{ missing ? t('errors.container.not_found') : errorText(error, t, te, locale) }}
    </UiNotice>

    <template v-if="c && detail">
      <UiNotice
        v-if="c.truncated"
        tone="warn"
      >
        {{ t('container.truncated') }}
      </UiNotice>

      <UiBox
        v-if="findings.length || hiddenFindings.length"
        flush
        :title="t('container.findings')"
      >
        <FindingList
          v-if="findings.length"
          :items="findings"
          :hidden="hiddenFindings"
          @changed="loadFindings"
        />
        <p
          v-if="hiddenFindings.length"
          class="container-hidden-findings"
        >
          <RouterLink :to="`${hostLink}/findings`">
            {{ t('container.hiddenFindings', { count: hiddenFindings.length }) }}
          </RouterLink>
        </p>
      </UiBox>

      <UiBox
        v-if="lastJob?.watching || watched"
        :title="t('container.watch.title')"
      >
        <p class="container-watch-intro">
          {{ lastJob?.watching ? t('container.watch.now') : t('container.watch.intro', { time: formatTime(lastJob!.created, locale) }) }}
          <RouterLink :to="jobPath">
            {{ t('container.watch.toJob') }}
          </RouterLink>
        </p>
        <WatchResult
          v-if="watched && !lastJob?.watching"
          :result="watched"
          :service="service"
        />
      </UiBox>

      <div class="container-columns">
        <UiBox
          class="container-main"
          :title="t('container.overview')"
        >
          <UiFacts :facts="overview">
            <template #started>
              <TimeText :iso="c.started_at" />
            </template>
            <template #finished>
              <TimeText :iso="c.finished_at" />
              <span
                v-if="c.finished_at"
                class="quiet"
              > · {{ t('containers.exitCode', { code: c.exit_code ?? 0 }) }}</span>
            </template>
            <template #image>
              <code>{{ c.image }}</code>
              <span class="quiet"> · {{ shortID(c.image_id) }}</span>
            </template>
            <template #created>
              <TimeText :iso="c.created" />
            </template>
          </UiFacts>
        </UiBox>

        <div class="container-side">
          <ContainerUpdate
            v-if="detail?.update"
            :status="detail.update"
          />
          <UiBox :title="t('container.security')">
            <UiFacts :facts="security">
              <template #privileged>
                <UiBadge
                  v-if="c.privileged"
                  tone="error"
                  variant="plain"
                  :label="t('common.yes')"
                />
                <template v-else>
                  {{ t('common.no') }}
                </template>
              </template>
              <template #devices>
                <span class="lines">
                  <code
                    v-for="d in c.devices"
                    :key="d"
                  >{{ d }}</code>
                </span>
              </template>
              <template #securityOpt>
                <span class="lines">
                  <code
                    v-for="o in c.security_opt"
                    :key="o"
                  >{{ o }}</code>
                </span>
              </template>
            </UiFacts>
          </UiBox>
          <UiBox
            v-if="limits.length"
            :title="t('container.resources')"
          >
            <UiFacts :facts="limits" />
          </UiBox>
          <UiBox
            v-if="c.ports?.length"
            :title="t('containers.ports')"
          >
            <ul class="container-list">
              <li
                v-for="(p, i) in c.ports"
                :key="i"
              >
                <code>{{ port(p) }}</code>
              </li>
            </ul>
          </UiBox>
          <UiBox
            v-if="c.log_driver"
            :title="t('container.logging')"
          >
            <UiFacts :facts="logging" />
          </UiBox>
        </div>
      </div>

      <ContainerRoutes
        :host="host"
        :container="c.name"
      />

      <ContainerMetrics
        :host="host"
        :container="c.name"
      />

      <ContainerHistory
        :host="host"
        :container="c.name"
        :running="c.state === 'running'"
      />

      <UiBox
        v-if="c.networks?.length"
        flush
        :title="t('container.networks')"
      >
        <UiTable
          :columns="networkColumns"
          :rows="c.networks"
          :row-key="(n) => n.network_id"
          :caption="t('container.networks')"
        >
          <template #cell-network="{ row }">
            {{ row.network }}
          </template>
          <template #cell-addresses="{ row }">
            <template v-if="!row.ipv4 && !row.ipv6 && !row.gateway && !row.mac">
              –
            </template>
            <span class="lines">
              <span
                v-for="a in addresses(row)"
                :key="a.address"
              >
                <code>{{ a.address }}</code>
                <span
                  v-if="a.fixed"
                  class="quiet"
                > · {{ t('container.fixed') }}</span>
              </span>
            </span>
            <span
              v-if="row.gateway"
              class="quiet"
            >{{ t('networks.gateway', { gateway: row.gateway }) }}</span>
            <span
              v-if="row.mac"
              class="quiet"
            > · <code>{{ row.mac }}</code></span>
          </template>
          <template #cell-aliases="{ row }">
            {{ aliases(row) }}
          </template>
        </UiTable>
      </UiBox>

      <UiBox
        v-if="extraRows.length"
        flush
        :title="t('container.extraHosts')"
      >
        <template #intro>
          {{ t('container.extraHostsHint') }}
        </template>
        <UiTable
          :columns="extraColumns"
          :rows="extraRows"
          :row-key="(r) => String(r.i)"
          :caption="t('container.extraHosts')"
        >
          <template #cell-address="{ row }">
            <template v-if="row.address === 'host-gateway'">
              <code>{{ row.address }}</code>
              <span class="quiet"> · {{ t('container.hostGateway') }}</span>
            </template>
            <code v-else>{{ row.address || '–' }}</code>
          </template>
        </UiTable>
      </UiBox>

      <UiBox
        v-if="c.mounts?.length"
        flush
        :title="t('container.mounts')"
      >
        <UiTable
          :columns="mountColumns"
          :rows="c.mounts"
          :row-key="(m) => m.destination"
          :caption="t('container.mounts')"
        >
          <template #cell-source="{ row }">
            <span class="quiet">{{ row.type }}</span>
            <code v-if="row.name || row.source"> {{ row.name || row.source }}</code>
          </template>
          <template #cell-mode="{ row }">
            {{ row.rw ? t('container.rw') : t('container.ro') }}
          </template>
        </UiTable>
      </UiBox>

      <UiBox
        class="container-config"
        :title="t('container.config')"
      >
        <template
          v-if="hiddenCount > 0"
          #actions
        >
          <UiButton
            size="sm"
            :icon="allShown ? 'eyeOff' : 'eye'"
            :busy="busy === 'all'"
            :disabled="busy !== ''"
            @click="toggleAll"
          >
            {{ allShown ? t('secret.hideAll') : t('secret.revealAll', { count: hiddenCount }) }}
          </UiButton>
        </template>
        <template #intro>
          {{ t('secret.hint') }}
        </template>
        <UiNotice
          v-if="revealError"
          tone="error"
          role="alert"
        >
          {{ revealError }}
        </UiNotice>

        <div
          v-for="a in args"
          :key="a.kind"
        >
          <h3>{{ t(`container.${a.kind}`) }}</h3>
          <ol class="container-args">
            <li
              v-for="(arg, i) in a.list"
              :key="i"
            >
              <SecretValue
                :text="arg"
                :revealed="revealed.get(refKey({ kind: a.kind, index: i }))"
                :label="t('container.argument', { kind: t(`container.${a.kind}`), n: i + 1 })"
                :busy="busy !== ''"
                @toggle="toggle({ kind: a.kind, index: i })"
              />
            </li>
          </ol>
        </div>

        <div v-if="c.healthcheck && healthcheckOff(c.healthcheck)">
          <h3>{{ t('container.healthcheck') }}</h3>
          <p class="container-note">
            {{ t('container.healthcheckOff') }}
          </p>
        </div>
        <div v-else-if="c.healthcheck">
          <h3>{{ t('container.healthcheck') }}</h3>
          <ol class="container-args">
            <li
              v-for="(arg, i) in c.healthcheck.test"
              :key="i"
            >
              <SecretValue
                :text="arg"
                :revealed="revealed.get(refKey({ kind: 'healthcheck', index: i }))"
                :label="t('container.argument', { kind: t('container.healthcheck'), n: i + 1 })"
                :busy="busy !== ''"
                @toggle="toggle({ kind: 'healthcheck', index: i })"
              />
            </li>
          </ol>
          <p class="container-note">
            {{ t('container.healthTiming', { interval: seconds(c.healthcheck.interval_ms), timeout: seconds(c.healthcheck.timeout_ms), retries: c.healthcheck.retries ?? 0 }) }}
          </p>
        </div>

        <div v-if="envRows.length">
          <h3>{{ t('container.env') }}</h3>
          <UiTable
            :columns="kvColumns(t('container.envName'))"
            :rows="envRows"
            :row-key="(r) => r.name"
            :caption="t('container.env')"
          >
            <template #cell-value="{ row }">
              <SecretValue
                :text="row.value"
                :revealed="revealed.get(refKey({ kind: 'env', name: row.name }))"
                :label="row.name"
                :busy="busy !== ''"
                @toggle="toggle({ kind: 'env', name: row.name })"
              />
            </template>
          </UiTable>
        </div>

        <div v-if="labelRows.length">
          <h3>{{ t('container.labels') }}</h3>
          <UiTable
            :columns="kvColumns(t('container.labelKey'))"
            :rows="labelRows"
            :row-key="(r) => r.name"
            :caption="t('container.labels')"
          >
            <template #cell-value="{ row }">
              <SecretValue
                :text="row.value"
                :revealed="revealed.get(refKey({ kind: 'label', name: row.name }))"
                :label="row.name"
                :busy="busy !== ''"
                @toggle="toggle({ kind: 'label', name: row.name })"
              />
            </template>
          </UiTable>
        </div>
      </UiBox>
    </template>
  </section>
</template>

<style scoped>
.container {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.container-hidden-findings {
  margin: 0;
  padding: var(--space-3) var(--space-4);
  font-size: var(--text-sm);
}

.container-columns {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--space-4);
}

.container-main {
  flex: 2 1 34rem;
}

/* Beside the overview one box below the other; alone, side by side. */
.container-side {
  display: grid;
  flex: 1 1 20rem;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr));
  gap: var(--space-4);
  min-width: 0;
}

.container-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.container-config h3 {
  margin-bottom: var(--space-2);
}

.container-args {
  margin: 0;
  padding-inline-start: var(--space-6);
}

.container-args li + li {
  margin-top: var(--space-1);
}

.container-note {
  margin-top: var(--space-2);
  color: var(--color-text-muted);
  font-size: var(--text-sm);
}

.container-watch-intro {
  margin: 0 0 var(--space-3);
}
</style>
