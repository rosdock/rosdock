import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import CheckRefsButton from './CheckRefsButton.vue'

// The answers of the server, resolved by the test when it wants.
const pending: ((queued: number) => void)[] = []
vi.mock('../updates', async (orig) => ({
  ...(await orig<typeof import('../updates')>()),
  checkRefs: () => new Promise<{ queued: number }>((resolve) => pending.push((queued) => resolve({ queued }))),
}))

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
  pending.length = 0
  vi.useRealTimers()
})

function mount(props: { waiting?: boolean; checked?: string }) {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(CheckRefsButton, { refs: ['docker.io/library/nginx:latest'], label: 'Check nginx', ...props }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
  app.mount(root)
  const button = root.querySelector('button')!
  return { button, busy: () => button.getAttribute('aria-busy') === 'true' }
}

const flush = async () => {
  await Promise.resolve()
  await nextTick()
}

describe('CheckRefsButton', () => {
  it('turns from the click until the page shows the reference waiting and then checked (issue: it seemed to do nothing)', async () => {
    const props = reactive<{ waiting?: boolean; checked?: string }>({})
    const { button, busy } = mount(props)
    expect(busy()).toBe(false)
    button.click()
    await nextTick()
    expect(busy()).toBe(true)
    pending[0]?.(1)
    await flush()
    // The answer is there, the page has not loaded again yet: still turning.
    expect(busy()).toBe(true)
    props.waiting = true
    await nextTick()
    expect(busy()).toBe(true)
    props.waiting = false
    props.checked = '2026-12-22T15:00:00Z'
    await nextTick()
    expect(busy()).toBe(false)
  })

  it('stops when the check is done before the page showed it waiting', async () => {
    const props = reactive<{ waiting?: boolean; checked?: string }>({ checked: '2026-12-22T14:00:00Z' })
    const { button, busy } = mount(props)
    button.click()
    pending[0]?.(1)
    await flush()
    expect(busy()).toBe(true)
    props.checked = '2026-12-22T15:00:00Z'
    await nextTick()
    expect(busy()).toBe(false)
  })

  it('does not turn on when the check was done and shown before the answer to the click (review)', async () => {
    const props = reactive<{ waiting?: boolean; checked?: string }>({ checked: '2026-12-22T14:00:00Z' })
    const { button, busy } = mount(props)
    button.click()
    props.checked = '2026-12-22T15:00:00Z'
    await nextTick()
    pending[0]?.(1)
    await flush()
    expect(busy()).toBe(false)
  })

  it('stops after a while when the page never shows it', async () => {
    vi.useFakeTimers()
    const { button, busy } = mount({})
    button.click()
    pending[0]?.(1)
    await flush()
    expect(busy()).toBe(true)
    vi.advanceTimersByTime(30_000)
    await nextTick()
    expect(busy()).toBe(false)
  })

  it('does not turn on when everything was checked a moment ago, and says so', async () => {
    const { button, busy } = mount({})
    button.click()
    pending[0]?.(0)
    await flush()
    expect(busy()).toBe(false)
    expect(document.body.textContent).toContain(en.updates.checkOne.recent)
  })
})
