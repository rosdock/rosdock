import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage B2.4 in the browser (D-189): removing a stack, into the archive or for good, with its
// volumes only when chosen and the name typed; the page of the job of a remove; the archive with
// its entries, reading a file of one, restoring it as a stack and deleting it for good. The server of the tests has no
// Docker, so the host cannot run a remove: the answers of the host are those of the routes.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
// hostRe is host written for a regular expression: its dots match only dots.
const hostRe = 'rosdock\\.example\\.org'
const dir = join(process.env.E2E_DATA ?? '', 'stacks')

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

test('remove: the dialog, the volumes, the typed name, the page of the job', async ({ page }, info) => {
  const check = await watch(page)
  const name = `remove-${info.project.name}`
  mkdirSync(join(dir, name), { recursive: true })
  writeFileSync(join(dir, name, 'compose.yaml'), 'services:\n  db:\n    image: postgres:18\n')
  const job = '01KREMOVEE2E00000000000000'
  const preview = {
    project: name, containers: [`${name}-db-1`], in_repo: true, deploy: 'ready', volumes_sure: true,
    volumes: [{ name: `${name}_data`, driver: 'local', size_bytes: 52428800 }],
  }
  await page.route(`**/api/stacks/*/${name}/remove/preview`, (r) => r.fulfill({ json: preview }))
  let sent: { confirm?: string; archive?: boolean; volumes?: boolean } = {}
  await page.route(`**/api/confirm/stacks/*/${name}/remove`, async (r) => {
    sent = r.request().postDataJSON() as typeof sent
    await r.fulfill({ status: 202, json: { job } })
  })
  const now = new Date().toISOString()
  const shown = {
    id: job, class: 'queued', kind: 'stack.remove', agent: host, stack: name, actor: 'admin', status: 'succeeded',
    created: now, expires: now, finished: now, log: true,
    remove: { archive: true, volumes: true }, removed: { project: name, removed: 1, kept: ['app.conf'] },
  }
  await page.route(new RegExp(`/api/jobs/${job}$`), (r) => r.fulfill({ json: shown }))
  await page.route(new RegExp(`/api/jobs/${job}/log\\?after=\\d+$`), (r) => r.fulfill({
    json: { entries: [{ seq: 1, at: now, stream: 'rosdock', text: 'Step 1 of 2: docker compose down\n' }], next: 1, done: true },
  }))
  await page.route('**/api/archive', (r) => r.fulfill({ json: { items: [] } }))

  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'stacks.remove.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.remove.title', { stack: name }) })
  await expect(dialog.getByText(`${name}-db-1`)).toBeVisible()
  await expect(dialog.getByText(`${name}_data`)).toBeVisible()
  const archive = text(info, 'stacks.remove.submitArchive')
  const forGood = text(info, 'stacks.remove.submitDelete')
  // Into the archive by default; nothing goes without the name.
  await expect(dialog.getByRole('radio', { name: text(info, 'stacks.remove.archive') })).toBeChecked()
  await expect(dialog.getByRole('button', { name: archive })).toBeDisabled()
  const field = dialog.getByLabel(text(info, 'stacks.remove.typeName', { stack: name }))
  await field.fill('wrong')
  await expect(dialog.getByText(text(info, 'stacks.remove.nameWrong'))).toBeVisible()
  await field.fill(name)
  await expect(dialog.getByRole('button', { name: archive })).toBeEnabled()
  // The volumes need the second box.
  await dialog.getByRole('checkbox', { name: text(info, 'stacks.remove.volumes') }).check()
  await expect(dialog.getByText(text(info, 'stacks.remove.volumesWarn'))).toBeVisible()
  await expect(dialog.getByRole('button', { name: archive })).toBeDisabled()
  await dialog.getByRole('checkbox', { name: text(info, 'stacks.remove.knowLost') }).check()
  // Deleting for good names itself on the button.
  await dialog.getByRole('radio', { name: text(info, 'stacks.remove.delete') }).check()
  await expect(dialog.getByRole('button', { name: forGood })).toBeEnabled()
  await dialog.getByRole('radio', { name: text(info, 'stacks.remove.archive') }).check()
  await noOverflow(page)
  await targetsBigEnough(page)
  await check.state()
  await dialog.getByRole('button', { name: archive }).click()
  expect(sent).toEqual({ confirm: name, archive: true, volumes: true })

  // The page of the job: what was chosen and what the host did.
  await expect(page).toHaveURL(new RegExp(`/jobs/${job}$`))
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'jobs.removeTitle', { stack: name }) })).toBeVisible()
  const done = page.getByRole('status').filter({ hasText: text(info, 'jobs.removed.title') })
  await expect(done).toContainText(text(info, 'jobs.removed.archived'))
  await expect(done).toContainText(text(info, 'jobs.removed.volumesGone'))
  await expect(done).toContainText(text(info, 'jobs.removed.kept', { files: 'app.conf' }))
  await expect(done).toContainText(text(info, 'jobs.removed.folderStays'))
  await expect(page.getByText(`${text(info, 'jobs.removed.choiceArchive')} ${text(info, 'jobs.removed.choiceVolumes')}`)).toBeVisible()
  await expect(page.getByText('docker compose down')).toBeVisible()
  await noOverflow(page)
  await done.getByRole('link', { name: text(info, 'jobs.removed.toArchive') }).click()
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'archive.title') })).toBeVisible()
  await expect(page.getByRole('heading', { name: text(info, 'archive.empty') })).toBeVisible()
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})

