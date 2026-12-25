import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, type App, type Component } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter, useRoute } from 'vue-router'
import { messageCompiler } from '../i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import HostThresholds from '../components/HostThresholds.vue'
import SiteView from './SiteView.vue'

// The live events of the server, here raised by the test.
const events = vi.hoisted(() => new Map<string, Set<() => void>>())
vi.mock('../events', () => ({
  on: (event: string, fn: () => void) => {
    const set = events.get(event) ?? new Set()
    events.set(event, set.add(fn))
    return () => set.delete(fn)
  },
}))

// D-174, step 6b: the forms of the thresholds on the settings page of a host and on the page of a
// site. The page is kept when the address goes to another host or site; an answer for the one shown before,
// arriving late, must not put its thresholds into the form, as saving would write them into the
// file of the one shown now.

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const levels = (warning: string) => ({ threshold_minutes: 0, thresholds: { host_cpu_percent: { warning, error: '' } } })
const empty = { threshold_minutes: 0, thresholds: {} }

let app: App | undefined
let root: HTMLElement | undefined

async function settle() {
  for (let i = 0; i < 5; i++) {
    await new Promise((r) => setTimeout(r, 0))
    await nextTick()
  }
}

afterEach(() => {
  app?.unmount()
  root?.remove()
  vi.unstubAllGlobals()
})

async function mount(component: Component, path: string, first: string) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path, component }] })
  await router.push(first)
  await router.isReady()
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(component)
  app.use(router)
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
  app.mount(root)
  await settle()
  return router
}

// The box of the thresholds as the settings page of a host holds it: with the host of the address.
const HostSettings = defineComponent(() => {
  const route = useRoute()
  return () => h(HostThresholds, { host: String(route.params.host) })
})

const cpuWarning = () => root?.querySelector<HTMLInputElement>('[data-threshold="host_cpu_percent"] input')?.value

it('keeps the thresholds of the host shown now when an older answer comes late', async () => {
  let answerA: (r: Response) => void = () => {}
  vi.stubGlobal('fetch', (url: string) => {
    if (url.includes('/hosts/a.example.org/thresholds')) {
      return new Promise<Response>((resolve) => (answerA = resolve))
    }
    if (url.includes('/hosts/b.example.org/thresholds')) {
      return Promise.resolve(json({ global: empty, agent: levels('22') }))
    }
    return Promise.resolve(json({}, 404))
  })
  const router = await mount(HostSettings, '/hosts/:host/settings', '/hosts/a.example.org/settings')
  expect(cpuWarning()).toBeUndefined()

  await router.push('/hosts/b.example.org/settings')
  await settle()
  expect(cpuWarning()).toBe('22')

  answerA(json({ global: empty, agent: levels('11') }))
  await settle()
  expect(cpuWarning()).toBe('22')
})

it('keeps the thresholds of the site shown now when an older answer comes late', async () => {
  const site = (name: string, warning: string) => ({
    name, hosts: 0, running: 0, containers: 0, errors: 0, machines: [], notes: [],
    thresholds: { global: empty, site: name, site_level: levels(warning) },
  })
  let answerA: ((r: Response) => void) | undefined
  let first = true
  vi.stubGlobal('fetch', (url: string) => {
    if (url.endsWith('/api/sites/a')) {
      if (first) {
        first = false
        return Promise.resolve(json(site('a', '11')))
      }
      return new Promise<Response>((resolve) => (answerA = resolve))
    }
    if (url.endsWith('/api/sites/b')) {
      return Promise.resolve(json(site('b', '22')))
    }
    return Promise.resolve(json({}, 404))
  })
  const router = await mount(SiteView, '/sites/:site', '/sites/a')
  expect(cpuWarning()).toBe('11')

  // A reload of site a, as on an event, is still on its way when the address goes to site b.
  events.get('findings')?.forEach((fn) => fn())
  await new Promise((r) => setTimeout(r, 500))
  expect(answerA, 'the reload of site a is on its way').toBeDefined()
  await router.push('/sites/b')
  await settle()
  expect(cpuWarning()).toBe('22')

  answerA?.(json(site('a', '11')))
  await settle()
  expect(cpuWarning()).toBe('22')
})
