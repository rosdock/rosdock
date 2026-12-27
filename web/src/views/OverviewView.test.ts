import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App, type Component } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter, RouterView, type RouteRecordRaw } from 'vue-router'
import { messageCompiler } from '../i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import OverviewView from './OverviewView.vue'

// Without sites and open tasks the start page goes to the host list. Not while it is being
// left: a click on another area before the answer came starts a navigation that the route
// does not show yet, and going to the host list then would undo the click. When a guard stops
// a way out, a click on the start page replaces it or the page clicked cannot load, the start
// page shows the answer it put aside, and goes nowhere again.

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
const empty = { sites: [], machines: 0, notes: [] }
const Page: Component = { render: () => h('p', 'page') }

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

/** start shows the start page; the first answer about the overview waits for answer(). */
async function start(more: RouteRecordRaw[]) {
  let answer: (r: Response) => void = () => {}
  let reads = 0
  vi.stubGlobal('fetch', (url: string) => {
    if (url.includes('/api/overview')) {
      reads++
      if (reads > 5) {
        // a page that reads on and on gets no more answers, so that the test ends and fails
        return new Promise<Response>(() => {})
      }
      return reads === 1 ? new Promise<Response>((resolve) => (answer = resolve)) : Promise.resolve(json(empty))
    }
    return Promise.resolve(json({ tasks: [] }))
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', name: 'overview', component: OverviewView }, { path: '/hosts', name: 'hosts', component: Page }, ...more],
  })
  await router.push('/')
  await router.isReady()
  root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
  app.mount(root)
  await settle()
  return { router, answer: (r: Response) => answer(r), reads: () => reads }
}

it('goes to the host list without sites', async () => {
  const s = await start([])
  s.answer(json(empty))
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/hosts')
})

it('keeps the area clicked while its page loads', async () => {
  let loaded: (c: Component) => void = () => {}
  const s = await start([{ path: '/findings', component: () => new Promise<Component>((resolve) => (loaded = resolve)) }])
  const going = s.router.push('/findings')
  await settle()
  s.answer(json(empty))
  await settle()
  loaded(Page)
  await going
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/findings')
})

it('keeps the area clicked while the way to the host list is under way', async () => {
  let hosts: (c: Component) => void = () => {}
  let updates: (c: Component) => void = () => {}
  const s = await start([])
  s.router.removeRoute('hosts')
  s.router.addRoute({ path: '/hosts', name: 'hosts', component: () => new Promise<Component>((resolve) => (hosts = resolve)) })
  s.router.addRoute({ path: '/updates', component: () => new Promise<Component>((resolve) => (updates = resolve)) })
  s.answer(json(empty))
  await settle()
  const going = s.router.push('/updates')
  await settle()
  hosts(Page)
  await settle()
  updates(Page)
  await going
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/updates')
})

it('shows the start page when a guard stops leaving it, without reading again', async () => {
  let allow: (ok: boolean) => void = () => {}
  const s = await start([{ path: '/blocked', component: Page, beforeEnter: () => new Promise<boolean>((resolve) => (allow = resolve)) }])
  const going = s.router.push('/blocked')
  await settle()
  s.answer(json(empty))
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/')
  expect(root?.querySelector('h1')).toBeNull()
  allow(false)
  await going
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/')
  expect(root?.querySelector('h1')?.textContent).toContain('Overview')
  expect(s.reads()).toBe(1)
})

it('shows the start page when a guard stops its way to the host list, without trying again', async () => {
  const s = await start([])
  s.router.removeRoute('hosts')
  s.router.addRoute({ path: '/hosts', name: 'hosts', component: Page, beforeEnter: () => false })
  s.answer(json(empty))
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/')
  expect(root?.querySelector('h1')?.textContent).toContain('Overview')
  expect(s.reads()).toBe(1)
})

it('shows the start page when a click on it replaces the way out', async () => {
  let loaded: (c: Component) => void = () => {}
  const s = await start([{ path: '/findings', component: () => new Promise<Component>((resolve) => (loaded = resolve)) }])
  const going = s.router.push('/findings')
  await settle()
  s.answer(json(empty))
  await settle()
  await s.router.push('/')
  loaded(Page)
  await going
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/')
  expect(root?.querySelector('h1')?.textContent).toContain('Overview')
  expect(s.reads()).toBe(1)
})

it('shows the start page when the page of the area clicked cannot load', async () => {
  let broken: (e: Error) => void = () => {}
  const s = await start([{ path: '/broken', component: () => new Promise<Component>((_resolve, reject) => (broken = reject)) }])
  const going = s.router.push('/broken').catch(() => {})
  await settle()
  s.answer(json(empty))
  await settle()
  broken(new Error('the page cannot load'))
  await going
  await settle()
  expect(s.router.currentRoute.value.path).toBe('/')
  expect(root?.querySelector('h1')?.textContent).toContain('Overview')
  expect(s.reads()).toBe(1)
})
