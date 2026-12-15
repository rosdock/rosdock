import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { messageCompiler } from '../i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import HostFindings from './HostFindings.vue'

// D-122: the tab shows the findings of the host in the address. An answer for the host shown
// before, arriving late, does not replace the findings of the host shown now.

const page = (object: string) => ({
  findings: [{
    agent: 'x', code: 'container.privileged', level: 'warning', kind: 'container', object, params: {},
    first_seen: '2026-12-12T09:00:00Z', last_seen: '2026-12-12T09:00:00Z',
  }],
  hidden: [], counts: { errors: 0, warnings: 1, infos: 0, hidden: 0 }, hosts: [], sites: [], codes: [],
})
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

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

it('keeps the findings of the host shown now when an older answer comes late', async () => {
  let answerA: (r: Response) => void = () => {}
  vi.stubGlobal('fetch', (url: string) => {
    if (url.includes('/hosts/a.example.org/')) {
      return new Promise<Response>((resolve) => (answerA = resolve))
    }
    return Promise.resolve(json(page('only-on-b')))
  })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/hosts/:host/findings', component: HostFindings }] })
  await router.push('/hosts/a.example.org/findings')
  await router.isReady()
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(HostFindings)
  app.use(router)
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
  app.mount(root)
  await settle()

  await router.push('/hosts/b.example.org/findings')
  await settle()
  expect(root.textContent).toContain('only-on-b')

  answerA(json(page('only-on-a')))
  await settle()
  expect(root.textContent).toContain('only-on-b')
  expect(root.textContent).not.toContain('only-on-a')
})
