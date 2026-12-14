import { afterEach, describe, expect, it } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, type App, type Component } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import en from '../../locales/en.json'
import UiBadge from './UiBadge.vue'
import UiBox from './UiBox.vue'
import UiButton from './UiButton.vue'
import UiEmpty from './UiEmpty.vue'
import UiFacts from './UiFacts.vue'
import UiFilterBar from './UiFilterBar.vue'
import UiNotice from './UiNotice.vue'
import UiPageHeader from './UiPageHeader.vue'
import UiPath from './UiPath.vue'
import UiSelectField from './UiSelectField.vue'
import UiStat from './UiStat.vue'
import UiTable from './UiTable.vue'
import UiTabs from './UiTabs.vue'
import UiTextField from './UiTextField.vue'

// The components of the design system (D-106): what they render and what screen readers get.

let app: App | undefined
let root: HTMLElement

async function mount(render: () => ReturnType<typeof h>, path = '/'): Promise<HTMLElement> {
  root = document.createElement('div')
  document.body.append(root)
  const stub = { render: () => null }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['/', '/hosts', '/hosts/web-01', '/hosts/web-01/volumes'].map((p) => ({ path: p, component: stub })),
  })
  app = createApp(defineComponent({ render }))
  app.use(router)
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  await router.push(path)
  await router.isReady()
  app.mount(root)
  await nextTick()
  return root
}

afterEach(() => {
  app?.unmount()
  root?.remove()
  app = undefined
})

const comp = (c: unknown) => c as Component