test('remove: a failed remove, and a stack the repository does not have', async ({ page }, info) => {
  const check = await watch(page)
  const name = `remove-only-${info.project.name}`
  mkdirSync(join(dir, name), { recursive: true })
  writeFileSync(join(dir, name, 'compose.yaml'), 'services:\n  web:\n    image: nginx:1.29\n')
  await page.route(`**/api/stacks/*/${name}/remove/preview`, (r) => r.fulfill({
    json: { project: name, containers: [], volumes: [{ name: `${name}_data`, driver: 'local', size_bytes: 1024 }], in_repo: false, deploy: 'ready', volumes_sure: false },
  }))
  const job = '01KREMOVEE2E0000000000000F'
  await page.route(`**/api/confirm/stacks/*/${name}/remove`, (r) => r.fulfill({ status: 202, json: { job } }))
  const now = new Date().toISOString()
  await page.route(new RegExp(`/api/jobs/${job}$`), (r) => r.fulfill({
    json: {
      id: job, class: 'queued', kind: 'stack.remove', agent: host, stack: name, actor: 'admin', status: 'failed',
      code: 'remove.volumes_unsure', created: now, expires: now, finished: now, remove: { archive: false, volumes: true },
    },
  }))

  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await page.getByRole('button', { name: text(info, 'stacks.remove.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.remove.title', { stack: name }) })
  // Nothing to archive: deleting is chosen, and the dialog says that only the host is touched.
  await expect(dialog.getByRole('radio', { name: text(info, 'stacks.remove.archive') })).toBeDisabled()
  await expect(dialog.getByRole('radio', { name: text(info, 'stacks.remove.delete') })).toBeChecked()
  await expect(dialog.getByText(text(info, 'stacks.remove.deleteHostOnly'))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.remove.noContainers'))).toBeVisible()
  // No container and no deploy tie the volumes to the stack: they stay, the box is not offered.
  await expect(dialog.getByText(text(info, 'stacks.remove.volumesUnsure'))).toBeVisible()
  await expect(dialog.getByLabel(text(info, 'stacks.remove.volumes'))).toHaveCount(0)
  await dialog.getByLabel(text(info, 'stacks.remove.typeName', { stack: name })).fill(name)
  await check.state()
  await dialog.getByRole('button', { name: text(info, 'stacks.remove.submitDelete') }).click()
  const failed = page.getByRole('alert').filter({ hasText: text(info, 'jobs.removed.failedTitle') })
  await expect(failed).toContainText(text(info, 'errors.remove.volumes_unsure'))
  await expect(page.getByText(`${text(info, 'jobs.removed.choiceDelete')} ${text(info, 'jobs.removed.choiceVolumes')}`)).toBeVisible()
  await noOverflow(page)
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})

test('archive: the list, an entry, reading a file, deleting it for good', async ({ page }, info) => {
  const check = await watch(page)
  const entry = 'shop-2026-12-25'
  const at = '2026-12-25T10:00:00Z'
  let items = [
    { host, name: entry, archived: at, actor: 'admin', commit: '0123456789abcdef0123456789abcdef01234567', without_volumes: true, files: 2 },
    { host, name: 'wiki', archived: '2026-12-20T10:00:00Z', actor: 'admin', commit: 'fedcba9876543210fedcba9876543210fedcba98', files: 1 },
  ]
  await page.route('**/api/archive', (r) => r.fulfill({ json: { commit: items[0]?.commit ?? '', items } }))
  await page.route(`**/api/archive/*/${entry}/files`, (r) => r.fulfill({
    json: {
      commit: '0123456789abcdef0123456789abcdef01234567', deleted: [],
      files: [
        { path: 'compose.yaml', oid: 'a'.repeat(40), size: 40, editable: true },
        { path: '.env', size: 30, editable: false, why: 'secret' },
      ],
    },
  }))
  await page.route(`**/api/archive/*/${entry}/files/compose.yaml`, (r) => r.fulfill({
    json: { path: 'compose.yaml', commit: '0123456789abcdef0123456789abcdef01234567', oid: 'a'.repeat(40), content: 'services:\n  shop:\n    image: nginx:1.29\n' },
  }))
  let sent: { confirm?: string } = {}
  await page.route(`**/api/confirm/archive/*/${entry}/delete`, async (r) => {
    sent = r.request().postDataJSON() as typeof sent
    items = items.filter((i) => i.name !== entry)
    await r.fulfill({ status: 204 })
  })

  // From the page of the repository.
  await signIn(page, info, '/repo')
  await page.getByRole('link', { name: text(info, 'archive.title') }).click()
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'archive.title') })).toBeVisible()
  const table = page.getByRole('table', { name: text(info, 'archive.entries') })
  await expect(table.getByRole('row').filter({ hasText: entry })).toContainText(text(info, 'archive.withoutVolumes'))
  await expect(table.getByRole('link', { name: 'wiki' })).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  await table.getByRole('link', { name: entry }).click()
  await expect(page.getByRole('heading', { level: 1, name: entry })).toBeVisible()
  const files = page.getByRole('table', { name: text(info, 'stacks.files') })
  // A file with passwords is named, never shown.
  await expect(files.getByRole('row').filter({ hasText: '.env' })).toContainText(text(info, 'editor.archiveSecretWhy'))
  await expect(files.getByRole('row').filter({ hasText: '.env' }).getByRole('button')).toHaveCount(0)
  await files.getByRole('row').filter({ hasText: 'compose.yaml' }).getByRole('button', { name: text(info, 'archive.read') }).click()
  const code = page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })
  await expect(code).toContainText('image: nginx:1.29')
  await expect(code).toHaveAttribute('contenteditable', 'false')
  await noOverflow(page)
  await targetsBigEnough(page)

  await page.getByRole('button', { name: text(info, 'archive.delete') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'archive.deleteTitle', { name: entry }) })
  const submit = dialog.getByRole('button', { name: text(info, 'archive.deleteSubmit') })
  await expect(submit).toBeDisabled()
  await dialog.getByLabel(text(info, 'archive.typeName', { name: entry })).fill(entry)
  await check.state()
  await submit.click()
  expect(sent).toEqual({ confirm: entry })
  await expect(page.getByRole('status').filter({ hasText: text(info, 'archive.deletedDone', { name: entry }) })).toBeVisible()
  await expect(page.getByRole('table', { name: text(info, 'archive.entries') }).getByRole('link', { name: entry })).toHaveCount(0)
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})

