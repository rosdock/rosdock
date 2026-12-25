import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import type { WatchResult as Result } from '../deploy'
import { messageCompiler } from '../i18n'
import de from '../locales/de.json'
import en from '../locales/en.json'
import WatchResult from './WatchResult.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

function mount(result: Result, service = ''): HTMLElement {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(WatchResult, { result, service }) })
  app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
  app.mount(root)
  return root
}

const result: Result = {
  result: 'errors',
  seconds: 120,
  incomplete: true,
  errors: 1,
  warnings: 1,
  services: [
    { service: 'app', restarts: 2, problem: 'restarted', health: 'healthy' },
    { service: 'db' },
  ],
  lines: [
    { service: 'app', level: 'error', at: '2026-12-25T10:00:00Z', text: 'ERROR <b>boom</b> password=[hidden]' },
    { service: 'db', level: 'warn', text: 'WARN slow' },
  ],
}

describe('WatchResult', () => {
  it('shows the verdict, what could not be seen, the services and the lines', () => {
    const root = mount(result)
    expect(root.querySelector('.ui-badge-error')?.textContent).toContain('errors')
    expect(root.textContent).toContain('watched for 120 seconds')
    expect(root.textContent).toContain('1 line with errors and 1 line with warnings')
    expect(root.textContent).toContain('rosdock could not see everything')
    expect(root.textContent).not.toContain('ended the watching early')
    const rows = [...root.querySelectorAll('tbody tr')].map((r) => r.textContent)
    expect(rows).toHaveLength(2)
    expect(rows[0]).toContain('restarted')
    expect(rows[1]).toContain('nothing')
    // A line of a log is text, never markup.
    const pre = root.querySelectorAll('pre.watch-line')
    expect(pre).toHaveLength(2)
    expect(pre[0]!.textContent).toBe('ERROR <b>boom</b> password=[hidden]')
    expect(root.querySelector('pre b')).toBeNull()
  })

  it('shows one service with its own verdict', () => {
    const root = mount({ ...result, incomplete: false }, 'db')
    expect(root.querySelector('.ui-badge-warn')?.textContent).toContain('warnings')
    expect(root.querySelectorAll('tbody tr')).toHaveLength(1)
    expect(root.textContent).not.toContain('boom')
    expect(root.textContent).toContain('WARN slow')
    expect(root.textContent).not.toContain('with errors')
  })

  it('calls a service clean that showed nothing, and says when a deploy cut the watching', () => {
    const root = mount({ result: 'clean', seconds: 30, cut: true, services: [{ service: 'db' }] }, 'db')
    expect(root.querySelector('.ui-badge-ok')?.textContent).toContain('all fine')
    expect(root.textContent).toContain('ended the watching early')
    expect(root.querySelector('.watch-lines')).toBeNull()
  })

  it('says that only some lines are shown when there were more', () => {
    const root = mount({ ...result, errors: 30, warnings: 5 })
    expect(root.textContent).toContain('The first 20 lines are shown')
  })
})
