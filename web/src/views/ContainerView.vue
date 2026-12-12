<script setup lang="ts">
// One container (prompt 6.18): everything Docker tells about it. Hidden values show ***
// with an eye beside them; a click reveals the value through a job on the host, without a
// further question, and the next click hides it again. Revealed values live only in the
// memory of this page: leaving it forgets them (M-DOCKER-03).
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { debounce, formatBytes } from '../agents'
import { ApiError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import ContainerHistory from '../components/ContainerHistory.vue'
import SecretValue from '../components/SecretValue.vue'
import TimeText from '../components/TimeText.vue'
import { on } from '../events'
import { errorText, formatNumber } from '../format'
import { getContainer, hiddenRefs, refKey, reveal, shortID, splitEnv, stateTone, zoneOf, type ContainerDetail, type Port, type ValueRef } from '../hosts'
import { useText } from '../i18n'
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
}
const later = debounce(() => void load())
let off: (() => void) | undefined
onMounted(() => {
  void load()
  off = on('host', (d) => {
    const n = (d as { name?: string } | null)?.name
    if (n === '' || n === host.value) {
      later()
    }
  })
})
onBeforeUnmount(() => {
  off?.()
  revealed.clear()
})
watch([host, key], () => {
  detail.value = null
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
</script>

<template>
  <section class="page">
    <p>
      <RouterLink :to="hostLink">
        {{ t('container.back', { host }) }}
      </RouterLink>
    </p>
    <h1>{{ c?.name ?? key }}</h1>
    <p
      v-if="error"
      class="error"
      role="alert"
    >
      {{ missing ? t('errors.container.not_found') : errorText(error, t, te, locale) }}
    </p>
    <template v-if="c && detail">
      <p
        v-if="c.truncated"
        class="banner warn"
      >
        <AppIcon name="warn" /> {{ t('container.truncated') }}
      </p>
      <dl class="facts">
        <dt>{{ t('containers.state') }}</dt>
        <dd>
          <span :class="`tag tag-${stateTone(c.state, c.health)}`">{{ stateText(c.state) }}</span>
          <span
            v-if="c.health"
            :class="`tag tag-${stateTone(c.state, c.health)}`"
          >{{ healthText(c.health) }}</span>
          <span
            v-if="c.oom_killed"
            class="tag tag-error"
          >{{ t('container.oomKilled') }}</span>
        </dd>
        <dt>{{ t('container.started') }}</dt>
        <dd><TimeText :iso="c.started_at" /></dd>
        <template v-if="c.state !== 'running'">
          <dt>{{ t('container.finished') }}</dt>
          <dd>
            <TimeText :iso="c.finished_at" />
            <span v-if="c.finished_at"> · {{ t('containers.exitCode', { code: c.exit_code ?? 0 }) }}</span>
          </dd>
        </template>
        <dt>{{ t('container.restarts') }}</dt>
        <dd>
          {{ formatNumber(c.restart_count ?? 0, locale) }}
          <span v-if="c.restart_policy"> · {{ t('container.policy', { policy: c.restart_policy }) }}</span>
          <span v-if="c.restart_max"> · {{ t('container.policyMax', { count: c.restart_max }) }}</span>
        </dd>
        <dt>{{ t('containers.image') }}</dt>
        <dd>
          <code>{{ c.image }}</code> <span class="muted">· {{ shortID(c.image_id) }}</span>
        </dd>
        <dt>{{ t('container.created') }}</dt>
        <dd><TimeText :iso="c.created" /></dd>
        <dt>{{ t('container.id') }}</dt>
        <dd><code>{{ c.id }}</code></dd>
        <template v-if="c.network_mode">
          <dt>{{ t('container.networkMode') }}</dt>
          <dd><code>{{ c.network_mode }}</code></dd>
        </template>
        <template v-if="c.user">
          <dt>{{ t('container.user') }}</dt>
          <dd><code>{{ c.user }}</code></dd>
        </template>
        <template v-if="c.working_dir">
          <dt>{{ t('container.workingDir') }}</dt>
          <dd><code>{{ c.working_dir }}</code></dd>
        </template>
        <template v-if="c.hostname">
          <dt>{{ t('container.hostname') }}</dt>
          <dd><code>{{ c.hostname }}</code></dd>
        </template>
        <dt>{{ t('host.collected') }}</dt>
        <dd><TimeText :iso="detail.collected" /></dd>
      </dl>

      <ContainerHistory
        :host="host"
        :container="c.name"
        :running="c.state === 'running'"
      />

      <section>
        <h2>{{ t('container.security') }}</h2>
        <dl class="facts">
          <dt>{{ t('container.privileged') }}</dt>
          <dd>
            <span :class="c.privileged ? 'tag tag-error' : ''">{{ c.privileged ? t('common.yes') : t('common.no') }}</span>
          </dd>
          <dt>{{ t('container.readOnly') }}</dt>
          <dd>{{ c.read_only ? t('common.yes') : t('common.no') }}</dd>
          <template v-if="c.cap_add?.length">
            <dt>{{ t('container.capAdd') }}</dt>
            <dd><code>{{ c.cap_add.join(', ') }}</code></dd>
          </template>
          <template v-if="c.cap_drop?.length">
            <dt>{{ t('container.capDrop') }}</dt>
            <dd><code>{{ c.cap_drop.join(', ') }}</code></dd>
          </template>
          <template v-if="c.devices?.length">
            <dt>{{ t('container.devices') }}</dt>
            <dd>
              <code
                v-for="d in c.devices"
                :key="d"
                class="item"
              >{{ d }}</code>
            </dd>
          </template>
          <template v-if="c.security_opt?.length">
            <dt>{{ t('container.securityOpt') }}</dt>
            <dd>
              <code
                v-for="o in c.security_opt"
                :key="o"
                class="item"
              >{{ o }}</code>
            </dd>
          </template>
          <template v-if="c.pid_mode">
            <dt>{{ t('container.pidMode') }}</dt>
            <dd><code>{{ c.pid_mode }}</code></dd>
          </template>
          <template v-if="c.ipc_mode">
            <dt>{{ t('container.ipcMode') }}</dt>
            <dd><code>{{ c.ipc_mode }}</code></dd>
          </template>
        </dl>
      </section>

      <section v-if="resources.length">
        <h2>{{ t('container.resources') }}</h2>
        <dl class="facts">
          <template
            v-for="r in resources"
            :key="r.label"
          >
            <dt>{{ r.label }}</dt>
            <dd>{{ r.value }}</dd>
          </template>
        </dl>
      </section>

      <section v-if="c.ports?.length">
        <h2>{{ t('containers.ports') }}</h2>
        <ul class="plain">
          <li
            v-for="(p, i) in c.ports"
            :key="i"
          >
            <code>{{ port(p) }}</code>
          </li>
        </ul>
      </section>

      <section v-if="c.networks?.length">
        <h2>{{ t('container.networks') }}</h2>
        <table class="table">
          <thead>
            <tr>
              <th scope="col">
                {{ t('networks.name') }}
              </th>
              <th scope="col">
                {{ t('container.addresses') }}
              </th>
              <th scope="col">
                {{ t('container.aliases') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="n in c.networks"
              :key="n.network_id"
            >
              <th
                scope="row"
                :data-label="t('networks.name')"
              >
                <code class="wrap">{{ n.network }}</code>
              </th>
              <td :data-label="t('container.addresses')">
                <code
                  v-for="a in [n.ipv4, n.ipv6].filter((x) => !!x)"
                  :key="a"
                  class="item"
                >{{ a }}</code>
                <span
                  v-if="n.gateway"
                  class="muted"
                > · {{ t('networks.gateway', { gateway: n.gateway }) }}</span>
                <span
                  v-if="n.mac"
                  class="muted"
                > · <code>{{ n.mac }}</code></span>
              </td>
              <td :data-label="t('container.aliases')">
                <code class="wrap">{{ [...(n.aliases ?? []), ...(n.dns_names ?? [])].filter((v, i, a) => a.indexOf(v) === i).join(', ') || '–' }}</code>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <section v-if="c.mounts?.length">
        <h2>{{ t('container.mounts') }}</h2>
        <table class="table">
          <thead>
            <tr>
              <th scope="col">
                {{ t('container.mountDestination') }}
              </th>
              <th scope="col">
                {{ t('container.mountSource') }}
              </th>
              <th scope="col">
                {{ t('container.mountMode') }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="m in c.mounts"
              :key="m.destination"
            >
              <th
                scope="row"
                :data-label="t('container.mountDestination')"
              >
                <code class="wrap">{{ m.destination }}</code>
              </th>
              <td :data-label="t('container.mountSource')">
                <span class="muted">{{ m.type }}</span>
                <code
                  v-if="m.name || m.source"
                  class="wrap"
                > {{ m.name || m.source }}</code>
              </td>
              <td :data-label="t('container.mountMode')">
                {{ m.rw ? t('container.rw') : t('container.ro') }}
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <section class="secrets">
        <div class="page-head">
          <h2>{{ t('container.config') }}</h2>
          <button
            v-if="hiddenCount > 0"
            type="button"
            class="secondary"
            :disabled="busy !== ''"
            @click="toggleAll"
          >
            <AppIcon :name="allShown ? 'eyeOff' : 'eye'" />
            {{ allShown ? t('secret.hideAll') : t('secret.revealAll', { count: hiddenCount }) }}
          </button>
        </div>
        <p class="hint">
          {{ t('secret.hint') }}
        </p>
        <p
          v-if="revealError"
          class="error"
          role="alert"
        >
          {{ revealError }}
        </p>

        <template
          v-for="a in args"
          :key="a.kind"
        >
          <h3>{{ t(`container.${a.kind}`) }}</h3>
          <ol class="args">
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
        </template>

        <template v-if="c.healthcheck">
          <h3>{{ t('container.healthcheck') }}</h3>
          <ol class="args">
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
          <p class="hint">
            {{ t('container.healthTiming', { interval: seconds(c.healthcheck.interval_ms), timeout: seconds(c.healthcheck.timeout_ms), retries: c.healthcheck.retries ?? 0 }) }}
          </p>
        </template>

        <template v-if="env.length">
          <h3>{{ t('container.env') }}</h3>
          <table class="table kv">
            <thead>
              <tr>
                <th scope="col">
                  {{ t('container.envName') }}
                </th>
                <th scope="col">
                  {{ t('container.value') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="[n, v] in env"
                :key="n"
              >
                <th
                  scope="row"
                  :data-label="t('container.envName')"
                >
                  <code class="wrap">{{ n }}</code>
                </th>
                <td :data-label="t('container.value')">
                  <SecretValue
                    :text="v"
                    :revealed="revealed.get(refKey({ kind: 'env', name: n }))"
                    :label="n"
                    :busy="busy !== ''"
                    @toggle="toggle({ kind: 'env', name: n })"
                  />
                </td>
              </tr>
            </tbody>
          </table>
        </template>

        <template v-if="labels.length">
          <h3>{{ t('container.labels') }}</h3>
          <table class="table kv">
            <thead>
              <tr>
                <th scope="col">
                  {{ t('container.labelKey') }}
                </th>
                <th scope="col">
                  {{ t('container.value') }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="[k, v] in labels"
                :key="k"
              >
                <th
                  scope="row"
                  :data-label="t('container.labelKey')"
                >
                  <code class="wrap">{{ k }}</code>
                </th>
                <td :data-label="t('container.value')">
                  <SecretValue
                    :text="v"
                    :revealed="revealed.get(refKey({ kind: 'label', name: k }))"
                    :label="k"
                    :busy="busy !== ''"
                    @toggle="toggle({ kind: 'label', name: k })"
                  />
                </td>
              </tr>
            </tbody>
          </table>
        </template>
      </section>

      <section v-if="c.log_driver">
        <h2>{{ t('container.logging') }}</h2>
        <dl class="facts">
          <dt>{{ t('container.logDriver') }}</dt>
          <dd><code>{{ c.log_driver }}</code></dd>
          <template
            v-for="[k, v] in Object.entries(c.log_options ?? {})"
            :key="k"
          >
            <dt><code>{{ k }}</code></dt>
            <dd><code>{{ v }}</code></dd>
          </template>
        </dl>
      </section>
    </template>
  </section>
</template>
