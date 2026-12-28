import { join } from 'node:path'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { answer, noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// A new stack (B2.4, D-189): its name, checked at once, where its files come from (a simple
// Compose file, a template, a copy of a stack, the archive), and the editor that holds them until
// saving creates the stack, asking for the values its .env still needs. The answers of creating
// are made up: the test server has no docker compose to check the files with.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
// hostRe is host written for a regular expression: its dots match only dots.
const hostRe = 'rosdock\\.example\\.org'
const dir = join(process.env.E2E_DATA ?? '', 'stacks')
const commit = '0123456789abcdef0123456789abcdef01234567'

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

/** taken answers the check of the name: two names are taken, every other is free. */
async function taken(page: Page) {
  await page.route(/\/api\/stacks\/[^/]+\/[^/]+\/taken$/, async (r) => {
    const stack = decodeURIComponent(new URL(r.request().url()).pathname.split('/')[4] ?? '')
    await r.fulfill({ json: { taken: stack === 'used-repo' ? 'repo' : stack === 'used-host' ? 'host' : '' } })
  })
}

/** The IP plan of the host, without a stack range and purposes unless given: the box for the
 *  networks shows only with one of them. */
async function ipPlan(page: Page, plan: Record<string, unknown> = {}) {
  await page.route(new RegExp(`/api/hosts/${hostRe}/ip-plan$`), (r) => r.fulfill({
    json: {
      host, purposes: [], rows: [], max_number: 0, next_number: 0, service_numbers: {}, forbidden_cidrs: [], networks: [], traefik: [],
      ...plan,
    },
  }))
}

test('new stack: the name, the sources, a template and a copy', async ({ page }, info) => {
  const check = await watch(page)
  const name = `new-${info.project.name}`
  await taken(page)
  await ipPlan(page)
  // A copy is planned for its subnets only, by the server of the test.
  const plans: unknown[] = []
  await page.route(/\/plan$/, async (r) => {
    plans.push(r.request().postDataJSON())
    await r.fallback()
  })
  // No templates at first, then one, with files the editor does not open.
  let lists = 0
  await page.route('**/api/templates', (r) => r.fulfill({ json: ++lists === 1 ? { items: [] } : { items: [{ name: 'web', files: 4 }], truncated: true } }))
  await page.route('**/api/templates/web/files', (r) => r.fulfill({
    json: {
      commit, deleted: [], truncated: true, files: [
        { path: '.env', size: 20, editable: false, why: 'secret' },
        { path: 'compose.yaml', oid: 'a'.repeat(40), size: 40, editable: true },
        { path: 'conf/site.conf', oid: 'b'.repeat(40), size: 10, editable: true },
        { path: 'logo.png', size: 2000, editable: false, why: 'binary' },
      ],
    },
  }))
  await page.route('**/api/templates/web/files/**', (r) => {
    const path = decodeURIComponent(new URL(r.request().url()).pathname.replace(/^.*\/files\//, ''))
    return r.fulfill({ json: { path, commit, oid: 'c'.repeat(40), content: path === 'compose.yaml' ? 'services:\n  web:\n    image: caddy:2\n' : 'listen 80\n' } })
  })
  // A stack in the repository to copy, and a second host without any.
  await page.route(/\/api\/hosts\?/, async (r) => {
    const body = (await (await r.fetch()).json()) as { items: { name: string }[]; total: number }
    await r.fulfill({ json: { ...body, items: [...body.items, { ...body.items[0], name: 'nas.example.org' }], total: body.total + 1 } })
  })
  await page.route(/\/api\/hosts\/nas\.example\.org\/stacks$/, (r) => r.fulfill({ json: { agent: 'nas.example.org', scan: {}, env_mode: 'encrypt', stacks: [] } }))
  // The host takes no deploy here: the editor then offers none.
  await pretend<{ stacks: unknown[] }>(page, new RegExp(`/api/hosts/${hostRe}/stacks$`), (b) => ({
    ...b, deploy: 'read_only', stacks: [
      ...b.stacks,
      { name: 'src-shop', state: 'in-sync', containers: 1, running: 1 },
      { name: 'secret-only', state: 'in-sync', containers: 1, running: 1 },
      { name: 'only-host', state: 'not-in-repo', containers: 1, running: 1 },
    ],
  }))
  await page.route(/\/api\/stacks\/[^/]+\/secret-only\/files$/, (r) => r.fulfill({
    json: { commit, deleted: [], files: [{ path: '.env', size: 20, editable: false, why: 'secret' }] },
  }))
  await page.route(/\/api\/stacks\/[^/]+\/src-shop\/files$/, (r) => r.fulfill({
    json: {
      commit, deleted: [], files: [
        { path: '.env', size: 20, editable: false, why: 'secret' },
        { path: 'compose.yaml', oid: 'd'.repeat(40), size: 40, editable: true },
      ],
    },
  }))
  await page.route(/\/api\/stacks\/[^/]+\/src-shop\/files\/compose\.yaml$/, (r) => r.fulfill({
    json: { path: 'compose.yaml', commit, oid: 'd'.repeat(40), content: 'services:\n  shop:\n    image: shop:1\n' },
  }))

  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('link', { name: text(info, 'stacks.new') }).click()
  await expect(page).toHaveURL(/\/new-stack$/)
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'newStack.title', { host }) })).toBeVisible()
  const field = page.getByLabel(text(info, 'stackName.label'))
  const next = page.getByRole('button', { name: text(info, 'newStack.next') })
  await expect(page.getByLabel(text(info, 'newStack.sources.empty'))).toBeChecked()
  await noOverflow(page)
  await targetsBigEnough(page)

  // The rules of the name at once, and a name the host has already a moment later.
  await field.fill('Shop')
  await expect(page.getByText(text(info, 'stackName.why.start'))).toBeVisible()
  await expect(next).toBeDisabled()
  await field.fill('used-repo')
  await expect(page.getByText(text(info, 'newStack.taken.repo'))).toBeVisible()
  await expect(next).toBeDisabled()
  await field.fill('used-host')
  await expect(page.getByText(text(info, 'newStack.taken.host'))).toBeVisible()
  await field.fill(name)
  await expect(page.getByText(text(info, 'newStack.taken.host'))).toHaveCount(0)
  await expect(next).toBeEnabled()
  // Taken only by the time it goes on: the page stays and says so.
  await field.fill('late-one')
  await expect(next).toBeEnabled()
  await page.route(/\/late-one\/taken$/, (r) => r.fulfill({ json: { taken: 'repo' } }))
  await next.click()
  await expect(page.getByText(text(info, 'newStack.taken.repo'))).toBeVisible()
  await expect(page).toHaveURL(/\/new-stack$/)
  await field.fill(name)

  // The archive restores there, without a name here.
  await page.getByLabel(text(info, 'newStack.sources.archive')).check()
  await expect(field).toHaveCount(0)
  // The form keeps a submit button here too (WCAG H32): checked in this state, not by chance.
  await check.state()
  await check()
  await page.getByRole('button', { name: text(info, 'newStack.toArchive') }).click()
  await expect(page).toHaveURL(/\/archive$/)
  await page.goBack()
  await expect(page).toHaveURL(/\/new-stack$/)

  // No template yet: said how one comes about.
  await page.getByLabel(text(info, 'newStack.sources.template')).check()
  await expect(page.getByText(text(info, 'newStack.template.none'))).toBeVisible()
  await field.fill(name)
  await expect(next).toBeDisabled()
  // Then one: its files that the editor opens, the others named.
  await page.reload()
  await page.getByLabel(text(info, 'newStack.sources.template')).check()
  await expect(page.getByLabel(text(info, 'newStack.template.label'), { exact: true })).toHaveValue('web')
  await expect(page.getByText(text(info, 'newStack.template.truncated'))).toBeVisible()
  await field.fill(name)
  await next.click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'newStack.editorTitle', { stack: name }) })).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.from.template', { from: 'web' }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.skipped', { files: '.env, logo.png' }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.truncated'))).toBeVisible()
  await expect(page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })).toContainText('image: caddy:2')
  const files = page.getByRole('table', { name: text(info, 'stacks.files') })
  const row = (path: string) => files.getByRole('row').filter({ has: page.getByRole('rowheader', { name: path, exact: true }) })
  await expect(row('conf/site.conf')).toContainText(text(info, 'editor.states.new'))
  await expect(row('.env')).toHaveCount(0)
  await expect(page.getByText(text(info, 'editor.pending', { count: 2 }))).toBeVisible()
  await expect(page.getByRole('button', { name: text(info, 'editor.discardAll') })).toHaveCount(0)
  await expect(page.getByRole('button', { name: text(info, 'editor.saveDeploy') })).toHaveCount(0)
  await noOverflow(page)
  await targetsBigEnough(page)

  // Leaving asks first, as the files are only on the page.
  const crumb = page.getByRole('link', { name: text(info, 'newStack.crumb'), exact: true })
  page.once('dialog', (d) => {
    expect(d.message()).toBe(text(info, 'newStack.leave'))
    void d.dismiss()
  })
  await crumb.click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  page.once('dialog', (d) => void d.accept())
  await crumb.click()
  await expect(page).toHaveURL(/\/new-stack$/)

  // A copy: of a stack in the repository, from this host or another, without its .env.
  await page.getByLabel(text(info, 'newStack.sources.copy')).check()
  await expect(page.getByText(text(info, 'newStack.nets.copy'))).toBeVisible()
  const from = page.getByLabel(text(info, 'newStack.copy.host'), { exact: true })
  await expect(from).toHaveValue(host)
  await from.selectOption('nas.example.org')
  await expect(page.getByText(text(info, 'newStack.copy.none', { host: 'nas.example.org' }))).toBeVisible()
  await field.fill(name)
  await expect(next).toBeDisabled()
  await from.selectOption(host)
  const stack = page.getByLabel(text(info, 'newStack.copy.stack'), { exact: true })
  await expect(stack.locator('option', { hasText: 'only-host' })).toHaveCount(0)
  // A stack of only passwords gives nothing to start with.
  await stack.selectOption('secret-only')
  await next.click()
  await expect(page.getByText(text(info, 'newStack.nothing'))).toBeVisible()
  await expect(page).toHaveURL(/\/new-stack$/)
  await stack.selectOption('src-shop')
  await next.click()
  await expect(page.getByText(text(info, 'newStack.from.copy', { from: `${host}/src-shop` }))).toBeVisible()
  expect(plans).toEqual([{ files: expect.arrayContaining([expect.objectContaining({ path: 'compose.yaml' })]), service: '', purposes: [], stack_net: false }])
  await expect(page.getByText(text(info, 'newStack.skipped', { files: '.env' }))).toBeVisible()
  await expect(page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })).toContainText('image: shop:1')
  // Saving names the stack it was copied from: the server asks for the values its files read
  // from the .env of the source (D-165).
  const sent: { source: string; from?: { host: string; stack: string } }[] = []
  await page.route(/\/api\/stacks\/[^/]+\/[^/]+\/create$/, (r) => {
    sent.push(r.request().postDataJSON() as (typeof sent)[number])
    return r.fulfill({ json: { saved: [], deleted: [], conflicts: [], leaks: [], hidden: [], missing: ['APP_PW'] } })
  })
  await page.getByRole('button', { name: text(info, 'editor.save'), exact: true }).click()
  await expect(page.getByLabel('APP_PW', { exact: true })).toBeVisible()
  expect(sent).toHaveLength(1)
  expect(sent[0]).toMatchObject({ source: 'copy', from: { host, stack: 'src-shop' } })
  page.once('dialog', (d) => void d.accept())
  await crumb.click()
  await expect(page).toHaveURL(/\/new-stack$/)
  await check()
})

