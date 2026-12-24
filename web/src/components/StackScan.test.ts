import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '../locales/en.json'
import { messageCompiler } from '../i18n'
import type { ScanInfo, Stack } from '../stacks'
import StackScan from './StackScan.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

function show(scan: ScanInfo, stacks?: Stack[]): HTMLElement {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(StackScan, { host: 'nas.example.org', scan, stacks }) })
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en } }))
  app.mount(root)
  return root
}
const stack = (name: string, dir: string): Stack => ({ name, dir, state: 'not-in-repo', containers: 1, running: 1, outside: true })

describe('StackScan', () => {
  it('shows the line to mount the folder when it is missing, with the folder of the stacks', () => {
    const scan = { code: 'stacks.dir_missing', stacks_dir: '/opt/docker' }
    expect(show(scan, []).querySelector('pre')?.textContent).toMatch(/- \/opt\/docker:\/opt\/docker$/m)
    app?.unmount()
    const pre = show(scan, [stack('a', '/srv/stacks/a'), stack('b', '/srv/stacks/b')]).querySelector('pre')?.textContent
    expect(pre).toContain('ROSDOCK_DOCKER_STACKS_DIR: /srv/stacks')
  })
  it('says when the agent is too old', () => {
    const root = show({ code: 'stacks.agent_old' })
    expect(root.textContent).toContain(en.stacks.codes.stacks.agent_old)
    expect(root.querySelector('pre')).toBeNull()
  })
  it('names folders that are left out only on the list of the host', () => {
    const scan = { at: '2026-12-19T12:00:00Z', skipped: ['Big <b>x</b>'] }
    expect(show(scan).textContent).not.toContain('Big')
    app?.unmount()
    const root = show(scan, [])
    expect(root.textContent).toContain('Big <b>x</b>')
    expect(root.querySelector('b')).toBeNull()
  })
})
