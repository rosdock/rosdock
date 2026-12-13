import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import en from '../locales/en.json'
import de from '../locales/de.json'
import SearchDialog from './SearchDialog.vue'

let app: App
let root: HTMLElement

function mount() {
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(SearchDialog)
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
  app.use(createRouter({ history: createMemoryHistory(), routes: [{ path: '/:p(.*)*', component: { render: () => null } }] }))
  app.mount(root)
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))

async function type(value: string) {
  const el = root.querySelector<HTMLInputElement>('input[type="search"]')!
  el.value = value
  el.dispatchEvent(new Event('input'))
  await nextTick()
}

const none = () => root.textContent?.includes(en.search.none) ?? false

afterEach(() => {
  app.unmount()
  root.remove()
  vi.unstubAllGlobals()
})

describe('SearchDialog', () => {
  it('says "nothing found" only for the text of the last answer, not while the next one is on its way (A4.2 review)', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', (url: string) => {
      asked.push(new URL(url, 'http://x').searchParams.get('q') ?? '')
      return Promise.resolve(new Response(JSON.stringify({ groups: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    })
    mount()
    await type('zz')
    expect(none()).toBe(false) // before the answer
    await wait(250)
    await nextTick()
    expect(asked).toEqual(['zz'])
    expect(none()).toBe(true)
    await type('zzz')
    expect(none()).toBe(false) // during the 200 ms before the next request
    await wait(250)
    await nextTick()
    expect(asked).toEqual(['zz', 'zzz'])
    expect(none()).toBe(true)
  })
})
