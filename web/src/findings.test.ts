import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import FindingList from './components/FindingList.vue'
import { containerOf, entryOf, findingLink, findingsOf, findingText, getFindings, hideable, sameEntry, worst, type Finding } from './findings'
import { messageCompiler } from './i18n'
import de from './locales/de.json'
import en from './locales/en.json'

// Stage A4.3.2, D-118, D-122: what can be hidden, where a finding links to, the texts with all
// their parameters, and the dialog that asks for a reason before it writes anything.

const f = (x: Partial<Finding>): Finding => ({
  agent: 'nas', code: 'container.privileged', level: 'warning', kind: 'container', object: 'web-1', params: {},
  first_seen: '2026-12-15T10:00:00Z', last_seen: '2026-12-15T10:00:00Z', ...x,
})

const json = (status: number, body: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

afterEach(() => vi.unstubAllGlobals())

// D-161: the server names at most 20 places of a file, so 20 further ones are "at least 20".
it.each([['en', 'at least 20 more places', 'and 3 more places'], ['de', 'mindestens 20 weitere', 'und 3 weitere']] as const)('says in %s when a file has more places than the server names', (locale, most, few) => {
  const i18n = createI18n({ legacy: false, locale, messageCompiler, messages: { en, de } })
  const text = (more: number) => i18n.global.t('findings.codes.repo.secret.text', { file: 'a', line: 1, rule: 'r', more })
  expect(text(20)).toContain(most)
  expect(text(3)).toContain(few)
  expect(text(0)).not.toContain('0')
})

describe('helpers', () => {
  it('finds the container that hides a finding, as the server does', () => {
    expect(containerOf(f({}))).toBe('web-1')
    expect(containerOf(f({ kind: 'route', object: 'a.example.org', params: { container: 'app-1', proxy: 'traefik' } }))).toBe('app-1')
    expect(containerOf(f({ kind: 'route', object: 'a.example.org', params: { container: '', proxy: 'traefik' } }))).toBe('traefik')
    expect(containerOf(f({ kind: 'network', object: 'shop_web' }))).toBe('')
  })

  it('hides findings of containers, routes and networks, never those of a host or the settings', () => {
    expect(hideable(f({}))).toBe(true)
    expect(hideable(f({ kind: 'network', object: 'shop_web' }))).toBe(true)
    expect(hideable(f({ kind: 'volume', object: 'spare', code: 'volume.orphaned' }))).toBe(true)
    expect(hideable(f({ kind: 'host', object: 'nas', code: 'stacks.no-dir' }))).toBe(false)
    expect(hideable(f({ kind: 'host', object: 'nas', code: 'host.clock-skew' }))).toBe(false)
    expect(hideable(f({ agent: '', kind: 'machine', object: 'pve1', code: 'machine.duplicate' }))).toBe(false)
    // A file of the host's folder is hidden by its path; one outside every host's folder in the global file (D-161).
    expect(hideable(f({ kind: 'file', object: 'wiki/.env', code: 'repo.secret' }))).toBe(true)
    expect(hideable(f({ agent: '', kind: 'file', object: 'notes/old.txt', code: 'repo.secret' }))).toBe(false)
  })

  it('knows which findings share one entry and one reason', () => {
    const route = f({ kind: 'route', object: 'a.example.org', params: { container: 'web-1' } })
    expect(sameEntry(f({}), route)).toBe(true)
    expect(sameEntry(f({}), f({ object: 'web-2' }))).toBe(false)
    expect(sameEntry(f({}), f({ agent: 'other' }))).toBe(false)
    expect(sameEntry(f({ kind: 'network', object: 'n' }), f({ kind: 'network', object: 'n', code: 'network.size' }))).toBe(true)
    expect(sameEntry(f({ kind: 'network', object: 'web-1' }), f({}))).toBe(false)
    // A volume has an entry of its own, also with the name of a network or a container (D-159).
    expect(sameEntry(f({ kind: 'volume', object: 'n' }), f({ kind: 'volume', object: 'n', code: 'volume.project-gone' }))).toBe(true)
    expect(sameEntry(f({ kind: 'volume', object: 'n' }), f({ kind: 'network', object: 'n' }))).toBe(false)
    expect(sameEntry(f({ kind: 'volume', object: 'web-1' }), f({}))).toBe(false)
    expect(entryOf(f({ kind: 'volume', object: 'spare' }))).toBe('spare')
    expect(entryOf(f({ kind: 'file', object: 'wiki/app.yml', code: 'repo.secret' }))).toBe('wiki/app.yml')
    expect(sameEntry(f({ kind: 'file', object: 'wiki/a' }), f({ kind: 'file', object: 'wiki/b' }))).toBe(false)
    expect(entryOf(f({ kind: 'route', object: 'a.example.org', params: { container: 'app-1' } }))).toBe('app-1')
  })

  it('links to the page of the object', () => {
    expect(findingLink(f({ object: 'web 1' }))).toBe('/hosts/nas/containers/web%201')
    expect(findingLink(f({ kind: 'network' }))).toBe('/hosts/nas/networks')
    expect(findingLink(f({ kind: 'volume', object: 'spare' }))).toBe('/hosts/nas/volumes')
    expect(findingsOf('nas', 'socket.*')).toEqual({ path: '/findings', query: { host: 'nas', code: 'socket.*' } })
    expect(findingLink(f({ kind: 'route' }))).toBe('/hosts/nas/routes')
    expect(findingLink(f({ agent: '', kind: 'host', object: 'nas' }))).toBe('/hosts/nas')
    expect(findingLink(f({ agent: '', kind: 'machine', object: 'pve1' }))).toBe('/machines/pve1')
    expect(findingLink(f({ kind: 'file', object: 'my wiki/conf/app.yml' }))).toBe('/hosts/nas/stacks/my%20wiki')
    expect(findingLink(f({ kind: 'file', object: 'rosdock.yml' }))).toBeUndefined()
    expect(findingLink(f({ agent: '', kind: 'file', object: 'notes/a.txt' }))).toBeUndefined()
  })

  it('takes the highest level per object, without hidden ones and other kinds', () => {
    const m = worst(
      [
        f({ kind: 'network', object: 'a', level: 'info' }),
        f({ kind: 'network', object: 'a', level: 'error', code: 'network.overlap' }),
        f({ kind: 'network', object: 'a', level: 'warning', code: 'network.size' }),
        f({ kind: 'network', object: 'b', level: 'error', hidden: { by: 'agent', reason: 'x' } }),
        f({ object: 'c', level: 'error' }),
      ],
      'network',
    )
    expect([...m]).toEqual([['a', 'error']])
  })

  it('shows a code it does not know by its name', () => {
    const t = (k: string) => k
    const te = () => false
    expect(findingText(f({ code: 'future.code' }), 'title', t, te)).toBe('future.code')
    expect(findingText(f({ code: 'future.code' }), 'text', t, te)).toBe('')
  })

  it('sends only the filters that are set', async () => {
    const urls: string[] = []
    vi.stubGlobal('fetch', (url: string) => {
      urls.push(url)
      return Promise.resolve(json(200, { findings: [], hidden: [], counts: {}, hosts: [], sites: [], codes: [] }))
    })
    await getFindings({ level: 'error', host: '', site: 'Keller & Dach' })
    await getFindings()
    expect(urls).toEqual(['/api/findings?level=error&site=Keller+%26+Dach', '/api/findings'])
  })
})

describe('FindingList', () => {
  let app: App
  let root: HTMLElement
  let requests: { url: string; body?: unknown }[]

  async function settle() {
    for (let i = 0; i < 4; i++) {
      await new Promise((r) => setTimeout(r, 0))
      await nextTick()
    }
  }

  async function mount(items: Finding[], hidden: Finding[] = [], changed = () => {}) {
    requests = []
    vi.stubGlobal('fetch', (url: string, init: RequestInit = {}) => {
      if (url === '/api/tasks') {
        const page = { tasks: [], problems: [], today: '2026-12-20', max: 2000 }
        return Promise.resolve(new Response(JSON.stringify(page), { status: 200, headers: { 'Content-Type': 'application/json' } }))
      }
      requests.push({ url, body: init.body === undefined ? undefined : JSON.parse(init.body as string) })
      return Promise.resolve(new Response(null, { status: 204 }))
    })
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:p(.*)*', component: { render: () => null } }] })
    await router.push('/')
    root = document.createElement('div')
    document.body.append(root)
    app = createApp({ render: () => h(FindingList, { items, hidden, withHost: true, onChanged: changed }) })
    app.use(router)
    app.use(createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } }))
    app.mount(root)
    await settle()
  }

  afterEach(() => {
    app.unmount()
    root.remove()
  })

  const button = (label: string) => {
    const b = [...root.querySelectorAll('button')].find((x) => x.textContent?.trim() === label)
    if (!b) throw new Error(`no button ${label}`)
    return b
  }

  it('fills the texts with all parameters and shows a suggestion', async () => {
    await mount([
      f({
        kind: 'network', object: 'shop_web', level: 'error', code: 'network.forbidden',
        params: { subnet: '172.17.5.0/24', forbidden: '172.17.0.0/16', suggest: '172.20.5.0/24' },
      }),
    ])
    const text = root.textContent ?? ''
    expect(text).toContain('172.17.5.0/24')
    expect(text).toContain('172.20.5.0/24')
    expect(text).toContain('Network shop_web')
    expect(text).not.toContain('findings.codes')
    expect(root.querySelector('h3')?.textContent?.trim()).not.toBe('network.forbidden')
  })

  it('asks for a reason, offers the reason of the entry and sends the finding', async () => {
    const changed = vi.fn()
    const earlier = f({ code: 'container.no-compose', level: 'info', hidden: { by: 'agent', reason: 'built by hand' } })
    await mount([f({})], [earlier], changed)
    button('Hide').click()
    await settle()
    const area = root.querySelector('textarea')!
    expect(area.value).toBe('built by hand')
    expect(root.textContent).toContain('one reason applies to all hidden findings of web-1'.replace('one', 'One'))

    area.value = '   '
    area.dispatchEvent(new Event('input'))
    root.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(requests).toHaveLength(0)
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('without a reason')

    area.value = 'only in the LAN'
    area.dispatchEvent(new Event('input'))
    root.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(requests).toEqual([
      { url: '/api/hosts/nas/findings/hide', body: { code: 'container.privileged', kind: 'container', object: 'web-1', reason: 'only in the LAN' } },
    ])
    expect(changed).toHaveBeenCalled()
  })

  it('shows again only what the file of the host hides', async () => {
    await mount([
      f({ hidden: { by: 'agent', reason: 'on purpose' } }),
      f({ object: 'web-2', hidden: { by: 'label', reason: '<b>by label</b>' } }),
    ])
    expect(root.querySelectorAll('.finding-list button')).toHaveLength(1)
    expect(root.querySelector('b')).toBeNull()
    expect(root.textContent).toContain('<b>by label</b>')
    button('Show again').click()
    await settle()
    expect(requests).toEqual([{ url: '/api/hosts/nas/findings/show', body: { code: 'container.privileged', kind: 'container', object: 'web-1' } }])
  })

  it('offers no hiding for findings of a host or of the settings', async () => {
    await mount([
      f({ kind: 'host', object: 'nas', code: 'host.clock-skew', params: { seconds: '400' } }),
      f({ agent: '', kind: 'machine', object: 'pve1', code: 'machine.unknown', params: { agent: 'nas', machine: 'pve1' } }),
    ])
    expect(root.querySelectorAll('.finding-list button')).toHaveLength(0)
    expect(root.textContent).toContain('Settings of all hosts')
  })
})
