import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { agentCharts, containerCharts, hostCharts, lastAbove0, MAX_SPAN, REFRESH_MS, statePoints, useMetrics, type ContainerSeries, type HostSeries, type MetricsRange } from './metrics'

const t = (key: string) => key
const pair = (avg: number[], max = avg) => ({ avg, max })

function host(n: number, over: Partial<HostSeries> = {}): HostSeries {
  const z = Array.from({ length: n }, () => 0)
  return {
    step: 60,
    t: Array.from({ length: n }, (_, i) => 1000 + i * 60),
    cpus: z.map(() => 4),
    memory_bytes: z.map(() => 8 * 2 ** 30),
    containers_cpu_milli: pair(z.map(() => 1000), z.map(() => 2000)),
    containers_memory_bytes: pair(z),
    net_rx_bytes: pair(z),
    net_tx_bytes: pair(z),
    disk_read_bytes: pair(z),
    disk_write_bytes: pair(z),
    docker_images: z.map(() => null),
    docker_containers: z,
    docker_volumes: z,
    docker_build_cache: z,
    agent_cpu_milli: pair(z.map(() => 20), z.map(() => 50)),
    agent_memory_bytes: pair(z),
    round_millis: pair(z.map(() => 1500)),
    buffer_bytes: z,
    ...over,
  }
}

describe('metrics', () => {
  it('makes one point per minute from the runs, a gap a point without counts', () => {
    const c = { running: 2, unhealthy: 0, restarting: 0, paused: 0, sleeping: 0, stopped: 1, failed: 0 }
    const p = statePoints([
      { t: 600, minutes: 2, counts: null },
      { t: 720, minutes: 3, counts: c },
    ])
    expect(p.map((x) => x.time)).toEqual([600, 660, 720, 780, 840])
    expect(p.map((x) => x.counts)).toEqual([null, null, c, c, c])
    // A run that is not one, or far too long, does not fill the memory of the page.
    expect(statePoints([{ t: 0, minutes: -3, counts: null }])).toEqual([])
    expect(statePoints([{ t: 0, minutes: 1e9, counts: null }])).toHaveLength(31 * 24 * 60)
  })

  it('shows the CPU of the containers as a share of all CPUs, a gap where their number is unknown', () => {
    const h = host(3, { cpus: [4, 0, 2] })
    const cpu = hostCharts(h, t).find((c) => c.key === 'cpu')
    expect(cpu?.unit).toBe('percent')
    expect(cpu?.series[0]?.values).toEqual([25, null, 50])
    expect(cpu?.series[0]?.max).toEqual([50, null, 100])
  })

  it('draws the memory of the host as a line, the space of Docker in four series', () => {
    const charts = hostCharts(host(2, { memory_bytes: [8 * 2 ** 30, 0] }), t)
    expect(charts.map((c) => c.key)).toEqual(['cpu', 'memory', 'disk', 'net', 'docker'])
    expect(charts.find((c) => c.key === 'memory')?.limits).toEqual([{ key: 'total', label: 'metrics.host.memoryTotal', value: 8 * 2 ** 30 }])
    expect(hostCharts(host(2, { memory_bytes: [0, 0] }), t).find((c) => c.key === 'memory')?.limits).toEqual([])
    const docker = charts.find((c) => c.key === 'docker')
    expect(docker?.series.map((s) => s.key)).toEqual(['images', 'containers', 'volumes', 'buildCache'])
    expect(docker?.series[0]?.values).toEqual([null, null])
  })

  it('gives what rosdock uses itself in CPUs and seconds', () => {
    const charts = agentCharts(host(1), t)
    expect(charts.map((c) => [c.key, c.unit])).toEqual([
      ['agentCpu', 'cpus'],
      ['agentMemory', 'bytes'],
      ['round', 'seconds'],
      ['buffer', 'bytes'],
    ])
    expect(charts[0]?.series[0]?.values).toEqual([0.02])
    expect(charts[0]?.series[0]?.max).toEqual([0.05])
    expect(charts[2]?.series[0]?.values).toEqual([1.5])
  })

  it('draws the limit of a container only when it has one', () => {
    const c: ContainerSeries = {
      step: 300,
      t: [0, 300],
      cpu_milli: pair([250, 500], [1000, 1000]),
      memory_bytes: pair([1, 2]),
      memory_limit: [2 ** 30, 0],
      net_rx_bytes: pair([0, 0]),
      net_tx_bytes: pair([0, 0]),
      read_bytes: pair([0, 0]),
      write_bytes: pair([0, 0]),
      pids: [3, 4],
    }
    const charts = containerCharts(c, t)
    expect(charts.map((x) => x.key)).toEqual(['cpu', 'memory', 'disk', 'net', 'pids'])
    expect(charts[0]?.series[0]?.values).toEqual([0.25, 0.5])
    expect(charts[1]?.limits).toEqual([{ key: 'limit', label: 'metrics.container.limit', value: 2 ** 30 }])
    expect(containerCharts({ ...c, memory_limit: [0, 0] }, t)[1]?.limits).toEqual([])
    expect(lastAbove0([5, 0, 7, 0])).toBe(7)
  })
})