test('new stack: the editor, values for the .env, a finding, an error of Compose, saving and deploying', async ({ page }, info) => {
  const check = await watch(page, /\/create$/)
  const name = `fresh-${info.project.name}`
  await taken(page)
  await ipPlan(page)
  const empty = { saved: [], deleted: [], conflicts: [], leaks: [], hidden: [], missing: [] }
  const answers = [
    { json: { ...empty, missing: ['DB_PW'] } },
    { json: { ...empty, leaks: [{ path: 'compose.yaml', line: 5, rule: 'generic-api-key' }] } },
    { json: { ...empty, error: 'service "app" refers to undefined volume data' } },
    { status: 409, json: { error: { code: 'stack.taken', params: { where: 'host' } } } },
    { json: { ...empty, commit: 'b'.repeat(40), saved: ['.env', 'compose.yaml'], objects: { 'compose.yaml': 'e'.repeat(40) } } },
    { json: { ...empty, commit: 'c'.repeat(40), saved: ['compose.yaml'], objects: { 'compose.yaml': 'f'.repeat(40) } } },
  ]
  const other = `${name}-b`
  // The last answer waits, to leave the page while it is created.
  let release = () => {}
  const gate = new Promise<void>((done) => (release = done))
  const sent: { files: { path: string; oid: string; content: string }[]; values?: Record<string, string>; reasons?: Record<string, string>; source: string }[] = []
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}(-b)?/create$`), async (r) => {
    sent.push(r.request().postDataJSON() as (typeof sent)[number])
    if (sent.length === answers.length) {
      await gate
    }
    await r.fulfill(answers[sent.length - 1])
  })
  // The page of the stack once it is created, and what deploying it would do.
  await page.route(new RegExp(`/api/stacks/[^/]+/${other}$`), (r) => r.fulfill({
    json: {
      agent: host, scan: { stacks_dir: dir, at: new Date().toISOString() }, env_mode: 'encrypt', deploy: 'ready',
      stack: { name: other, state: 'not-deployed', containers: 0, running: 0, files: [] },
    },
  }))
  await answer(page, `**/api/stacks/*/${other}/deploy/preview`, { commit: 'b'.repeat(40), access: [], gained: [], stopped: [], running: [], orphans: [] })

  await signIn(page, info, `/hosts/${host}/new-stack`)
  await page.getByLabel(text(info, 'stackName.label')).fill(name)
  await page.getByRole('button', { name: text(info, 'newStack.next') }).click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  await expect(page.getByText(text(info, 'newStack.editorIntro', { host }))).toBeVisible()
  const editor = page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })
  await expect(editor).toContainText('image: nginx:1.29')
  await expect(editor).toContainText('# the image and its version')
  await editor.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# uses ${DB_PW}')

  // A value the .env lacks: asked for, and nothing goes without it.
  const save = page.getByRole('button', { name: text(info, 'editor.save'), exact: true })
  await save.click()
  await expect(page.getByRole('heading', { name: text(info, 'newStack.values') })).toBeVisible()
  const value = page.getByLabel('DB_PW', { exact: true })
  await expect(value).toBeFocused()
  await expect(value).toHaveAttribute('autocomplete', 'new-password')
  expect(sent[0]).toEqual({ files: [{ path: 'compose.yaml', oid: '', content: expect.stringContaining('# uses ${DB_PW}') }], source: 'empty' })
  await value.fill('with space')
  await expect(page.getByText(text(info, 'stackValues.why.chars'))).toBeVisible()
  await save.click()
  await expect(page.getByText(text(info, 'newStack.valuesFirst'))).toBeVisible()
  expect(sent).toHaveLength(1)
  await value.fill('example-value-1')
  await noOverflow(page)
  await targetsBigEnough(page)

  // A finding of gitleaks needs a reason, as in the editor of a stack.
  await save.click()
  expect(sent[1].values).toEqual({ DB_PW: 'example-value-1' })
  await expect(page.getByRole('heading', { name: text(info, 'editor.leaks.title') })).toBeVisible()
  await save.click()
  await expect(page.getByText(text(info, 'editor.leaks.reasonMissing', { path: 'compose.yaml' }))).toBeVisible()
  expect(sent).toHaveLength(2)
  await page.getByLabel(text(info, 'stacks.adopt.reason', { path: 'compose.yaml' })).fill('An example value')
  await save.click()
  expect(sent[2].reasons).toEqual({ 'compose.yaml': 'An example value' })
  await expect(page.getByText(text(info, 'editor.composeTitle'))).toBeVisible()
  await expect(page.getByText('service "app" refers to undefined volume data')).toBeVisible()
  // Someone else took the name meanwhile: another name keeps the files and the value.
  await save.click()
  await expect(page.getByText(text(info, 'errors.stack.taken'))).toBeVisible()
  await page.getByRole('button', { name: text(info, 'newStack.rename.button') }).click()
  const rename = page.getByRole('dialog', { name: text(info, 'newStack.rename.title') })
  const renameField = rename.getByLabel(text(info, 'stackName.label'))
  await expect(renameField).toHaveValue(name)
  await renameField.fill('used-repo')
  await rename.getByRole('button', { name: text(info, 'newStack.rename.submit') }).click()
  await expect(rename.getByText(text(info, 'newStack.taken.repo'))).toBeVisible()
  await renameField.fill(other)
  await rename.getByRole('button', { name: text(info, 'newStack.rename.submit') }).click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${other}$`))
  await expect(editor).toContainText('# uses ${DB_PW}')
  await expect(value).toHaveValue('example-value-1')

  // Saved: the page of the stack says so once and opens deploying, as asked.
  await page.getByRole('button', { name: text(info, 'editor.saveDeploy') }).click()
  await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/stacks/${other}$`))
  expect(sent[4]).toMatchObject({ source: 'empty', values: { DB_PW: 'example-value-1' } })
  await expect(page.getByText(text(info, 'newStack.done'))).toBeVisible()
  const deploying = page.getByRole('dialog', { name: text(info, 'stacks.deploy.title', { stack: other }) })
  await expect(deploying.getByText(text(info, 'stacks.deploy.intro', { commit: 'bbbbbbb', host }))).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(deploying).toBeHidden()
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: other })).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.done'))).toHaveCount(0)
  await expect(deploying).toBeHidden()
  // Deploying is opened only for a stack just created.
  await page.goto(`/hosts/${host}/stacks/${other}?deploy=1`)
  await expect(page.getByRole('heading', { level: 1, name: other })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`/stacks/${other}$`))
  await expect(deploying).toBeHidden()
  // Only the page held the files: back at the editor, it says where the stack is now.
  await page.route(new RegExp(`/${other}/taken$`), (r) => r.fulfill({ json: { taken: 'repo' } }))
  await page.goto(`/hosts/${host}/new-stack/${other}`)
  await expect(page.getByText(text(info, 'newStack.lostCreated', { stack: other }))).toBeVisible()
  await page.getByRole('link', { name: text(info, 'newStack.toStack') }).click()
  await expect(page).toHaveURL(new RegExp(`/stacks/${other}$`))
  await page.goto(`/hosts/${host}/new-stack/${name}`)
  await expect(page.getByText(text(info, 'newStack.lost'))).toBeVisible()
  await page.getByRole('link', { name: text(info, 'newStack.again') }).click()
  await expect(page).toHaveURL(/\/new-stack$/)

  // Left while it is created: the answer leads nowhere, and the files cannot change meanwhile.
  await page.getByLabel(text(info, 'stackName.label')).fill(name)
  await page.getByRole('button', { name: text(info, 'newStack.next') }).click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  await save.click()
  await expect(page.locator('.cm-content')).toHaveAttribute('contenteditable', 'false')
  await expect(page.getByRole('button', { name: text(info, 'editor.new.button'), exact: true })).toBeDisabled()
  page.once('dialog', (d) => void d.accept())
  await page.getByRole('link', { name: text(info, 'host.tabs.stacks'), exact: true }).first().click()
  await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/stacks$`))
  const answered = page.waitForResponse(/\/create$/)
  release()
  await answered
  await page.waitForTimeout(500)
  await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/stacks$`))
  await check()
})

test('new stack: planning the networks, and the commands for the hubs', async ({ page }, info) => {
  const check = await watch(page)
  const name = `nets-${info.project.name}`
  await taken(page)
  await ipPlan(page, {
    stack: { cidr: '10.20.0.0/16', cells: 256, used: [], reserved: [], next_free: '10.20.3.0/24' },
    next_number: 3, max_number: 3,
    purposes: [
      { name: 'proxy', label: 'Proxy', cidr: '10.30.0.0/16', pattern: '{service}_proxy', hub: 'traefik', color: '#06658e', text_color: '#ffffff' },
      { name: 'db', label: '', cidr: '10.31.0.0/22', pattern: '{service}_db', color: '#8e0665', text_color: '#ffffff' },
    ],
  })
  const net = `${name}_proxy`
  const planned = `services:\n  app:\n    image: nginx:1.29 # the image and its version\n    networks:\n      - default\n      - ${net}\nnetworks:\n  ${net}:\n    name: ${net}\n    internal: true\n`
  const plans: unknown[] = []
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/plan$`), async (r) => {
    plans.push(r.request().postDataJSON())
    await r.fulfill({
      json: {
        files: [{ path: 'compose.yaml', content: planned }],
        changes: [
          { code: 'net.stack_subnet', params: { path: 'compose.yaml', subnet: '10.20.3.0/24', ula: 'fd12:3456:789a:1::/64' } },
          { code: 'net.joined', params: { path: 'compose.yaml', service: 'app', networks: net } },
        ],
        warnings: [{ code: 'net.too_small', params: { path: 'compose.yaml', purpose: 'db' } }],
        connect: [`docker network connect ${net} traefik`],
      },
    })
  })
  const sent: { files: { content: string }[] }[] = []
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/create$`), async (r) => {
    sent.push(r.request().postDataJSON() as (typeof sent)[number])
    await r.fulfill({ json: { saved: ['compose.yaml'], deleted: [], conflicts: [], leaks: [], hidden: [], missing: [], commit: 'd'.repeat(40), objects: {} } })
  })
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}$`), (r) => r.fulfill({
    json: {
      agent: host, scan: { stacks_dir: dir, at: new Date().toISOString() }, env_mode: 'encrypt', deploy: 'read_only',
      stack: { name, state: 'not-deployed', containers: 0, running: 0, files: [] },
    },
  }))

  // The box is ticked when the host has a stack range; the service and the purposes to choose.
  await signIn(page, info, `/hosts/${host}/new-stack`)
  await page.getByLabel(text(info, 'stackName.label')).fill(name)
  const on = page.getByLabel(text(info, 'newStack.nets.on'))
  await expect(on).toBeChecked()
  await expect(page.getByLabel(text(info, 'newStack.nets.service'), { exact: true })).toHaveValue('app')
  await expect(page.getByLabel('Proxy', { exact: true })).toBeChecked()
  await page.getByLabel('db', { exact: true }).uncheck()
  await noOverflow(page)
  await targetsBigEnough(page)
  await page.getByRole('button', { name: text(info, 'newStack.next') }).click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  expect(plans).toEqual([{ files: [{ path: 'compose.yaml', content: expect.stringContaining('image: nginx:1.29') }], service: 'app', purposes: ['proxy'], stack_net: true }])

  // The editor holds the planned file and says what changed, what to look at and what follows.
  await expect(page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })).toContainText(`name: ${net}`)
  await expect(page.getByText(text(info, 'newStack.nets.notes.net_stack_subnet', { path: 'compose.yaml', subnet: '10.20.3.0/24', ula: 'fd12:3456:789a:1::/64' }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.notes.net_joined', { path: 'compose.yaml', service: 'app', networks: net }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.notes.net_too_small', { purpose: 'db' }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.connectLater'))).toBeVisible()

  // The hub networks carry the name: another one is refused, with the reason.
  await page.getByRole('button', { name: text(info, 'newStack.rename.button') }).click()
  const rename = page.getByRole('dialog', { name: text(info, 'newStack.rename.title') })
  await expect(rename.getByText(text(info, 'newStack.rename.planned', { stack: name }))).toBeVisible()
  await rename.getByLabel(text(info, 'stackName.label')).fill(`${name}-b`)
  await rename.getByRole('button', { name: text(info, 'newStack.rename.submit') }).click()
  await expect(rename.locator('.ui-field-error').filter({ hasText: text(info, 'newStack.rename.planned', { stack: name }) })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  await page.keyboard.press('Escape')
  await expect(rename).toBeHidden()

  // Saved: the page of the stack shows the commands for the hubs once.
  await page.getByRole('button', { name: text(info, 'editor.save'), exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/stacks/${name}$`))
  expect(sent[0].files[0].content).toBe(planned)
  await expect(page.getByText(text(info, 'newStack.done'))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.connectHint'))).toBeVisible()
  await expect(page.getByText(`docker network connect ${net} traefik`)).toBeVisible()
  await noOverflow(page)
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.connectHint'))).toHaveCount(0)

  // Without the box a simple Compose file goes to the editor as it is.
  await page.goto(`/hosts/${host}/new-stack`)
  await page.getByLabel(text(info, 'stackName.label')).fill(name)
  await page.getByLabel(text(info, 'newStack.nets.on')).uncheck()
  await expect(page.getByLabel(text(info, 'newStack.nets.service'), { exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: text(info, 'newStack.next') }).click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  expect(plans).toHaveLength(1)
  await check()
})

test('new stack: a way in through Traefik, with the login service or public with a reason', async ({ page }, info) => {
  const check = await watch(page)
  const name = `route-${info.project.name}`
  await taken(page)
  await ipPlan(page)
  // Two Traefik proxies: the one with the most routes first, with its login service.
  await page.route(new RegExp(`/api/hosts/${hostRe}/proxy-defaults$`), (r) => r.fulfill({
    json: {
      traefik: [
        { proxy: 'traefik', routes: 3, entrypoints: ['websecure'], tls: true, cert_resolver: 'le', logins: [
          { provider: 'authelia', middleware: 'secure@docker', routes: 2 },
          { provider: 'authentik', middleware: 'authentik@docker', routes: 1 },
        ] },
        { proxy: 'traefik-lan', routes: 0, entrypoints: [], tls: false, logins: [] },
      ],
      others: [],
    },
  }))
  const labelled = 'services:\n  app:\n    image: nginx:1.29 # the image and its version\n    labels:\n      traefik.enable: \'true\'\n'
  const plans: { proxy?: Record<string, unknown> }[] = []
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/plan$`), async (r) => {
    plans.push(r.request().postDataJSON() as (typeof plans)[number])
    await r.fulfill({
      json: {
        files: [{ path: 'compose.yaml', content: labelled }],
        changes: [
          { code: 'proxy.route', params: { path: 'compose.yaml', service: 'app', address: 'app.example.org', router: name } },
          { code: 'proxy.login', params: { path: 'compose.yaml', middleware: 'secure@docker' } },
        ],
        warnings: [{ code: 'proxy.no_network', params: { path: 'compose.yaml', service: 'app' } }],
        connect: [],
      },
    })
  })

  await signIn(page, info, `/hosts/${host}/new-stack`)
  await page.getByLabel(text(info, 'stackName.label')).fill(name)
  const on = page.getByLabel(text(info, 'newStack.proxy.on'))
  await expect(on).not.toBeChecked()
  await expect(page.getByLabel(text(info, 'newStack.nets.service'), { exact: true })).toHaveCount(0)
  await on.check()
  await expect(page.getByLabel(text(info, 'newStack.nets.service'), { exact: true })).toHaveValue('app')
  await expect(page.getByText(text(info, 'newStack.proxy.takes', {
    proxy: 'traefik', entrypoints: 'websecure', tls: text(info, 'newStack.proxy.tlsResolver', { resolver: 'le' }),
  }))).toBeVisible()
  const login = page.getByLabel(text(info, 'newStack.proxy.login'), { exact: true })
  await expect(login).toHaveValue('authelia')
  await expect(page.getByText(text(info, 'newStack.proxy.loginHint', { middleware: 'secure@docker' }))).toBeVisible()
  const next = page.getByRole('button', { name: text(info, 'newStack.next') })
  // Without an address it cannot go on; a wrong one says why.
  await expect(next).toBeDisabled()
  const address = page.getByLabel(text(info, 'newStack.proxy.address'))
  await address.fill('App Site')
  await expect(page.getByText(text(info, 'newStack.proxy.addressWhy'))).toBeVisible()
  await expect(next).toBeDisabled()
  await address.fill('app.example.org')
  await expect(page.getByText(text(info, 'newStack.proxy.addressWhy'))).toHaveCount(0)
  const port = page.getByLabel(text(info, 'newStack.proxy.port'))
  await expect(port).toHaveValue('80')
  await port.fill('0')
  await expect(page.getByText(text(info, 'newStack.proxy.portWhy'))).toBeVisible()
  await expect(next).toBeDisabled()
  await port.fill('8080')
  await login.selectOption('authentik')
  await expect(page.getByText(text(info, 'newStack.proxy.loginHint', { middleware: 'authentik@docker' }))).toBeVisible()
  await login.selectOption('authelia')

  // The other proxy has no login service: only public on purpose, with a reason.
  await page.getByLabel(text(info, 'newStack.proxy.proxy'), { exact: true }).selectOption('traefik-lan')
  await expect(page.getByText(text(info, 'newStack.proxy.noLogin', { proxy: 'traefik-lan' }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.proxy.takesNone', {
    proxy: 'traefik-lan', entrypoints: text(info, 'newStack.proxy.allEntrypoints'), tls: text(info, 'newStack.proxy.tlsOff'),
  }))).toBeVisible()
  await expect(next).toBeDisabled()
  await page.getByLabel(text(info, 'newStack.proxy.public')).check()
  const reason = page.getByLabel(text(info, 'newStack.proxy.reason'))
  await expect(next).toBeDisabled()
  await reason.fill('x'.repeat(201))
  await expect(page.getByText(text(info, 'newStack.proxy.reasonWhy.long'))).toBeVisible()
  await reason.fill('a status page for everyone')
  await expect(next).toBeEnabled()
  await noOverflow(page)
  await targetsBigEnough(page)

  // Back to the proxy with the login service, without public: the plan gets the way in.
  await page.getByLabel(text(info, 'newStack.proxy.proxy'), { exact: true }).selectOption('traefik')
  await page.getByLabel(text(info, 'newStack.proxy.public')).uncheck()
  await expect(login).toHaveValue('authelia')
  await next.click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  expect(plans).toEqual([{
    files: [{ path: 'compose.yaml', content: expect.stringContaining('image: nginx:1.29') }], service: 'app', purposes: [], stack_net: false,
    proxy: { proxy: 'traefik', address: 'app.example.org', port: 8080, login: 'authelia', public: false, reason: '' },
  }])
  await expect(page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })).toContainText('traefik.enable')
  await expect(page.getByText(text(info, 'newStack.nets.notes.proxy_route', { path: 'compose.yaml', service: 'app', address: 'app.example.org', router: name }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.notes.proxy_login', { path: 'compose.yaml', middleware: 'secure@docker' }))).toBeVisible()
  await expect(page.getByText(text(info, 'newStack.nets.notes.proxy_no_network', { path: 'compose.yaml', service: 'app' }))).toBeVisible()
  await noOverflow(page)

  // Public on purpose: the reason goes with it, without a login.
  await page.goto(`/hosts/${host}/new-stack`)
  await page.getByLabel(text(info, 'stackName.label')).fill(name)
  await page.getByLabel(text(info, 'newStack.proxy.on')).check()
  await page.getByLabel(text(info, 'newStack.proxy.address')).fill('status.example.org')
  await page.getByLabel(text(info, 'newStack.proxy.public')).check()
  await expect(page.getByLabel(text(info, 'newStack.proxy.login'), { exact: true })).toHaveCount(0)
  await page.getByLabel(text(info, 'newStack.proxy.reason')).fill('  a status page for everyone  ')
  await page.getByRole('button', { name: text(info, 'newStack.next') }).click()
  await expect(page).toHaveURL(new RegExp(`/new-stack/${name}$`))
  expect(plans[1]?.proxy).toEqual({ proxy: 'traefik', address: 'status.example.org', port: 80, login: '', public: true, reason: 'a status page for everyone' })
  await check()
})

test('new stack: Caddy and nginx-proxy get a hint only', async ({ page }, info) => {
  const check = await watch(page)
  await ipPlan(page)
  await page.route(new RegExp(`/api/hosts/${hostRe}/proxy-defaults$`), (r) => r.fulfill({ json: { traefik: [], others: ['caddy', 'cloudflared'] } }))
  await signIn(page, info, `/hosts/${host}/new-stack`)
  await expect(page.getByText(text(info, 'newStack.proxy.others', { proxies: 'caddy' }))).toBeVisible()
  await expect(page.getByLabel(text(info, 'newStack.proxy.on'))).toHaveCount(0)
  await check()
})

test.describe(() => {
  // The service worker serves the files of the pages, past page.route: without it here.
  test.use({ serviceWorkers: 'block' })

  test('new stack: the way to the archive says so when its page does not load', async ({ page }, info) => {
    const check = await watch(page)
    await ipPlan(page)
    // As after an update of rosdock, when the browser still has the old list of the pages' files.
    await page.route('**/assets/ArchiveView-*.js', (r) => r.fulfill({ status: 404, body: '' }))
    await signIn(page, info, `/hosts/${host}/new-stack`)
    await page.getByLabel(text(info, 'newStack.sources.archive')).check()
    await check()
    // From here the browser and the router log the failed load on purpose: no check after it.
    await page.getByRole('button', { name: text(info, 'newStack.toArchive') }).click()
    await expect(page.locator('.new-stack-form [role="alert"]')).toBeVisible()
    await expect(page).toHaveURL(/\/new-stack$/)
  })
})
