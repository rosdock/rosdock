import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '../locales/en.json'
import de from '../locales/de.json'
import type { Invite } from '../agents'
import InviteResult from './InviteResult.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

const invite: Invite = {
  agent: '<img src=x onerror=alert(1)>.example.org',
  token: 'rdi1.AAAA.BBBB.CCCC',
  purpose: 'new',
  expires: '2026-12-12T12:15:00.000Z',
  server_urls: ['https://rosdock.example.com'],
  server_fingerprint: 'fp',
  created: true,
  commands: "printf '%s\\n' 'rdi1.AAAA.BBBB.CCCC' > secrets/invite-token <script>x</script>",
}

describe('InviteResult', () => {
  it('shows the token and the commands as text, never as markup (prompt 5.10)', () => {
    const root = document.createElement('div')
    document.body.append(root)
    app = createApp({ render: () => h(InviteResult, { invite }) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en, de } }))
    app.mount(root)
    expect(root.querySelector('pre')?.textContent).toBe(invite.commands)
    expect(root.querySelector('img')).toBeNull()
    expect(root.querySelector('script')).toBeNull()
    expect(root.textContent).toContain(invite.agent)
    expect(root.textContent).toContain(en.invite.once)
  })
})
