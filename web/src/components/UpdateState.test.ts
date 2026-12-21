import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { messageCompiler } from '../i18n'
import de from '../locales/de.json'
import en from '../locales/en.json'
import type { UpdateStatus } from '../updates'
import UpdateState from './UpdateState.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

function mount(status: Partial<UpdateStatus>, reason = false): HTMLElement {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(UpdateState, { status: { state: 'ok', ...status }, reason }) })
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
  app.mount(root)
  return root
}

describe('UpdateState', () => {
  it('shows symbol and word', () => {
    const root = mount({ state: 'update' })
    expect(root.querySelector('.ui-badge-warn svg')).not.toBeNull()
    expect(root.textContent).toContain('Update available')
  })

  it('names a higher tag besides an update on a line of its own', () => {
    const badges = [...mount({ state: 'update', newer: '2.0' }).querySelectorAll('.ui-badge')]
    expect(badges.map((b) => b.textContent?.trim())).toEqual(['Update available', 'Upgrade to 2.0'])
    expect(badges[1]!.classList.contains('ui-badge-info')).toBe(true)
  })

  it('says why a check failed only when asked', () => {
    expect(mount({ state: 'error', error: 'rate_limited' }).textContent).not.toContain('too many')
    app?.unmount()
    document.body.replaceChildren()
    expect(mount({ state: 'error', error: 'rate_limited' }, true).textContent).toContain('too many requests')
  })
})
