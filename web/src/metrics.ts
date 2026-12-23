// The metrics on the pages (prompt 6.22, D-174, step 5): the answers of the read API and how
// they become the series of the charts. The page never asks the agent: all values come from
// the server, so the charts work with a bad connection too.
import { computed, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { get } from './api'
import { bounds, HOUR, MAX_RANGE, type ChartLimit, type ChartSeries, type StateCounts, type StatePoint, type TimeRange } from './charts'

/** A value over the steps of an answer: the mean and the highest value of each step. */
export interface Pair {
  avg: number[]
  max: number[]
}

/** The range of an answer, fitted to what the server keeps and to now. */
export interface MetricsRange {
  from: number
  to: number
  /** The oldest time the server keeps. */
  oldest: number
  now: number
}

export interface HostSeries {
  step: number
  t: number[]
  cpus: number[]
  memory_bytes: number[]
  containers_cpu_milli: Pair
  containers_memory_bytes: Pair
  net_rx_bytes: Pair
  net_tx_bytes: Pair
  disk_read_bytes: Pair
  disk_write_bytes: Pair
  docker_images: (number | null)[]
  docker_containers: (number | null)[]
  docker_volumes: (number | null)[]
  docker_build_cache: (number | null)[]
  agent_cpu_milli: Pair
  agent_memory_bytes: Pair
  round_millis: Pair
  buffer_bytes: number[]
}

export interface StateRun {
  t: number
  minutes: number
  counts: StateCounts | null
}

export interface HostMetrics extends MetricsRange {
  host: HostSeries
  /** Null for a range longer than a month: the states come per minute. */
  states: StateRun[] | null
}

export interface ContainerSeries {
  step: number
  t: number[]
  cpu_milli: Pair
  memory_bytes: Pair
  memory_limit: number[]
  net_rx_bytes: Pair
  net_tx_bytes: Pair
  read_bytes: Pair
  write_bytes: Pair
  pids: number[]
}

export interface ContainerMetrics extends MetricsRange {
  name: string
  container: ContainerSeries
}

const enc = encodeURIComponent

export const getHostMetrics = (host: string, from: number, to: number) =>
  get<HostMetrics>(`/api/hosts/${enc(host)}/metrics?from=${Math.floor(from)}&to=${Math.ceil(to)}`)

export const getContainerMetrics = (host: string, container: string, from: number, to: number) =>
  get<ContainerMetrics>(`/api/hosts/${enc(host)}/containers/${enc(container)}/metrics?from=${Math.floor(from)}&to=${Math.ceil(to)}`)

/** The most points of states a page makes: the minutes of a month (31 days), the longest range with states. */
const MAX_STATE_POINTS = 31 * 24 * 60

/**
 * statePoints makes one point per minute from the runs of the server, a minute without counts
 * a point without them, so that the chart counts the minutes not measured (D-174).
 */
export function statePoints(runs: StateRun[]): StatePoint[] {
  const out: StatePoint[] = []
  for (const r of runs) {
    const n = Math.min(Math.max(0, Math.floor(r.minutes)), MAX_STATE_POINTS - out.length)
    for (let i = 0; i < n; i++) {
      out.push({ time: r.t + i * 60, counts: r.counts })
    }
  }
  return out
}

/** The last value of a list that is above 0, or 0. */
export function lastAbove0(values: readonly number[]): number {
  for (let i = values.length - 1; i >= 0; i--) {
    const v = values[i]
    if (typeof v === 'number' && v > 0) {
      return v
    }
  }
  return 0
}

const scale = (values: readonly (number | null)[], f: (v: number, i: number) => number | null) =>
  values.map((v, i) => (v === null || !Number.isFinite(v) ? null : f(v, i)))

/** One chart of a page: what it shows, in which unit, with which lines. */
export interface Chart {
  key: string
  title: string
  unit: 'percent' | 'bytes' | 'bytesPerSecond' | 'cpus' | 'count' | 'seconds'
  series: ChartSeries[]
  limits: ChartLimit[]
}

type Translate = (key: string, params?: Record<string, unknown>) => string

/**
 * cpuPercent is the CPU of the containers as a share of all CPUs of the host, a gap where the
 * number of CPUs is not known: no estimated numbers (6.22).
 */
function cpuPercent(milli: readonly number[], cpus: readonly number[]): (number | null)[] {
  return scale(milli, (v, i) => {
    const n = cpus[i] ?? 0
    return n > 0 ? (v / (n * 1000)) * 100 : null
  })
}

/** hostCharts are the charts of a host: what its containers use, and the space Docker takes. */
export function hostCharts(h: HostSeries, t: Translate): Chart[] {
  const memory = lastAbove0(h.memory_bytes)
  const docker = [
    { key: 'images', values: h.docker_images },
    { key: 'containers', values: h.docker_containers },
    { key: 'volumes', values: h.docker_volumes },
    { key: 'buildCache', values: h.docker_build_cache },
  ]
  return [
    {
      key: 'cpu',
      title: t('metrics.host.cpu'),
      unit: 'percent',
      series: [{ key: 'cpu', label: t('metrics.host.cpu'), values: cpuPercent(h.containers_cpu_milli.avg, h.cpus), max: cpuPercent(h.containers_cpu_milli.max, h.cpus) }],
      limits: [],
    },
    {
      key: 'memory',
      title: t('metrics.host.memory'),
      unit: 'bytes',
      series: [{ key: 'memory', label: t('metrics.host.memory'), values: h.containers_memory_bytes.avg, max: h.containers_memory_bytes.max }],
      limits: memory > 0 ? [{ key: 'total', label: t('metrics.host.memoryTotal'), value: memory }] : [],
    },
    {
      key: 'disk',
      title: t('metrics.host.disk'),
      unit: 'bytesPerSecond',
      series: [
        { key: 'read', label: t('metrics.read'), values: h.disk_read_bytes.avg },
        { key: 'write', label: t('metrics.written'), values: h.disk_write_bytes.avg },
      ],
      limits: [],
    },
    {
      key: 'net',
      title: t('metrics.host.net'),
      unit: 'bytesPerSecond',
      series: [
        { key: 'rx', label: t('metrics.received'), values: h.net_rx_bytes.avg },
        { key: 'tx', label: t('metrics.sent'), values: h.net_tx_bytes.avg },
      ],
      limits: [],
    },
    {
      key: 'docker',
      title: t('metrics.host.docker'),
      unit: 'bytes',
      series: docker.map((d) => ({ key: d.key, label: t(`metrics.docker.${d.key}`), values: d.values })),
      limits: [],
    },
  ]
}

/** agentCharts are the values of the agent's own process (or of the server, for its own host). */
export function agentCharts(h: HostSeries, t: Translate): Chart[] {
  const seconds = (p: Pair) => ({ values: p.avg.map((v) => v / 1000), max: p.max.map((v) => v / 1000) })
  return [
    { key: 'agentCpu', title: t('metrics.agent.cpu'), unit: 'cpus', series: [{ key: 'cpu', label: t('metrics.agent.cpu'), ...seconds(h.agent_cpu_milli) }], limits: [] },
    {
      key: 'agentMemory',
      title: t('metrics.agent.memory'),
      unit: 'bytes',
      series: [{ key: 'memory', label: t('metrics.agent.memory'), values: h.agent_memory_bytes.avg, max: h.agent_memory_bytes.max }],
      limits: [],
    },
    { key: 'round', title: t('metrics.agent.round'), unit: 'seconds', series: [{ key: 'round', label: t('metrics.agent.round'), ...seconds(h.round_millis) }], limits: [] },
    { key: 'buffer', title: t('metrics.agent.buffer'), unit: 'bytes', series: [{ key: 'buffer', label: t('metrics.agent.buffer'), values: h.buffer_bytes }], limits: [] },
  ]
}

/** containerCharts are the charts of one container, 5-minute means with their peaks (6.22). */
export function containerCharts(c: ContainerSeries, t: Translate): Chart[] {
  const limit = lastAbove0(c.memory_limit)
  return [
    {
      key: 'cpu',
      title: t('metrics.container.cpu'),
      unit: 'cpus',
      series: [{ key: 'cpu', label: t('metrics.container.cpu'), values: c.cpu_milli.avg.map((v) => v / 1000), max: c.cpu_milli.max.map((v) => v / 1000) }],
      limits: [],
    },
    {
      key: 'memory',
      title: t('metrics.container.memory'),
      unit: 'bytes',
      series: [{ key: 'memory', label: t('metrics.container.memory'), values: c.memory_bytes.avg, max: c.memory_bytes.max }],
      limits: limit > 0 ? [{ key: 'limit', label: t('metrics.container.limit'), value: limit }] : [],
    },
    {
      key: 'disk',
      title: t('metrics.container.disk'),
      unit: 'bytesPerSecond',
      series: [
        { key: 'read', label: t('metrics.read'), values: c.read_bytes.avg },
        { key: 'write', label: t('metrics.written'), values: c.write_bytes.avg },
      ],
      limits: [],
    },
    {
      key: 'net',
      title: t('metrics.container.net'),
      unit: 'bytesPerSecond',
      series: [
        { key: 'rx', label: t('metrics.received'), values: c.net_rx_bytes.avg },
        { key: 'tx', label: t('metrics.sent'), values: c.net_tx_bytes.avg },
      ],
      limits: [],
    },
    { key: 'pids', title: t('metrics.container.pids'), unit: 'count', series: [{ key: 'pids', label: t('metrics.container.pids'), values: c.pids }], limits: [] },
  ]
}

/** The time between two loads while the range follows now. */
export const REFRESH_MS = 60_000

/** The longest range the server answers (api.MaxSpan): a longer one it cuts at its old end. */
export const MAX_SPAN = MAX_RANGE

/** What the server keeps when it has not said yet: 7 days, its standard. */
const DEFAULT_KEEP = 7 * 24 * HOUR

/**
 * useMetrics loads the values for a range and loads again when the range or `key` changes, and
 * every minute while the range follows now and the page is in view. An answer for a range or
 * key that is no longer chosen is dropped.
 */
export function useMetrics<T extends MetricsRange>(key: Ref<string>, load: (from: number, to: number) => Promise<T>) {
  const range = ref<TimeRange>({ span: 24 * HOUR })
  const data = ref<T | null>(null) as Ref<T | null>
  const error = ref<unknown>(null)
  const busy = ref(false)
  /** Whether the server cut the range chosen to MAX_SPAN. */
  const cut = ref(false)
  let asked = 0
  const clock = () => Math.floor(Date.now() / 1000)

  async function fetch() {
    const id = ++asked
    const { from, to } = bounds(range.value, clock())
    busy.value = true
    try {
      const d = await load(from, to)
      if (id === asked) {
        data.value = d
        cut.value = from < d.from && d.to - d.from >= MAX_SPAN
        error.value = null
      }
    } catch (e) {
      if (id === asked) {
        error.value = e
      }
    } finally {
      if (id === asked) {
        busy.value = false
      }
    }
  }

  const oldest = computed(() => data.value?.oldest ?? clock() - DEFAULT_KEEP)
  /** The range drawn: what the server answered, else the range chosen. */
  const span = computed(() => (data.value ? { from: data.value.from, to: data.value.to } : bounds(range.value, clock())))

  watch(range, () => void fetch(), { deep: true })
  watch(key, () => {
    data.value = null
    cut.value = false
    void fetch()
  })
  let timer: ReturnType<typeof setInterval> | undefined
  onMounted(() => {
    void fetch()
    timer = setInterval(() => {
      if (range.value.to === undefined && document.visibilityState !== 'hidden') {
        void fetch()
      }
    }, REFRESH_MS)
  })
  onBeforeUnmount(() => {
    clearInterval(timer)
    asked++ // an answer still on its way is dropped
  })
  return { range, data, error, busy, cut, oldest, span, reload: fetch }
}