test('archive: editing an entry, a finding without a reason, restoring a deleted file', async ({ page }, info) => {
  const check = await watch(page)
  const entry = 'notes'
  const commit = '0123456789abcdef0123456789abcdef01234567'
  const items = [{ host, name: entry, archived: '2026-12-25T10:00:00Z', actor: 'admin', commit, changed: '2026-12-26T09:00:00Z', files: 2 }]
  await page.route('**/api/archive', (r) => r.fulfill({ json: { commit, items } }))
  const empty = { saved: [], deleted: [], conflicts: [], leaks: [], hidden: [] }
  const sent: { base: string; files: { path: string; oid: string; content: string }[]; reasons?: Record<string, string> }[] = []
  const answers = [
    { ...empty, leaks: [{ path: 'compose.yaml', line: 4, rule: 'generic-api-key' }] },
    { ...empty, commit: 'b'.repeat(40), saved: ['compose.yaml'], objects: { 'compose.yaml': 'c'.repeat(40) } },
  ]
  let restored = false
  await page.route(new RegExp(`/api/archive/[^/]+/${entry}/files$`), async (r) => {
    if (r.request().method() === 'PUT') {
      sent.push(r.request().postDataJSON() as (typeof sent)[number])
      await r.fulfill({ json: answers[sent.length - 1] })
      return
    }
    await r.fulfill({
      json: {
        commit,
        files: [
          { path: 'compose.yaml', oid: 'a'.repeat(40), size: 40, editable: true },
          { path: '.env', size: 30, editable: false, why: 'secret' },
        ],
        deleted: restored ? [] : [{ path: 'old.conf', commit: 'd'.repeat(40), at: '2026-12-26T08:00:00Z' }],
      },
    })
  })
  await page.route(new RegExp(`/api/archive/[^/]+/${entry}/files/compose\\.yaml$`), (r) => r.fulfill({
    json: { path: 'compose.yaml', commit, oid: 'a'.repeat(40), content: 'services:\n  shop:\n    image: nginx:1.29\n' },
  }))
  const restores: { path: string; reasons?: Record<string, string> }[] = []
  await page.route(new RegExp(`/api/archive/[^/]+/${entry}/files/restore$`), async (r) => {
    restores.push(r.request().postDataJSON() as (typeof restores)[number])
    // A finding first: the archive takes no reason, so the file stays deleted; then restored.
    restored = restores.length === 2
    await r.fulfill({ json: restored ? { ...empty, commit: 'e'.repeat(40), saved: ['old.conf'] } : { ...empty, leaks: [{ path: 'old.conf', line: 1, rule: 'generic-api-key' }] } })
  })

  // Only the routes of the archive: nothing of a stack is asked for.
  const stackCalls: string[] = []
  page.on('request', (r) => {
    if (r.url().includes('/api/stacks/')) {
      stackCalls.push(r.url())
    }
  })

  // The page of the entry names its last change and leads to its editor.
  await signIn(page, info, `/archive/${host}/${entry}`)
  await expect(page.getByRole('heading', { level: 1, name: entry })).toBeVisible()
  await expect(page.getByText(text(info, 'archive.changed'), { exact: true })).toBeVisible()
  await page.getByRole('link', { name: text(info, 'archive.edit') }).click()
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'editor.title', { stack: entry }) })).toBeVisible()
  await expect(page.getByText(text(info, 'editor.archiveIntro'))).toBeVisible()
  await expect(page.getByRole('link', { name: entry })).toHaveAttribute('href', `/archive/${host}/${entry}`)
  const row = (p: string) => page.getByRole('table', { name: text(info, 'stacks.files') }).getByRole('row').filter({ hasText: p })
  await expect(row('.env')).toContainText(text(info, 'editor.archiveSecretWhy'))
  await expect(page.getByText(text(info, 'editor.archiveSecretHint'))).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  // Saving: a finding of gitleaks cannot be saved with a reason here, only taken out.
  await row('compose.yaml').getByRole('button', { name: text(info, 'editor.open') }).click()
  const code = page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })
  await expect(code).toContainText('image: nginx:1.29')
  await code.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# moved to the new NAS')
  const save = page.getByRole('button', { name: text(info, 'editor.save'), exact: true })
  await expect(page.getByRole('button', { name: text(info, 'editor.saveDeploy') })).toHaveCount(0)
  await save.click()
  await expect(page.getByRole('heading', { name: text(info, 'editor.leaks.title') })).toBeVisible()
  await expect(page.getByText(text(info, 'editor.leaks.archiveIntro'))).toBeVisible()
  await expect(page.getByLabel(text(info, 'stacks.adopt.reason', { path: 'compose.yaml' }))).toHaveCount(0)
  await noOverflow(page)
  await save.click()
  await expect(page.getByText(text(info, 'editor.archiveSaved', { saved: 1, deleted: 0 }))).toBeVisible()
  expect(sent).toHaveLength(2)
  expect(sent[0].base).toBe(commit)
  expect(sent[0].files).toEqual([{ path: 'compose.yaml', oid: 'a'.repeat(40), content: expect.stringContaining('# moved to the new NAS') }])
  expect(sent.map((s) => s.reasons ?? {})).toEqual([{}, {}])

  // A file deleted in the archive comes back.
  const gone = page.getByRole('table', { name: text(info, 'editor.deleted.title') }).getByRole('row').filter({ hasText: 'old.conf' })
  await gone.getByRole('button', { name: text(info, 'editor.deleted.restore') }).click()
  await expect(page.getByRole('alert').filter({ hasText: text(info, 'editor.deleted.archiveLeak', { path: 'old.conf' }) })).toBeVisible()
  await expect(page.getByRole('heading', { name: text(info, 'editor.leaks.title') })).toHaveCount(0)
  await noOverflow(page)
  await gone.getByRole('button', { name: text(info, 'editor.deleted.restore') }).click()
  await expect(page.getByRole('table', { name: text(info, 'editor.deleted.title') })).toHaveCount(0)
  await expect(page.getByText(text(info, 'editor.archiveSaved', { saved: 1, deleted: 0 }))).toBeVisible()
  expect(restores).toEqual([{ path: 'old.conf' }, { path: 'old.conf' }])
  expect(stackCalls).toEqual([])
  await check.state()
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})

