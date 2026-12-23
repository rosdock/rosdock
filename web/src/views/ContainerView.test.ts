import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { messageCompiler } from '../i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import ContainerView from './ContainerView.vue'

// Prompt 6.18, M-DOCKER-03: a click on the eye reveals one value through the API, the next
// click hides it; "reveal all" asks once; nothing is revealed before a click, and the page
// keeps the plaintext only while it is open.

const canary = 'c4n4ry-s3cr3t-9f1e'
const id = 'a'.repeat(64)
const xss = '<img src=x onerror="window.hacked=1">'
const detail = {
  collected: '2026-12-12T10:00:00Z',
  container: {
    id, name: 'shop-app-1', image: 'shop:1', image_id: `sha256:${'d'.repeat(64)}`, state: 'running',
    env: ['DB_PASSWORD=***', 'MODE=***'], labels: { 'app.token': '***', plain: 'visible', note: xss }, cmd: ['serve'],
  },
}

const finding = (object: string, code: string, extra = {}) => ({
  agent: 'nas.example.org', code, level: 'warning', kind: 'container', object, params: {},
  first_seen: '2026-12-12T09:00:00Z', last_seen: '2026-12-12T09:00:00Z', ...extra,
})
// The findings of the host: one of this container, one of another, one hidden (D-122).
const findingsPage = {
  findings: [finding('shop-app-1', 'container.privileged'), finding('other-1', 'container.pid-host')],
  hidden: [finding('shop-app-1', 'container.no-compose', { level: 'info', hidden: { by: 'agent', reason: 'built by hand' } })],
  counts: { errors: 0, warnings: 2, infos: 0, hidden: 1 }, hosts: ['nas.example.org'], sites: [], codes: [],
}

let app: App
let root: HTMLElement
let requests: { url: string; body?: unknown }[]

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function serve(revealAnswer: (body: { all?: boolean; value?: { kind: string; name?: string } }) => Response) {
  requests = []
  vi.stubGlobal('fetch', (url: string, init: RequestInit = {}) => {
    if (url.endsWith('/history')) {
      return Promise.resolve(json(200, { from: '2026-12-05T10:00:00Z', to: '2026-12-12T10:00:00Z', entries: [], unknown: [] }))
    }
    if (url.endsWith('/findings')) {
      return Promise.resolve(json(200, findingsPage))
    }
    if (url === '/api/tasks') {
      return Promise.resolve(json(200, { tasks: [], problems: [], today: '2026-12-20', max: 2000 }))
    }
    if (url.includes('/metrics?')) {
      const series = { step: 300, t: [], cpu_milli: { avg: [], max: [] }, memory_bytes: { avg: [], max: [] }, memory_limit: [], net_rx_bytes: { avg: [], max: [] }, net_tx_bytes: { avg: [], max: [] }, read_bytes: { avg: [], max: [] }, write_bytes: { avg: [], max: [] }, pids: [] }
      return Promise.resolve(json(200, { from: 0, to: 3600, oldest: 0, now: 3600, name: 'shop-app-1', container: series }))
    }
    if (url.includes('/routes?')) {
      return Promise.resolve(json(200, { host: 'nas.example.org', internet: { inbound: 'public', outbound: 'direct', inbound_set: false }, proxies: [], routes: [], counts: {} }))
    }
    const body = init.body === undefined ? undefined : JSON.parse(init.body as string)
    requests.push({ url, body })
    if (url.endsWith('/reveal')) {
      return Promise.resolve(revealAnswer(body))
    }
    return Promise.resolve(json(200, detail))
  })
}

async function settle() {
  for (let i = 0; i < 5; i++) {
    await new Promise((r) => setTimeout(r, 0))
    await nextTick()
  }
}

async function mount() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/hosts/:host/containers/:container', component: ContainerView },
      { path: '/hosts/:host', component: { render: () => null } },
    ],
  })
  await router.push('/hosts/nas.example.org/containers/shop-app-1')
  await router.isReady()
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(ContainerView)
  app.use(router)
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
  app.mount(root)
  await settle()
}

function button(label: string): HTMLButtonElement {
  const b = [...root.querySelectorAll('button')].find((x) => x.getAttribute('aria-label') === label || x.textContent?.trim() === label)
  if (!b) throw new Error(`no button ${label}`)
  return b
}

beforeEach(() => {
  serve((body) =>
    json(200, {
      values: body.all
        ? [{ kind: 'env', name: 'DB_PASSWORD', value: canary }, { kind: 'env', name: 'MODE', value: 'fast' }, { kind: 'label', name: 'app.token', value: canary }]
        : [{ kind: body.value!.kind, name: body.value!.name, value: canary }],
    }),
  )
})
afterEach(() => {
  app.unmount()
  root.remove()
  vi.unstubAllGlobals()
})

describe('ContainerView', () => {
  it('shows data of Docker as text, never as markup (M-UI-02)', async () => {
    await mount()
    expect(root.querySelector('img')).toBeNull()
    expect(root.textContent).toContain(xss)
  })

  it('reveals one value on a click and hides it on the next', async () => {
    await mount()
    expect(root.textContent).toContain('shop-app-1')
    expect(root.textContent).not.toContain(canary)
    expect(requests.map((r) => r.url)).toEqual(['/api/hosts/nas.example.org/containers/shop-app-1'])

    button('Reveal DB_PASSWORD').click()
    await settle()
    expect(requests[1]).toEqual({ url: `/api/hosts/nas.example.org/containers/${id}/reveal`, body: { value: { kind: 'env', name: 'DB_PASSWORD' } } })
    expect(root.textContent).toContain(canary)
    expect(button('Hide DB_PASSWORD').getAttribute('aria-pressed')).toBe('true')
    expect(button('Copy DB_PASSWORD')).toBeTruthy()

    button('Hide DB_PASSWORD').click()
    await settle()
    expect(root.textContent).not.toContain(canary)
    expect(requests).toHaveLength(2) // hiding asks nobody
  })

  it('reveals all values with one request and forgets them when the page goes', async () => {
    await mount()
    button('Reveal all 3 hidden values').click()
    await settle()
    expect(requests[1]?.body).toEqual({ all: true })
    expect(root.textContent).toContain('fast')
    expect(root.textContent?.split(canary).length).toBe(3)
    button('Hide all values').click()
    await settle()
    expect(root.textContent).not.toContain(canary)

    // Revealed again, then the page goes and comes back: nothing is kept.
    button('Reveal all 3 hidden values').click()
    await settle()
    expect(root.textContent).toContain(canary)
    app.unmount()
    root.remove()
    const asked = requests.length
    await mount()
    expect(root.textContent).not.toContain(canary)
    expect(requests.slice(asked).every((r) => !r.url.endsWith('/reveal'))).toBe(true)
  })

  it('shows the findings of the container only', async () => {
    await mount()
    expect(root.textContent).toContain('Container with all rights')
    expect(root.textContent).not.toContain('other-1')
    expect(root.textContent).toContain('1 hidden finding in the tab')
    expect(button('Hide')).toBeTruthy()
  })

  it('shows why a reveal failed', async () => {
    serve(() => json(503, { error: { code: 'agent.unreachable' } }))
    await mount()
    button('Reveal MODE').click()
    await settle()
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('The agent is not connected.')
    expect(button('Reveal MODE').getAttribute('aria-pressed')).toBe('false')
  })
})
