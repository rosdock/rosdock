import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { post } from '../api'
import en from '../locales/en.json'
import de from '../locales/de.json'
import { session, type SessionInfo } from '../session'
import ReconfirmDialog from './ReconfirmDialog.vue'

const info = (confirm: SessionInfo['confirm']): SessionInfo => ({
  actor: 'alice', mode: 'proxy', csrf: 'c', confirm, version: '1', commit: 'x', debug: false,
})

let app: App
let root: HTMLElement
let bodies: unknown[]

function mount() {
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(ReconfirmDialog)
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
  app.mount(root)
}

function answer(...responses: Response[]) {
  bodies = []
  vi.stubGlobal('fetch', (_url: string, init: RequestInit) => {
    bodies.push(init.body === undefined ? undefined : JSON.parse(init.body as string))
    return Promise.resolve(responses.shift())
  })
}

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

async function type(selector: string, value: string) {
  const el = root.querySelector<HTMLInputElement>(selector)
  if (!el) throw new Error(`no ${selector}`)
  el.value = value
  el.dispatchEvent(new Event('input'))
  await nextTick()
}

async function submit() {
  root.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
  await new Promise((r) => setTimeout(r, 0))
  await nextTick()
}

beforeEach(mount)
afterEach(() => {
  app.unmount()
  root.remove()
  vi.unstubAllGlobals()
  session.info = null
})

describe('ReconfirmDialog', () => {
  it('asks for the user name when neither password nor TOTP is set, and retries the request', async () => {
    session.info = info({ password: false, totp: false, text: true })
    const need = json(403, { error: { code: 'auth.reconfirm.required' } })
    answer(need, json(200, info({ password: false, totp: false, text: true })), json(200, { ok: true }))
    const result = post('/api/confirm/x', { a: 1 })
    await new Promise((r) => setTimeout(r, 0))
    await nextTick()
    expect(root.querySelector('dialog')?.open).toBe(true)
    expect(root.querySelector('input[type=password]')).toBeNull()
    await type('input[type=text]', 'alice')
    await submit()
    expect(await result).toEqual({ ok: true })
    expect(bodies).toEqual([{ a: 1 }, { text: 'alice' }, { a: 1 }])
    expect(root.querySelector('dialog')?.open).toBe(false)
  })

  it('lets requests that need it at the same time wait for one confirmation', async () => {
    session.info = info({ password: false, totp: false, text: true })
    const need = () => json(403, { error: { code: 'auth.reconfirm.required' } })
    answer(need(), need(), json(200, info({ password: false, totp: false, text: true })), json(200, { ok: 1 }), json(200, { ok: 2 }))
    const first = post('/api/confirm/a', { a: 1 })
    const second = post('/api/confirm/b', { b: 2 })
    await new Promise((r) => setTimeout(r, 0))
    await nextTick()
    expect(root.querySelectorAll('dialog[open]')).toHaveLength(1)
    await type('input[type=text]', 'alice')
    await submit()
    expect([await first, await second]).toEqual(expect.arrayContaining([{ ok: 1 }, { ok: 2 }]))
    expect(bodies.filter((b) => JSON.stringify(b) === '{"text":"alice"}')).toHaveLength(1)
    expect(root.querySelector('dialog')?.open).toBe(false)
  })

  it('shows a wrong password as an error and stays open; cancel gives up', async () => {
    session.info = info({ password: true, totp: true, text: false })
    answer(json(403, { error: { code: 'auth.reconfirm.required' } }), json(403, { error: { code: 'auth.reconfirm.invalid' } }))
    const result = post('/api/confirm/x')
    await new Promise((r) => setTimeout(r, 0))
    await nextTick()
    expect(root.querySelector('input[autocomplete=one-time-code]')).not.toBeNull()
    await type('input[type=password]', 'wrong')
    await type('input[autocomplete=one-time-code]', '123456')
    await submit()
    expect(root.querySelector('[role=alert]')?.textContent).toContain('The confirmation was not correct.')
    expect(bodies[1]).toEqual({ password: 'wrong', totp: '123456' })
    const cancel = [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === en.reconfirm.cancel)
    cancel!.click()
    await expect(result).rejects.toMatchObject({ code: 'auth.reconfirm.required' })
  })
})