// D-189: an entry of the archive comes back as a stack. The dialog offers its name without the
// date that removing appended, warns what an entry archived without data lost and what another
// host lacks, asks for values its .env lacks and keeps those typed when more are asked, says what
// the server refused and what Compose found, and leads to the page of the stack, which says once
// that it does not run yet. The answers of the server are made up: the host of the tests cannot
// check a stack with Compose.
test('archive: restoring an entry, its values, a taken name, an error of Compose', async ({ page }, info) => {
  const check = await watch(page, /\/unarchive$/)
  const name = `restore-${info.project.name}`
  const entry = `${name}-2026-12-25`
  // The stack it becomes, so that its page has something to show once it is there.
  mkdirSync(join(dir, name), { recursive: true })
  writeFileSync(join(dir, name, 'compose.yaml'), 'services:\n  db:\n    image: postgres:18\n')
  const commit = '0123456789abcdef0123456789abcdef01234567'
  const items = [{ host, name: entry, archived: '2026-12-25T10:00:00Z', actor: 'admin', commit, without_volumes: true, files: 2 }]
  await page.route('**/api/archive', (r) => r.fulfill({ json: { commit, items } }))
  await page.route(`**/api/archive/*/${entry}/files`, (r) => r.fulfill({
    json: { commit, deleted: [], files: [{ path: 'compose.yaml', oid: 'a'.repeat(40), size: 40, editable: true }, { path: '.env', size: 30, editable: false, why: 'secret' }] },
  }))
  const empty = { saved: [], deleted: [], conflicts: [], leaks: [], hidden: [], missing: [] }
  const answers = [
    { json: { ...empty, missing: ['DB_PW'] } },
    // The files changed meanwhile: one more value, and the server names only that one.
    { json: { ...empty, missing: ['TOKEN'] } },
    { status: 409, json: { error: { code: 'stack.taken', params: { where: 'repo' } } } },
    { json: { ...empty, error: 'service "db" refers to undefined volume data' } },
    { json: { ...empty, error_hidden: true } },
    { json: { ...empty, commit: 'b'.repeat(40), saved: ['.env', 'compose.yaml'], objects: { 'compose.yaml': 'c'.repeat(40) } } },
  ]
  const sent: { host: string; stack: string; values?: Record<string, string> }[] = []
  // The last answer waits, so that the test sees the dialog while it is sent.
  let release = () => {}
  const gate = new Promise<void>((done) => (release = done))
  await page.route(`**/api/archive/*/${entry}/unarchive`, async (r) => {
    sent.push(r.request().postDataJSON() as (typeof sent)[number])
    if (sent.length === answers.length) {
      await gate
    }
    await r.fulfill(answers[sent.length - 1])
  })

  // The host reads its stacks, so that the page of the new one is there.
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await expect(page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true })).toBeVisible()

  // A second host to choose.
  await page.route(/\/api\/hosts\?/, async (r) => {
    const real = await r.fetch()
    const body = (await real.json()) as { items: { name: string }[]; total: number }
    await r.fulfill({ json: { ...body, items: [...body.items, { ...body.items[0], name: 'nas.example.org' }], total: body.total + 1 } })
  })
  await page.goto(`/archive/${host}/${entry}`)
  await expect(page.getByRole('heading', { level: 1, name: entry })).toBeVisible()
  const button = page.getByRole('button', { name: text(info, 'archive.restore.button') })
  await button.click()
  const dialog = page.getByRole('dialog', { name: text(info, 'archive.restore.title', { name: entry }) })
  await expect(dialog.getByText(text(info, 'archive.restore.withoutVolumes', { host }))).toBeVisible()
  const hostField = dialog.getByLabel(text(info, 'archive.restore.host'))
  await expect(hostField).toHaveValue(host)
  const field = dialog.getByLabel(text(info, 'stackName.label'))
  await expect(field).toHaveValue(name)
  const submit = dialog.getByRole('button', { name: text(info, 'archive.restore.submit') })

  // Another host lacks the data folders it left on the old one.
  await hostField.selectOption('nas.example.org')
  await expect(dialog.getByText(text(info, 'archive.restore.otherHostFolders', { host }))).toBeVisible()
  await hostField.selectOption(host)
  await expect(dialog.getByText(text(info, 'archive.restore.otherHostFolders', { host }))).toHaveCount(0)

  // A name a stack cannot have is said before anything is sent; cancelling forgets it.
  await field.fill('Shop')
  await expect(dialog.getByText(text(info, 'stackName.why.start'))).toBeVisible()
  await expect(submit).toBeDisabled()
  await dialog.getByRole('button', { name: text(info, 'common.cancel') }).click()
  await expect(dialog).toBeHidden()
  await button.click()
  await expect(field).toHaveValue(name)
  await noOverflow(page)
  await targetsBigEnough(page)

  // A value its .env lacks: asked for, with its rules, and nothing goes without it.
  await submit.click()
  const value = dialog.getByLabel('DB_PW', { exact: true })
  await expect(value).toBeFocused()
  await expect(value).toHaveAttribute('type', 'password')
  await expect(value).toHaveAttribute('autocomplete', 'new-password')
  await expect(submit).toBeDisabled()
  await value.fill('geheim 1')
  await expect(dialog.getByText(text(info, 'stackValues.why.chars'))).toBeVisible()
  await expect(submit).toBeDisabled()
  await value.fill('geheim-1')
  await dialog.getByLabel(text(info, 'stackValues.show')).check()
  await expect(value).toHaveAttribute('type', 'text')
  await noOverflow(page)

  // One more is asked for: the one typed stays, and both go.
  await submit.click()
  const token = dialog.getByLabel('TOKEN', { exact: true })
  await expect(token).toBeFocused()
  await expect(value).toHaveValue('geheim-1')
  await token.fill('token-2')

  // The name is taken: said, and the dialog stays.
  await submit.click()
  await expect(dialog.getByRole('alert').filter({ hasText: text(info, 'errors.stack.taken') })).toBeVisible()
  // Compose found an error: its text, and nothing restored.
  await submit.click()
  await expect(dialog.getByRole('alert').filter({ hasText: text(info, 'archive.restore.composeText') })).toContainText('refers to undefined volume data')
  // Its message held a part of a password: not shown.
  await submit.click()
  await expect(dialog.getByRole('alert').filter({ hasText: text(info, 'archive.restore.composeHidden') })).toBeVisible()
  await noOverflow(page)
  await check.state()

  // Restored: the page of the stack, which says that it does not run yet. While it is sent, the
  // host and the name cannot change, so that the page that follows is the one restored.
  await submit.click()
  await expect(hostField).toBeDisabled()
  await expect(field).toBeDisabled()
  release()
  // The address loses the note at once: reloading does not say it again.
  await expect(page.getByRole('status').filter({ hasText: text(info, 'archive.restore.done', { name: entry }) })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/stacks/${name}$`))
  const both = { DB_PW: 'geheim-1', TOKEN: 'token-2' }
  expect(sent).toEqual([
    { host, stack: name, values: {} },
    { host, stack: name, values: { DB_PW: 'geheim-1' } },
    { host, stack: name, values: both },
    { host, stack: name, values: both },
    { host, stack: name, values: both },
    { host, stack: name, values: both },
  ])
  await noOverflow(page)
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByText(text(info, 'archive.restore.done', { name: entry }))).toHaveCount(0)
  // A link of its own cannot make the page say just anything.
  await page.goto(`/hosts/${host}/stacks/${name}?restored=${encodeURIComponent('Your files were deleted!')}`)
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByText('Your files were deleted!')).toHaveCount(0)
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})
