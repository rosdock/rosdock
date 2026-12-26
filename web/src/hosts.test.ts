import { afterEach, describe, expect, it, vi } from 'vitest'
import { containerParts, extraHost, healthcheckOff, hiddenRefs, joinAccess, liveHealth, listContainers, portLines, refKey, reveal, shortID, splitAccess, splitEnv, stateTone, utcOffset, type Container } from './hosts'

const container = (over: Partial<Container> = {}): Container => ({
  id: 'a'.repeat(64), name: 'shop-app-1', image: 'shop:1', image_id: `sha256:${'d'.repeat(64)}`, state: 'running',
  env: ['DB_PASSWORD=***', 'TZ=***', 'EMPTY'],
  labels: { 'app.token': '***', 'com.docker.compose.project': 'shop' },
  cmd: ['serve', '--secret=***'],
  entrypoint: ['/init'],
  healthcheck: { test: ['CMD-SHELL', 'curl -H "X-Token: ***" http://localhost/'] },
  ...over,
})

describe('hidden values (prompt 6.18)', () => {
  it('finds every hidden value of a container', () => {
    expect(hiddenRefs(container())).toEqual([
      { kind: 'env', name: 'DB_PASSWORD' },
      { kind: 'env', name: 'TZ' },
      { kind: 'label', name: 'app.token' },
      { kind: 'cmd', index: 1 },
      { kind: 'healthcheck', index: 1 },
    ])
    expect(hiddenRefs(container({ env: [], labels: {}, cmd: [], healthcheck: undefined }))).toEqual([])
  })

  it('names a value the same way as the answer of a reveal', () => {
    expect(refKey({ kind: 'env', name: 'TZ' })).toBe(refKey({ kind: 'env', name: 'TZ', index: 0 }))
    expect(refKey({ kind: 'cmd', index: 1 })).toBe('cmd:1')
    expect(refKey({ kind: 'cmd', name: undefined })).toBe('cmd:0') // index 0 is left out of the JSON
    expect(refKey({ kind: 'label', name: 'a' })).not.toBe(refKey({ kind: 'env', name: 'a' }))
  })

  it('splits environment entries at the first =', () => {
    expect(splitEnv('A=b=c')).toEqual(['A', 'b=c'])
    expect(splitEnv('A=')).toEqual(['A', ''])
    expect(splitEnv('A')).toEqual(['A', ''])
  })
})

describe('helpers', () => {
  it('shows short IDs, offsets and tones', () => {
    expect(shortID(`sha256:${'0123456789ab'}cdef`)).toBe('0123456789ab')
    expect(utcOffset('2026-12-12T10:00:00.5+01:00')).toBe('+01:00')
    expect(utcOffset('2026-12-12T09:00:00Z')).toBe('+00:00')
    expect(utcOffset('nonsense')).toBe('')
    expect(stateTone('running')).toBe('ok')
    expect(stateTone('running', 'unhealthy')).toBe('error')
    expect(stateTone('running', 'starting')).toBe('warn')
    expect(stateTone('exited')).toBe('muted')
    expect(stateTone('restarting')).toBe('error')
  })

  it('takes the health only of a running or paused container, and knows a check switched off', () => {
    // Docker marks a stopped container unhealthy; an older agent sends it.
    expect(liveHealth('exited', 'unhealthy')).toBe('')
    expect(liveHealth('restarting', 'unhealthy')).toBe('')
    expect(liveHealth('running', 'unhealthy')).toBe('unhealthy')
    expect(liveHealth('paused', 'unhealthy')).toBe('')
    expect(liveHealth('running')).toBe('')
    expect(stateTone('exited', 'unhealthy')).toBe('muted')
    expect(stateTone('paused', 'unhealthy')).toBe('warn')
    expect(healthcheckOff({ disabled: true, test: [] })).toBe(true)
    expect(healthcheckOff({ test: ['NONE'], interval_ms: 30000 })).toBe(true)
    expect(healthcheckOff({ test: ['CMD-SHELL', 'true'] })).toBe(false)
  })

  it('writes ports short: every address without it, IPv4 and IPv6 once', () => {
    expect(
      portLines([
        { port: 80, proto: 'tcp', host_ip: '0.0.0.0', host_port: 80 },
        { port: 80, proto: 'tcp', host_ip: '::', host_port: 80 },
        { port: 443, proto: 'udp', host_ip: '0.0.0.0', host_port: 443 },
        { port: 60072, proto: 'tcp', host_ip: '127.0.0.1', host_port: 60072 },
        { port: 53, proto: 'udp', host_ip: 'fd00::1', host_port: 5353 },
        { port: 9000, proto: 'tcp' },
      ]),
    ).toEqual(['80 → 80/tcp', '443 → 443/udp', '127.0.0.1:60072 → 60072/tcp', '[fd00::1]:5353 → 53/udp', '9000/tcp'])
    expect(portLines(undefined)).toEqual([])
  })

  it('splits the containers of a host into parts that add up', () => {
    expect(containerParts({ containers: 25, running: 24, unhealthy: 1 })).toEqual({ running: 23, unhealthy: 1, sleeping: 0, stopped: 1 })
    expect(containerParts({ containers: 3, running: 3, unhealthy: 0 })).toEqual({ running: 3, unhealthy: 0, sleeping: 0, stopped: 0 })
    expect(containerParts({ containers: 0, running: 0, unhealthy: 0 })).toEqual({ running: 0, unhealthy: 0, sleeping: 0, stopped: 0 })
    // Sleeping is a part of what does not run, never more (D-123).
    expect(containerParts({ containers: 10, running: 6, unhealthy: 0, sleeping: 3 })).toEqual({ running: 6, unhealthy: 0, sleeping: 3, stopped: 1 })
    expect(containerParts({ containers: 10, running: 9, unhealthy: 0, sleeping: 3 })).toEqual({ running: 9, unhealthy: 0, sleeping: 1, stopped: 0 })
  })
})

