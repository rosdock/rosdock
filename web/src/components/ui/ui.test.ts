import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, type App, type Component } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { paths } from '../../icons'
import en from '../../locales/en.json'
import UiBadge from './UiBadge.vue'
import UiBox from './UiBox.vue'
import UiButton from './UiButton.vue'
import UiCheck from './UiCheck.vue'
import UiCheckGroup from './UiCheckGroup.vue'
import UiChip from './UiChip.vue'
import UiCode from './UiCode.vue'
import UiCodeField from './UiCodeField.vue'
import UiCommandDialog, { type CommandDialogHandle } from './UiCommandDialog.vue'
import UiDetails from './UiDetails.vue'
import UiDialog, { type DialogHandle } from './UiDialog.vue'
import UiEmpty from './UiEmpty.vue'
import UiExternalLink from './UiExternalLink.vue'
import UiFacts from './UiFacts.vue'
import UiFilterBar from './UiFilterBar.vue'
import UiIconButton from './UiIconButton.vue'
import UiLegend from './UiLegend.vue'
import UiNotice from './UiNotice.vue'
import UiPageHeader from './UiPageHeader.vue'
import UiPath from './UiPath.vue'
import UiRing from './UiRing.vue'
import UiSelectField from './UiSelectField.vue'
import UiStat from './UiStat.vue'
import UiSwitch from './UiSwitch.vue'
import UiTable from './UiTable.vue'
import UiTabs from './UiTabs.vue'
import UiTextArea from './UiTextArea.vue'
import UiTextField from './UiTextField.vue'
import UiTip from './UiTip.vue'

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

