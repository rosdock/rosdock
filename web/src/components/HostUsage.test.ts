import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { i18n } from '../i18n'
import { setZoneMode, type HostZone } from '../timezone'
import HostUsage from './HostUsage.vue'

// D-174, step 5b: a cell of the host list with the line of 24 hours and the share now.

let app: App | undefined

async function mount(props: { kind: 'cpu' | 'memory'; now?: number | null; day?: (number | null)[]; stale?: boolean; at?: number; zone?: HostZone }): Promise<HTMLElement> {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(HostUsage, props) })
  app.use(i18n)
  i18n.global.locale.value = 'en'
  app.mount(root)
  await nextTick()
  return root
}

afterEach(() => {
  setZoneMode('browser')
  app?.unmount()
  app = undefined
  document.body.replaceChildren()
})

describe('HostUsage', () => {
  it('shows the line with its name and the share now, the share in words in the hint', async () => {
    const root = await mount({ kind: 'memory', now: 81, day: [70, null, 75] })
    expect(root.querySelector('svg[role="img"]')?.getAttribute('aria-label')).toBe('Memory by containers over the last 24 hours')
    expect(root.querySelector('.host-usage-value')?.textContent).toBe('81%')
    expect(root.textContent).toContain('The containers take 81% of the memory of the host right now.')
  })

  it('shows a dash for a host without values, and a dash for a share it cannot tell', async () => {
    expect((await mount({ kind: 'cpu' })).textContent?.trim()).toBe('–')
    app?.unmount()
    const root = await mount({ kind: 'cpu', now: null, day: [null, 20] })
    expect(root.querySelector('.host-usage-value')?.textContent).toBe('–')
    expect(root.textContent).toContain('The host does not report how many CPUs it has')
  })

  it('says since when nothing came when the newest value is too old', async () => {
    const root = await mount({ kind: 'memory', now: null, day: [50, null], stale: true, at: 1_800_000_000 })
    expect(root.querySelector('.host-usage-value')?.textContent).toBe('–')
    expect(root.textContent).toContain('No new values have come from this host since')
    expect(root.textContent).not.toContain('does not report')
  })

  it('names the zone of the host in that time when it is not that of the browser', async () => {
    setZoneMode('host')
    const root = await mount({ kind: 'cpu', now: null, day: [50], stale: true, at: 1_800_000_000, zone: { timezone: 'Pacific/Kiritimati' } })
    expect(root.textContent).toContain('Pacific/Kiritimati')
  })
})