describe('requests', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('sends filters, sort and page, and leaves empty filters out', async () => {
    const urls: string[] = []
    vi.stubGlobal('fetch', (url: string) => {
      urls.push(url)
      return Promise.resolve(new Response('{"items":[],"total":0}', { status: 200 }))
    })
    await listContainers('nas.example.org', { q: 'web app', state: '', sort: '-started', offset: 50, limit: 50 })
    expect(urls).toEqual(['/api/hosts/nas.example.org/containers?q=web+app&sort=-started&offset=50&limit=50'])
  })

  it('asks for one value or all of them', async () => {
    const bodies: unknown[] = []
    vi.stubGlobal('fetch', (url: string, init: RequestInit) => {
      bodies.push([url, JSON.parse(init.body as string)])
      return Promise.resolve(new Response('{"values":[]}', { status: 200 }))
    })
    await reveal('h', 'c/1', { kind: 'env', name: 'X' })
    await reveal('h', 'c', 'all')
    expect(bodies).toEqual([
      ['/api/hosts/h/containers/c%2F1/reveal', { value: { kind: 'env', name: 'X' } }],
      ['/api/hosts/h/containers/c/reveal', { all: true }],
    ])
  })
})

describe('extra_hosts (D-124)', () => {
  it('splits name and address as the server does', () => {
    expect(extraHost('db:10.0.0.5')).toEqual({ name: 'db', address: '10.0.0.5' })
    expect(extraHost('db=10.0.0.5')).toEqual({ name: 'db', address: '10.0.0.5' })
    expect(extraHost('v6=[fd00::1]')).toEqual({ name: 'v6', address: 'fd00::1' })
    expect(extraHost('v6:fd00::1')).toEqual({ name: 'v6', address: 'fd00::1' })
    expect(extraHost('host.docker.internal:host-gateway')).toEqual({ name: 'host.docker.internal', address: 'host-gateway' })
    expect(extraHost('broken')).toEqual({ name: 'broken', address: '' })
  })
})

describe('access in one field (D-145)', () => {
  it('tells the ssh address from the web page, line by line', () => {
    expect(splitAccess('')).toEqual({ ssh: '', url: '' })
    expect(splitAccess('  ssh root@192.0.2.5 \n\n HTTPS://mesh.example.org/?a=1 ')).toEqual({ ssh: 'root@192.0.2.5', url: 'HTTPS://mesh.example.org/?a=1' })
    expect(splitAccess('SSH root@192.0.2.5')).toEqual({ ssh: 'root@192.0.2.5', url: '' })
    expect(splitAccess('http://kvm.lan\r\nadmin@nas:2222')).toEqual({ ssh: 'admin@nas:2222', url: 'http://kvm.lan' })
    // Anything else goes to the server as an ssh address, which names it wrong there.
    expect(splitAccess('mesh.example.org')).toEqual({ ssh: 'mesh.example.org', url: '' })
  })
  it('names a kind given twice', () => {
    expect(splitAccess('root@a\nroot@b').twice).toBe('ssh')
    expect(splitAccess('https://a\nroot@b\nhttps://b').twice).toBe('url')
  })
  it('gives the stored ways back as lines', () => {
    expect(joinAccess({ ssh: 'root@a', url: 'https://b' })).toBe('root@a\nhttps://b')
    expect(joinAccess({ url: 'https://b' })).toBe('https://b')
    expect(joinAccess(undefined)).toBe('')
  })
})