describe('UiExternalLink', () => {
  it('opens in a new tab without a referrer and says so', async () => {
    const el = await mount(() => h(comp(UiExternalLink), { href: 'https://github.com/a/b/releases', newTab: 'opens in a new tab' }, () => 'Changelog'))
    const a = el.querySelector('a')!
    expect(a.getAttribute('target')).toBe('_blank')
    expect(a.getAttribute('rel')).toBe('noopener noreferrer')
    expect(a.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(a.textContent).toContain('(opens in a new tab)')
  })

  it('links nothing but http and https', async () => {
    for (const href of ['javascript:alert(1)', 'data:text/html,x', '//evil.example', 'https://a.example/x y']) {
      const el = await mount(() => h(comp(UiExternalLink), { href, newTab: 'new tab' }, () => 'Changelog'))
      expect(el.querySelector('a')).toBeNull()
      expect(el.textContent).toBe('Changelog')
      app?.unmount()
      app = undefined
      root.remove()
    }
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

  it('takes a title that is more than text', async () => {
    const el = await mount(() => h(comp(UiBox), { level: 3 }, { title: () => h('a', { href: '/hosts' }, 'web-01'), default: () => 'body' }))
    expect(el.querySelector('h3 a')?.textContent).toBe('web-01')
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

describe('UiTable in groups', () => {
  type Row = { name: string; stack: string }
  const rows: Row[] = [
    { name: 'web', stack: 'blog' },
    { name: 'db', stack: 'blog' },
    { name: 'tool', stack: '' },
  ]

  it('puts the rows of a group under a heading across the table', async () => {
    const el = await mount(() =>
      h(
        comp(UiTable),
        { columns: [{ key: 'name', label: 'Container' }, { key: 'stack', label: 'Stack' }], rows, rowKey: (r: Row) => r.name, caption: 'Containers', group: (r: Row) => r.stack },
        { group: ({ value, rows: rs }: { value: unknown; rows?: Row[] }) => `${String(value) || 'none'} (${rs?.length ?? 0})` },
      ),
    )
    const bodies = el.querySelectorAll('tbody')
    expect(bodies).toHaveLength(2)
    const heads = [...el.querySelectorAll('th[scope="rowgroup"]')]
    expect(heads.map((x) => x.textContent?.trim())).toEqual(['blog (2)', 'none (1)'])
    expect(heads[0]?.getAttribute('colspan')).toBe('2')
    expect([...bodies[0]!.querySelectorAll('th[scope="row"]')].map((x) => x.textContent?.trim())).toEqual(['web', 'db'])
  })

  it('folds the rows of a group away and back, named by the group', async () => {
    const el = await mount(() =>
      h(comp(UiTable), {
        columns: [{ key: 'name', label: 'Container' }],
        rows,
        rowKey: (r: Row) => r.name,
        caption: 'Containers',
        group: (r: Row) => r.stack,
        groupLabel: (r: Row) => r.stack || 'no stack',
      }),
    )
    const names = () => [...el.querySelectorAll('th[scope="row"]')].map((x) => x.textContent?.trim())
    const [blog, none] = [...el.querySelectorAll<HTMLButtonElement>('.ui-table-fold')]
    expect(blog?.getAttribute('aria-label')).toContain('blog')
    expect(none?.getAttribute('aria-label')).toContain('no stack')
    expect(blog?.getAttribute('aria-expanded')).toBe('true')
    blog?.click()
    await nextTick()
    expect(blog?.getAttribute('aria-expanded')).toBe('false')
    expect(names()).toEqual(['tool'])
    blog?.click()
    await nextTick()
    expect(names()).toEqual(['web', 'db', 'tool'])
  })

  it('has no headings without group', async () => {
    const el = await mount(() => h(comp(UiTable), { columns: [{ key: 'name', label: 'Container' }], rows, rowKey: (r: Row) => r.name, caption: 'Containers' }))
    expect(el.querySelectorAll('tbody')).toHaveLength(1)
    expect(el.querySelector('th[scope="rowgroup"]')).toBeNull()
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

  it('gives fixed columns their widths, and none without fixed', async () => {
    const sized = [
      { key: 'name', label: 'Container', wrap: true },
      { key: 'image', label: 'Image', width: '28%' },
      { key: 'size', label: 'Size', width: '9.5rem' },
    ]
    const el = await mount(() =>
      h('div', [
        h(comp(UiTable), { columns: sized, rows, rowKey: (r: Row) => r.name, caption: 'Fixed', fixed: true }),
        h(comp(UiTable), { columns: sized, rows, rowKey: (r: Row) => r.name, caption: 'Free' }),
      ]),
    )
    const [fixed, free] = [...el.querySelectorAll('table')]
    expect(fixed?.className).toContain('ui-table-fixed')
    expect([...fixed!.querySelectorAll<HTMLElement>('thead th')].map((t) => t.style.width)).toEqual(['', '28%', '9.5rem'])
    expect(free?.className).not.toContain('ui-table-fixed')
    expect([...free!.querySelectorAll('thead th')].some((t) => t.hasAttribute('style'))).toBe(false)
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

  it('shows a state with symbol and word in place of a count', async () => {
    const tabs = [{ label: 'Routes', to: '/hosts/web-01/routes', count: '3', state: { tone: 'error' as const, icon: 'unlock' as const, label: '1 open' } }]
    const el = await mount(() => h(comp(UiTabs), { tabs, label: 'Data of the host' }), '/hosts/web-01')
    const link = el.querySelector('a')
    expect(link?.textContent?.replace(/\s+/g, ' ').trim()).toBe('Routes 1 open')
    expect(link?.querySelector('.ui-tab-count')).toBeNull()
    expect(link?.querySelector('svg')).not.toBeNull()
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
            { value: 'de', label: 'Deutsch', lang: 'de' },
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
    expect([...select.options].map((o) => o.getAttribute('lang'))).toEqual([null, null, 'de'])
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

  it('gives a page that is only an empty state its h1', async () => {
    const el = await mount(() => h(comp(UiEmpty), { icon: 'search', title: 'Page not found', level: 1 }))
    expect(el.querySelector('.ui-empty h1')?.textContent?.trim()).toBe('Page not found')
    expect(el.querySelector('.ui-empty h2')).toBeNull()
  })

  it('give the filter bar its own space at the top of a box', async () => {
    const el = await mount(() => h(comp(UiFilterBar), { inset: true }, { default: () => h('span', 'filter') }))
    expect(el.querySelector('.ui-filter-bar')?.className).toContain('ui-filter-bar-inset')
  })
})

describe('UiCheck and UiCheckGroup', () => {
  it('keep a list of the chosen values, tie label and hint to the box and group them under a legend', async () => {
    const chosen = ref(['web'])
    const el = await mount(() =>
      h(comp(UiCheckGroup), { label: 'Networks for', inline: true }, () =>
        ['web', 'db'].map((v) =>
          h(comp(UiCheck), { value: v, label: v, hint: v === 'db' ? 'The database.' : undefined, modelValue: chosen.value, 'onUpdate:modelValue': (x: string[]) => (chosen.value = x) }),
        ),
      ),
    )
    expect(el.querySelector('fieldset legend')?.textContent?.trim()).toBe('Networks for')
    const [web, db] = [...el.querySelectorAll('input')] as [HTMLInputElement, HTMLInputElement]
    expect(web.type).toBe('checkbox')
    expect(web.checked).toBe(true)
    expect(db.checked).toBe(false)
    expect(el.querySelector(`label[for="${db.id}"]`)?.textContent).toBe('db')
    expect(el.querySelector(`[id="${db.getAttribute('aria-describedby')}"]`)?.textContent?.trim()).toBe('The database.')
    db.checked = true
    db.dispatchEvent(new Event('change'))
    await nextTick()
    expect(chosen.value).toEqual(['web', 'db'])
    web.checked = false
    web.dispatchEvent(new Event('change'))
    await nextTick()
    expect(chosen.value).toEqual(['db'])
  })

  it('take yes or no without a value, and the value of the chosen radio', async () => {
    const on = ref(false)
    const scope = ref('host')
    const el = await mount(() =>
      h('div', [
        h(comp(UiCheck), { label: 'Notify', modelValue: on.value, 'onUpdate:modelValue': (x: boolean) => (on.value = x) }),
        ...['host', 'all'].map((v) =>
          h(comp(UiCheck), { type: 'radio', name: 'scope', value: v, label: v, modelValue: scope.value, 'onUpdate:modelValue': (x: string) => (scope.value = x) }),
        ),
      ]),
    )
    const [box, host, all] = [...el.querySelectorAll('input')] as [HTMLInputElement, HTMLInputElement, HTMLInputElement]
    box.checked = true
    box.dispatchEvent(new Event('change'))
    expect(on.value).toBe(true)
    expect(host.checked).toBe(true)
    expect(all.type).toBe('radio')
    all.checked = true
    all.dispatchEvent(new Event('change'))
    await nextTick()
    expect(scope.value).toBe('all')
    expect(host.checked).toBe(false)
  })
})

describe('UiSwitch', () => {
  it('is a checkbox with the role of a switch, named by its label, with its hint and its tip', async () => {
    const on = ref(false)
    const el = await mount(() =>
      h(comp(UiSwitch), { label: 'Read labels', hint: 'Off, sleepers count as stopped.', tip: on.value ? 'Turn off' : 'Turn on', modelValue: on.value, 'onUpdate:modelValue': (x: boolean) => (on.value = x) }),
    )
    const box = el.querySelector('input') as HTMLInputElement
    expect(box.type).toBe('checkbox')
    expect(box.getAttribute('role')).toBe('switch')
    expect(el.querySelector(`label[for="${box.id}"]`)?.textContent).toBe('Read labels')
    expect(el.querySelector(`[id="${box.getAttribute('aria-describedby')}"]`)?.textContent?.trim()).toBe('Off, sleepers count as stopped.')
    expect(el.querySelector('.ui-tip-bubble')?.textContent).toBe('Turn on')
    box.checked = true
    box.dispatchEvent(new Event('change'))
    await nextTick()
    expect(on.value).toBe(true)
    expect(el.querySelector('.ui-tip-bubble')?.textContent).toBe('Turn off')
  })
})

describe('UiChip', () => {
  it('fills with the colour of its network, only draws the border when planned, and is a button on request', async () => {
    const el = await mount(() =>
      h('div', [
        h(comp(UiChip), { label: 'nextcloud_web', color: 'rgb(46, 134, 171)', textColor: 'rgb(255, 255, 255)' }),
        h(comp(UiChip), { label: 'paperless_web', color: 'rgb(46, 134, 171)', planned: true }),
        h(comp(UiChip), { label: 'proxy', button: true }),
      ]),
    )
    const [filled, planned, button] = [...el.querySelectorAll<HTMLElement>('.ui-chip')] as [HTMLElement, HTMLElement, HTMLElement]
    expect(filled.tagName).toBe('SPAN')
    expect(filled.style.background).toContain('rgb(46, 134, 171)')
    expect(filled.style.color).toBe('rgb(255, 255, 255)')
    expect(planned.className).toContain('ui-chip-planned')
    expect(planned.style.background).toBe('')
    expect(planned.style.borderColor).toBe('rgb(46, 134, 171)')
    expect(button.tagName).toBe('BUTTON')
    expect(button.getAttribute('type')).toBe('button')
  })
})

describe('UiCode', () => {
  it('copies its text and says so, also to screen readers', async () => {
    const copied: string[] = []
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: (t: string) => Promise.resolve(void copied.push(t)) } })
    try {
      const el = await mount(() => h(comp(UiCode), { code: 'docker network connect a b', copyLabel: 'Copy commands', copiedLabel: 'Copied' }))
      expect(el.querySelector('pre')?.textContent).toBe('docker network connect a b')
      expect(el.querySelector('pre')?.getAttribute('tabindex')).toBe('0')
      // Not the main action: a symbol in the corner of the box, named for screen readers.
      const button = el.querySelector<HTMLButtonElement>('.ui-code-copy button')!
      expect(button.getAttribute('aria-label')).toBe('Copy commands')
      button.click()
      await vi.waitFor(() => expect(el.querySelector('.ui-code-copy button')?.getAttribute('aria-label')).toBe('Copied'))
      expect(copied).toEqual(['docker network connect a b'])
      expect(el.querySelector('[aria-live]')?.textContent).toBe('Copied')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('shows the main action as a button with its text', async () => {
    const el = await mount(() => h(comp(UiCode), { code: 'docker run x', copyLabel: 'Copy commands', copiedLabel: 'Copied', primary: true }))
    expect(el.querySelector('.ui-code-copy')).toBeNull()
    expect(el.querySelector('.ui-code-actions button')?.textContent?.trim()).toBe('Copy commands')
  })
})

describe('UiCommandDialog', () => {
  it('copies the command as it opens and says where to paste it', async () => {
    const copied: string[] = []
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: (t: string) => Promise.resolve(void copied.push(t)) } })
    try {
      const dialog = ref<CommandDialogHandle>()
      const el = await mount(() => h(comp(UiCommandDialog), { ref: dialog }))
      await dialog.value?.open({ title: 'Update stack web', command: "cd '/opt/web' && docker compose up -d", copied: 'Paste it on web-01.', text: 'Pulls and restarts.' })
      await nextTick()
      expect(el.querySelector('dialog')?.open).toBe(true)
      expect(el.querySelector('.ui-dialog-title')?.textContent?.trim()).toBe('Update stack web')
      expect(copied).toEqual(["cd '/opt/web' && docker compose up -d"])
      expect(el.querySelector('[role="status"]')?.textContent?.trim()).toBe('Paste it on web-01.')
      expect(el.querySelector('pre')?.textContent).toBe("cd '/opt/web' && docker compose up -d")
      expect(el.textContent).toContain('Pulls and restarts.')
      expect(el.querySelector('.ui-notice-warn')).toBeNull()
      await dialog.value?.open({ title: 'Update x', command: './update.sh', copied: 'Paste it.', warning: 'Read it first.' })
      await nextTick()
      expect(el.querySelector('.ui-notice-warn')?.textContent?.trim()).toBe('Read it first.')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('copies what to paste there before it opens a way to the host (D-145)', async () => {
    const done: string[] = []
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: (t: string) => Promise.resolve(void done.push(t)) } })
    const opened = vi.spyOn(window, 'open').mockImplementation((url, target, features) => {
      done.push(`${String(url)} ${target} ${features}`)
      return null
    })
    try {
      const dialog = ref<CommandDialogHandle>()
      const el = await mount(() => h(comp(UiCommandDialog), { ref: dialog }))
      await dialog.value?.open({
        title: 'Update',
        command: 'ssh root@nas "docker compose up -d"',
        copied: 'Paste it here.',
        connect: { intro: 'Or connect first:', ways: [{ label: 'Open web page', icon: 'external', href: 'https://mesh.example.org/', newTab: true }], command: 'docker compose up -d', copied: 'Paste it there.', hint: 'Nothing opens?' },
      })
      await nextTick()
      expect(el.textContent).toContain('Nothing opens?')
      ;[...el.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'Open web page')?.click()
      await new Promise((r) => setTimeout(r))
      expect(done).toEqual(['ssh root@nas "docker compose up -d"', 'docker compose up -d', 'https://mesh.example.org/ _blank noopener,noreferrer'])
      expect(el.querySelector('pre')?.textContent).toBe('docker compose up -d')
      expect(el.querySelector('[role="status"]')?.textContent?.trim()).toBe('Paste it there.')
    } finally {
      opened.mockRestore()
      vi.unstubAllGlobals()
    }
  })

  it('says to copy by hand where the browser does not allow it', async () => {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: () => Promise.reject(new Error('denied')) } })
    try {
      const dialog = ref<CommandDialogHandle>()
      const el = await mount(() => h(comp(UiCommandDialog), { ref: dialog }))
      await dialog.value?.open({ title: 'Update', command: 'docker compose up -d', copied: 'Copied.' })
      await nextTick()
      expect(el.querySelector('[role="status"]')?.textContent?.trim()).toBe(en.common.copyFailed)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('UiLegend, UiDetails and UiBox as a part', () => {
  it('render their parts', async () => {
    const el = await mount(() =>
      h('div', [
        h(comp(UiLegend), { items: [{ key: 'used', label: 'Used' }] }, { swatch: ({ item }: { item: { key: string } }) => h('i', { class: `sample-${item.key}` }) }),
        h(comp(UiDetails), { summary: '2 containers still connected' }, () => 'web-1, db-1'),
        h(comp(UiBox), { title: 'Hub networks', part: true }, () => 'rows'),
      ]),
    )
    expect(el.querySelector('.ui-legend')?.getAttribute('aria-label')).toBe('Legend')
    expect(el.querySelector('.ui-legend-swatch')?.getAttribute('aria-hidden')).toBe('true')
    expect(el.querySelector('.ui-legend-item .sample-used')).not.toBeNull()
    expect(el.querySelector('.ui-legend-item')?.textContent?.trim()).toBe('Used')
    expect(el.querySelector('details summary')?.textContent?.trim()).toBe('2 containers still connected')
    expect(el.querySelector('.ui-box')?.className).toContain('ui-box-part')
  })
})

describe('UiTextArea', () => {
  it('ties label, hint and error to the box and passes the value both ways', async () => {
    const text = ref('http://a')
    const el = await mount(() =>
      h(comp(UiTextArea), { label: 'Addresses', hint: 'One per line.', error: 'Missing.', mono: true, rows: 4, class: 'wide', modelValue: text.value, 'onUpdate:modelValue': (v: string) => (text.value = v) }),
    )
    const box = el.querySelector('textarea')!
    expect(el.querySelector(`label[for="${box.id}"]`)?.textContent).toBe('Addresses')
    const described = box.getAttribute('aria-describedby')!.split(' ')
    expect(described.map((id) => el.querySelector(`[id="${id}"]`)?.textContent?.trim())).toEqual(['One per line.', 'Missing.'])
    expect(box.getAttribute('aria-invalid')).toBe('true')
    expect(box.getAttribute('rows')).toBe('4')
    expect(box.className).toContain('mono')
    expect(box.className).not.toContain('wide')
    expect(box.value).toBe('http://a')
    box.value = 'http://a\nhttp://b'
    box.dispatchEvent(new Event('input'))
    expect(text.value).toBe('http://a\nhttp://b')
  })
})

describe('UiDialog', () => {
  it('opens as a modal named by its title, and leaves closing to the page', async () => {
    const dialog = ref<DialogHandle>()
    const closed: string[] = []
    const el = await mount(() =>
      h(
        comp(UiDialog),
        { ref: dialog, title: 'Create agent', onClose: () => closed.push('close') },
        { default: () => h('p', 'Body'), actions: () => h('button', { type: 'submit', form: 'f' }, 'Create') },
      ),
    )
    const node = el.querySelector('dialog')!
    expect(node.open).toBe(false)
    dialog.value?.open()
    expect(node.open).toBe(true)
    const title = el.querySelector(`[id="${node.getAttribute('aria-labelledby')}"]`)
    expect(title?.tagName).toBe('H2')
    expect(title?.textContent?.trim()).toBe('Create agent')
    expect(el.querySelector('.ui-dialog-body')?.textContent).toBe('Body')
    expect(el.querySelector('.ui-dialog-actions button')?.textContent).toBe('Create')
    const close = el.querySelector<HTMLButtonElement>('.ui-dialog-head button')!
    expect(close.getAttribute('aria-label')).toBe('Close')
    close.click()
    node.dispatchEvent(new Event('cancel', { cancelable: true }))
    expect(closed).toEqual(['close', 'close'])
    expect(node.open).toBe(true)
    dialog.value?.close()
    expect(node.open).toBe(false)
  })

  it('has no foot without actions', async () => {
    const el = await mount(() => h(comp(UiDialog), { title: 'Invite' }, () => 'Body'))
    expect(el.querySelector('.ui-dialog-actions')).toBeNull()
  })
})

describe('UiIconButton', () => {
  it('has its text as name and as hint, not twice as a tooltip of the browser', async () => {
    const onClick = vi.fn()
    const el = await mount(() => h(comp(UiIconButton), { icon: 'refresh', label: 'Check now', onClick }))
    const b = el.querySelector('button')
    expect(b?.getAttribute('aria-label')).toBe('Check now')
    expect(b?.hasAttribute('title')).toBe(false)
    expect(b?.textContent?.trim()).toBe('')
    expect(el.querySelector('.ui-tip-bubble')?.textContent).toBe('Check now')
    expect(el.querySelectorAll('[tabindex]')).toHaveLength(0)
    b?.click()
    expect(onClick).toHaveBeenCalledOnce()
  })

  it('is disabled and busy while it runs', async () => {
    const el = await mount(() => h(comp(UiIconButton), { icon: 'refresh', label: 'Check now', busy: true }))
    expect(el.querySelector('button')?.disabled).toBe(true)
    expect(el.querySelector('button')?.getAttribute('aria-busy')).toBe('true')
  })
})

describe('UiButton while it runs', () => {
  it('shows the turning arrow instead of its symbol, and the symbol again afterwards', async () => {
    const at = async (busy: boolean) => (await mount(() => h(comp(UiButton), { icon: 'download', busy }, () => 'Export'))).querySelector('.icon path')?.getAttribute('d')
    expect(await at(true)).toBe(paths.refresh)
    expect(await at(false)).toBe(paths.download)
  })

  it('gets no symbol when it has none', async () => {
    const el = await mount(() => h(comp(UiButton), { busy: true }, () => 'Save'))
    expect(el.querySelector('.icon')).toBeNull()
  })
})

describe('UiTip', () => {
  it('reads the hint in place, focusable, and hides the bubble from screen readers', async () => {
    const el = await mount(() => h(comp(UiTip), { text: 'running, healthy' }, () => h('span', { 'aria-hidden': 'true' }, '✓')))
    const tip = el.querySelector<HTMLElement>('.ui-tip')!
    expect(tip.tabIndex).toBe(0)
    expect(el.querySelector('.visually-hidden')?.textContent).toBe('running, healthy')
    const bubble = el.querySelector('.ui-tip-bubble')!
    expect(bubble.getAttribute('aria-hidden')).toBe('true')
    expect(bubble.textContent).toBe('running, healthy')
  })

  it('stands against the window and opens above where there is no room below', async () => {
    const el = await mount(() => h(comp(UiTip), { text: 'Updates' }, () => h('span', 'ring')))
    const tip = el.querySelector<HTMLElement>('.ui-tip')!
    const bubble = el.querySelector<HTMLElement>('.ui-tip-bubble')!
    tip.getBoundingClientRect = () => ({ top: window.innerHeight - 30, bottom: window.innerHeight - 10, left: 100, right: 140, width: 40, height: 20, x: 100, y: 0, toJSON: () => ({}) })
    Object.defineProperty(bubble, 'offsetHeight', { value: 40 })
    Object.defineProperty(bubble, 'offsetWidth', { value: 120 })
    tip.dispatchEvent(new MouseEvent('mouseenter'))
    await nextTick()
    expect(bubble.style.top).toBe(`${window.innerHeight - 30 - 4 - 40}px`)
    expect(bubble.style.left).toBe('100px')
  })

  it('leaves the focus and the name to a control inside', async () => {
    const el = await mount(() => h(comp(UiTip), { text: 'Sign out', focusable: false, align: 'end' }, () => h('button', { 'aria-label': 'Sign out' })))
    expect(el.querySelector('.ui-tip')?.hasAttribute('tabindex')).toBe(false)
    expect(el.querySelector('.visually-hidden')).toBeNull()
    expect(el.querySelector('.ui-tip-end')).not.toBeNull()
  })
})

describe('UiCodeField', () => {
  it('is one input with a label, keeps only digits and shows one per box', async () => {
    const code = ref('')
    const el = await mount(() =>
      h(comp(UiCodeField), { label: 'One-time code', hint: 'Six digits.', modelValue: code.value, 'onUpdate:modelValue': (v: string) => (code.value = v) }),
    )
    const inputs = el.querySelectorAll('input')
    expect(inputs).toHaveLength(1)
    const input = inputs[0]!
    expect(el.querySelector(`label[for="${input.id}"]`)?.textContent).toBe('One-time code')
    expect(input.getAttribute('autocomplete')).toBe('one-time-code')
    expect(input.getAttribute('inputmode')).toBe('numeric')
    // No maxlength, or a pasted "123 456" would lose its last digit before the space is dropped.
    expect(input.hasAttribute('maxlength')).toBe(false)
    expect(el.querySelectorAll('.ui-code-field-box')).toHaveLength(6)
    expect(el.querySelector('.ui-code-field-boxes')?.getAttribute('aria-hidden')).toBe('true')

    input.value = '12 34-5a6789'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    expect(code.value).toBe('123456')
    expect(input.value).toBe('123456')
    expect([...el.querySelectorAll('.ui-code-field-box')].map((b) => b.textContent)).toEqual(['1', '2', '3', '4', '5', '6'])
  })
})

describe('UiRing', () => {
  const arcs = (el: HTMLElement) => [...el.querySelectorAll('circle')].map((c) => [c.getAttribute('class'), Number(c.getAttribute('stroke-dasharray')?.split(' ')[0])] as const)

  it('draws the parts that are not zero, the whole in the middle, hidden from screen readers', async () => {
    const el = await mount(() =>
      h(comp(UiRing), {
        center: '25',
        parts: [
          { key: 'running', value: 23, tone: 'ok' },
          { key: 'unhealthy', value: 1, tone: 'error' },
          { key: 'stopped', value: 1, tone: 'quiet' },
          { key: 'sleeping', value: 0, tone: 'info' },
        ],
      }),
    )
    expect(el.querySelector('.ui-ring')?.getAttribute('aria-hidden')).toBe('true')
    expect(el.querySelector('.ui-ring-center')?.textContent).toBe('25')
    const drawn = arcs(el)
    expect(drawn.map(([c]) => c)).toEqual(['ui-ring-arc ui-ring-ok', 'ui-ring-arc ui-ring-error', 'ui-ring-arc ui-ring-quiet'])
    // A small part stays visible; with the gaps the parts fill the circle.
    expect(drawn[1]![1]).toBeGreaterThanOrEqual(5)
    expect(drawn.reduce((s, [, l]) => s + l, 0) + 3 * drawn.length).toBeCloseTo(100)
  })

  it('is a full circle for one part and a track for none', async () => {
    let el = await mount(() => h(comp(UiRing), { center: '3', parts: [{ key: 'running', value: 3, tone: 'ok' }] }))
    expect(arcs(el)).toEqual([['ui-ring-arc ui-ring-ok', 100]])
    app?.unmount()
    root.remove()
    el = await mount(() => h(comp(UiRing), { center: '0', parts: [{ key: 'running', value: 0, tone: 'ok' }] }))
    expect(el.querySelectorAll('circle')).toHaveLength(1)
    expect(el.querySelector('circle')?.getAttribute('class')).toBe('ui-ring-arc ui-ring-quiet')
  })

  it('keeps every part visible and the circle full with many small parts', async () => {
    // Fourteen parts: their least lengths alone would be more than the room after the gaps.
    const parts = [10, 10, 10, 10, 10, 1, 1, 1, 1, 1, 1, 1, 1, 1].map((value, i) => ({ key: `p${i}`, value, tone: 'ok' as const }))
    const el = await mount(() => h(comp(UiRing), { center: '59', parts }))
    const drawn = arcs(el)
    expect(drawn).toHaveLength(14)
    for (const [, l] of drawn) {
      expect(l).toBeGreaterThan(0)
    }
    expect(drawn.reduce((s, [, l]) => s + l, 0) + 3 * drawn.length).toBeCloseTo(100)
  })
})