describe('UiButton', () => {
  it('is a button of its kind, busy means disabled', async () => {
    const el = await mount(() => h(comp(UiButton), { variant: 'primary', busy: true }, () => 'Save'))
    const b = el.querySelector('button')!
    expect(b.className).toContain('ui-button-primary')
    expect(b.type).toBe('button')
    expect(b.disabled).toBe(true)
    expect(b.getAttribute('aria-busy')).toBe('true')
    expect(b.textContent).toBe('Save')
  })

  it('is a link with `to`, and named without text', async () => {
    const el = await mount(() => h(comp(UiButton), { to: '/hosts', icon: 'search', label: 'Search' }))
    const a = el.querySelector('a')!
    expect(a.getAttribute('href')).toBe('/hosts')
    expect(a.getAttribute('aria-label')).toBe('Search')
    expect(a.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true')
  })

  it('cannot be followed while busy, even with `to`', async () => {
    const el = await mount(() => h(comp(UiButton), { to: '/hosts', busy: true }, () => 'Hosts'))
    expect(el.querySelector('a')).toBeNull()
    const b = el.querySelector('button')!
    expect(b.disabled).toBe(true)
    expect(b.getAttribute('aria-busy')).toBe('true')
  })

  it('keeps its text as its name, a label only names a button without text', async () => {
    const el = await mount(() => h(comp(UiButton), { icon: 'search', label: 'Search hosts' }, () => 'Search'))
    const b = el.querySelector('button')!
    expect(b.getAttribute('aria-label')).toBeNull()
    expect(b.className).not.toContain('ui-button-icon-only')
  })
})

describe('UiBadge', () => {
  it('shows a symbol and the word', async () => {
    const el = await mount(() => h(comp(UiBadge), { tone: 'warn', label: 'Unhealthy' }))
    const s = el.querySelector('.ui-badge')!
    expect(s.className).toContain('ui-badge-warn')
    expect(s.querySelector('svg')).not.toBeNull()
    expect(s.textContent?.trim()).toBe('Unhealthy')
  })
})

describe('UiNotice', () => {
  it('puts the matter first and the next step beside it', async () => {
    const el = await mount(() =>
      h(comp(UiNotice), { tone: 'error', title: 'backup-run-1 stopped with an error.' }, { default: () => 'See the log.', action: () => h('a', { href: '#' }, 'Open log') }),
    )
    expect(el.querySelector('strong')?.textContent).toBe('backup-run-1 stopped with an error.')
    expect(el.querySelector('.ui-notice-text')?.textContent).toContain('See the log.')
    expect(el.querySelector('.ui-notice-action a')?.textContent).toBe('Open log')
  })
})

describe('UiBox', () => {
  it('has a titled header with actions', async () => {
    const el = await mount(() => h(comp(UiBox), { title: 'System', meta: 'read 1 min ago' }, { default: () => 'body', actions: () => h('button', 'Edit') }))
    expect(el.querySelector('h2')?.textContent?.trim()).toBe('System')
    expect(el.querySelector('.ui-box-meta')?.textContent).toBe('read 1 min ago')
    expect(el.querySelector('.ui-box-actions button')?.textContent).toBe('Edit')
  })
})

describe('UiFacts', () => {
  it('leaves out facts without a value, and takes slots', async () => {
    const facts = [
      { key: 'os', label: 'OS', value: 'Debian 13' },
      { key: 'version', label: 'Version', value: null },
      { key: 'site', label: 'Site' },
      { key: 'docker', label: 'Docker', value: '29.10.2', mono: true },
    ]
    const el = await mount(() => h(comp(UiFacts), { facts }, { site: () => h('a', { href: '#' }, 'home') }))
    expect([...el.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['OS', 'Site', 'Docker'])
    expect(el.querySelector('dd a')?.textContent).toBe('home')
    expect(el.querySelectorAll('dd')[2]?.className).toContain('mono')
  })

  it('does not take names of Object.prototype for slots', async () => {
    const el = await mount(() => h(comp(UiFacts), { facts: [{ key: 'constructor', label: 'Constructor' }] }))
    expect(el.querySelectorAll('dt')).toHaveLength(0)
  })
})

describe('UiPath', () => {
  it('marks only the last part as the current page', async () => {
    const parts = [{ label: 'Hosts', to: '/hosts' }, { label: 'web-01' }, { label: 'Volumes' }]
    const el = await mount(() => h(comp(UiPath), { parts }))
    expect(el.querySelector('nav')?.getAttribute('aria-label')).toBe('Path')
    expect(el.querySelector('a')?.getAttribute('href')).toBe('/hosts')
    expect([...el.querySelectorAll('span')].map((s) => s.getAttribute('aria-current'))).toEqual([null, 'page'])
  })
})

describe('UiPageHeader', () => {
  it('shows the path, the title and the summary', async () => {
    const el = await mount(() =>
      h(
        comp(UiPageHeader),
        { title: 'web-01', variant: 'detail', icon: 'box', path: [{ label: 'Hosts', to: '/hosts' }, { label: 'web-01' }] },
        { default: () => 'Runs as LXC container 114.', status: () => h(comp(UiBadge), { tone: 'ok', label: 'Connected' }) },
      ),
    )
    const nav = el.querySelector('nav')!
    expect(nav.getAttribute('aria-label')).toBe('Path')
    expect(nav.querySelector('a')?.getAttribute('href')).toBe('/hosts')
    expect(nav.querySelector('[aria-current="page"]')?.textContent).toBe('web-01')
    expect(el.querySelector('h1')?.textContent).toBe('web-01')
    expect(el.querySelector('.ui-page-header-summary')?.textContent).toBe('Runs as LXC container 114.')
    expect(el.querySelector('.ui-badge')?.textContent?.trim()).toBe('Connected')
  })
})

describe('UiStat', () => {
  it('shows the number of a total and links to the list', async () => {
    const el = await mount(() => h(comp(UiStat), { icon: 'box', value: '14', of: '15', label: 'containers running', to: '/hosts' }))
    const a = el.querySelector('a')!
    expect(a.getAttribute('href')).toBe('/hosts')
    expect(a.querySelector('.ui-stat-value')?.textContent).toBe('14 / 15')
    expect(a.querySelector('.ui-stat-label')?.textContent).toBe('containers running')
  })
})

describe('UiTable', () => {
  const columns = [
    { key: 'name', label: 'Container' },
    { key: 'image', label: 'Image', mono: true },
    { key: 'size', label: 'Size', align: 'end' as const },
    { key: 'actions', label: 'Actions', hideLabel: true },
  ]
  type Row = { name: string; image: string; size?: string; bad?: boolean }
  const rows: Row[] = [
    { name: 'app', image: 'nginx:1.29', size: '12 MB' },
    { name: 'job', image: 'restic:0.18', bad: true },
  ]

  it('labels every cell for phones, names each row by its first cell and marks rows', async () => {
    const el = await mount(() =>
      h(
        comp(UiTable),
        { columns, rows, rowKey: (r: Row) => r.name, rowTone: (r: Row) => (r.bad ? 'error' : undefined), caption: 'Containers' },
        { 'cell-actions': ({ row }: { row: Row }) => [h('button', `Open ${row.name}`), ' now'] },
      ),
    )
    expect(el.querySelector('caption')?.textContent?.trim()).toBe('Containers')
    expect([...el.querySelectorAll('thead th')].map((t) => t.textContent)).toEqual(['Container', 'Image', 'Size', 'Actions'])
    expect(el.querySelector('thead th:last-child span')?.className).toContain('visually-hidden')
    const second = el.querySelectorAll('tbody tr')[1]!
    expect(second.className).toContain('ui-table-row-error')
    const cells = second.querySelectorAll('th, td')
    expect(cells[0]?.tagName).toBe('TH')
    expect(cells[0]?.getAttribute('scope')).toBe('row')
    expect(cells[1]?.tagName).toBe('TD')
    expect(cells[0]?.getAttribute('data-label')).toBe('Container')
    expect(cells[1]?.className).toContain('mono')
    expect(cells[2]?.textContent?.trim()).toBe('–')
    expect(cells[3]?.hasAttribute('data-label')).toBe(false)
    expect(cells[3]?.textContent).toBe('Open job now')
    // One piece, so that phones put all parts beside the label.
    expect(cells[3]?.children).toHaveLength(1)
    expect(cells[3]?.firstElementChild?.className).toBe('ui-table-value')
  })

  it('says so when it is empty', async () => {
    const el = await mount(() => h(comp(UiTable), { columns, rows: [], rowKey: (r: Row) => r.name, caption: 'Containers', empty: 'No containers yet.' }))
    expect(el.querySelector('tbody td')?.getAttribute('colspan')).toBe('4')
    expect(el.querySelector('tbody td')?.textContent?.trim()).toBe('No containers yet.')
  })
})

describe('UiTabs', () => {
  it('marks the current view', async () => {
    const tabs = [
      { label: 'Containers', to: '/hosts/web-01', count: '15' },
      { label: 'Volumes', to: '/hosts/web-01/volumes', count: '9' },
    ]
    const el = await mount(() => h(comp(UiTabs), { tabs, label: 'Data of the host' }), '/hosts/web-01/volumes')
    const links = el.querySelectorAll('a')
    expect(el.querySelector('nav')?.getAttribute('aria-label')).toBe('Data of the host')
    expect(links[0]?.hasAttribute('aria-current')).toBe(false)
    expect(links[1]?.getAttribute('aria-current')).toBe('page')
    expect(links[1]?.textContent?.replace(/\s+/g, ' ').trim()).toBe('Volumes 9')
  })
})

describe('UiTextField and UiSelectField', () => {
  it('tie label, hint and error to the control and pass the value both ways', async () => {
    const text = ref('a')
    const pick = ref('name')
    const el = await mount(() =>
      h('div', [
        h(comp(UiTextField), { label: 'Name', hint: 'Lowercase letters.', error: 'Taken.', modelValue: text.value, 'onUpdate:modelValue': (v: string) => (text.value = v) }),
        h(comp(UiSelectField), {
          label: 'Sort by',
          options: [
            { value: 'name', label: 'Name' },
            { value: 'state', label: 'State' },
          ],
          modelValue: pick.value,
          'onUpdate:modelValue': (v: string) => (pick.value = v),
        }),
      ]),
    )
    const input = el.querySelector('input')!
    const label = el.querySelector(`label[for="${input.id}"]`)
    expect(label?.textContent).toBe('Name')
    const described = input.getAttribute('aria-describedby')!.split(' ')
    expect(described.map((id) => el.querySelector(`[id="${id}"]`)?.textContent?.trim())).toEqual(['Lowercase letters.', 'Taken.'])
    expect(input.getAttribute('aria-invalid')).toBe('true')
    input.value = 'web-01'
    input.dispatchEvent(new Event('input'))
    expect(text.value).toBe('web-01')

    const select = el.querySelector('select')!
    expect(el.querySelector(`label[for="${select.id}"]`)?.textContent).toBe('Sort by')
    select.value = 'state'
    select.dispatchEvent(new Event('change'))
    expect(pick.value).toBe('state')
  })

  it('give class and style to the field and other attributes to the control, but keep their own id', async () => {
    const typed: string[] = []
    const el = await mount(() =>
      h(comp(UiTextField), {
        label: 'Site',
        class: 'wide',
        list: 'sites',
        inputmode: 'numeric',
        id: 'not-this',
        onInput: (e: Event) => typed.push((e.target as HTMLInputElement).value),
      }),
    )
    const input = el.querySelector('input')!
    expect(el.querySelector('.ui-field')?.className).toContain('wide')
    expect(input.className).not.toContain('wide')
    expect(input.getAttribute('list')).toBe('sites')
    expect(input.getAttribute('inputmode')).toBe('numeric')
    expect(input.id).not.toBe('not-this')
    input.value = 'home'
    input.dispatchEvent(new Event('input'))
    expect(typed).toEqual(['home'])
  })

  it('trim the value with v-model.trim, as a native input does', async () => {
    const values: string[] = []
    const el = await mount(() =>
      h(comp(UiTextField), { label: 'Name', modelValue: '', modelModifiers: { trim: true }, 'onUpdate:modelValue': (v: string) => values.push(v) }),
    )
    const input = el.querySelector('input')!
    input.value = '  web-01 '
    input.dispatchEvent(new Event('input'))
    expect(values).toEqual(['web-01'])
  })
})

describe('UiEmpty and UiFilterBar', () => {
  it('render their parts', async () => {
    const el = await mount(() =>
      h('div', [
        h(comp(UiEmpty), { icon: 'server', title: 'No agents yet' }, { default: () => 'An agent reports what runs on a host.', action: () => h('button', 'Add agent') }),
        h(comp(UiFilterBar), null, { default: () => h('span', 'filter'), end: () => h('button', 'Reset') }),
      ]),
    )
    expect(el.querySelector('.ui-empty h2')?.textContent?.trim()).toBe('No agents yet')
    expect(el.querySelector('.ui-empty-action button')?.textContent).toBe('Add agent')
    expect(el.querySelector('.ui-filter-bar-end button')?.textContent).toBe('Reset')
    expect(el.querySelector('.ui-filter-bar')?.className).not.toContain('ui-filter-bar-inset')
  })

  it('give the filter bar its own space at the top of a box', async () => {
    const el = await mount(() => h(comp(UiFilterBar), { inset: true }, { default: () => h('span', 'filter') }))
    expect(el.querySelector('.ui-filter-bar')?.className).toContain('ui-filter-bar-inset')
  })
})