describe('useMetrics', () => {
  afterEach(() => {
    vi.useRealTimers()
    document.body.replaceChildren()
  })

  it('loads for the range, drops a late answer and loads again each minute while it follows now', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-12-23T12:00:00Z'))
    const now = Math.floor(Date.now() / 1000)
    const asked: { from: number; to: number }[] = []
    const answers: ((r: MetricsRange) => void)[] = []
    const load = (from: number, to: number) => {
      asked.push({ from, to })
      return new Promise<MetricsRange>((resolve) => answers.push(resolve))
    }
    const key = ref('a')
    let m: ReturnType<typeof useMetrics<MetricsRange>> | undefined
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp(
      defineComponent({
        setup() {
          m = useMetrics(key, load)
          return () => h('div')
        },
      }),
    )
    app.mount(el)
    expect(asked).toEqual([{ from: now - 24 * 3600, to: now }])
    expect(m?.busy.value).toBe(true)
    // Another range before the first answer: the first answer comes late and is dropped.
    m!.range.value = { span: 3600 }
    await nextTick()
    expect(asked).toHaveLength(2)
    answers[1]?.({ from: now - 3600, to: now, oldest: now - 7 * 86400, now })
    await vi.advanceTimersByTimeAsync(0)
    answers[0]?.({ from: 1, to: 2, oldest: 0, now })
    await vi.advanceTimersByTimeAsync(0)
    expect(m?.data.value?.from).toBe(now - 3600)
    expect(m?.busy.value).toBe(false)
    expect(m?.oldest.value).toBe(now - 7 * 86400)
    expect(m?.span.value).toEqual({ from: now - 3600, to: now })
    expect(m?.cut.value).toBe(false)
    // A minute later it loads again; a range in the past stays as it is.
    await vi.advanceTimersByTimeAsync(REFRESH_MS)
    expect(asked).toHaveLength(3)
    m!.range.value = { span: 3600, to: now - 7200 }
    await nextTick()
    expect(asked).toHaveLength(4)
    await vi.advanceTimersByTimeAsync(REFRESH_MS)
    expect(asked).toHaveLength(4)
    // A range of two years the server cuts to one: the page says so.
    const later = Math.floor(Date.now() / 1000)
    m!.range.value = { span: 2 * MAX_SPAN }
    await nextTick()
    answers[4]?.({ from: later - MAX_SPAN, to: later, oldest: 0, now: later })
    await vi.advanceTimersByTimeAsync(0)
    expect(asked[4]).toEqual({ from: later - 2 * MAX_SPAN, to: later })
    expect(m?.cut.value).toBe(true)
    // A new key starts empty.
    key.value = 'b'
    await nextTick()
    expect(m?.data.value).toBeNull()
    expect(asked).toHaveLength(6)
    app.unmount()
    await vi.advanceTimersByTimeAsync(REFRESH_MS)
    expect(asked).toHaveLength(6)
  })
})
