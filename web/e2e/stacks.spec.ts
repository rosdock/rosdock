import { createHash } from 'node:crypto'
import { appendFileSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { answer, noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// Stage B1 in the browser: the stacks of the own host from its folder (playwright.config.ts
// writes it) and from Docker, one stack with its files, and reading them again after a change
// (prompt 6.3, 6.4, D-150, D-151). Then taking stacks over into the repository, with the check
// by gitleaks (D-161). The projects share one server, so each takes over stacks of its own.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
const dir = join(process.env.E2E_DATA ?? '', 'stacks')

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

test('stacks: the list of the own host, one stack, reading again', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, `/hosts/${host}`)
  await page.getByRole('link', { name: text(info, 'host.tabs.stacks'), exact: true }).click()
  await expect(page).toHaveURL(/\/stacks$/)
  const table = page.getByRole('table', { name: text(info, 'host.tabs.stacks') })
  // From Docker alone: its folder is not in the stacks directory, so there is no page of it.
  await expect(table.getByText('rosdock-sample', { exact: true })).toBeVisible()
  await expect(table.getByRole('link', { name: 'rosdock-sample' })).toHaveCount(0)
  // From the folder, read by the server on its own a moment after the start.
  await expect(table.getByRole('link', { name: 'wiki' })).toBeVisible()
  await expect(page.getByText('Not Allowed')).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  await table.getByRole('link', { name: 'wiki' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'wiki' })).toBeVisible()
  const files = page.getByRole('table', { name: text(info, 'stacks.files') })
  const row = (path: string) => files.getByRole('row').filter({ has: page.getByRole('rowheader', { name: path, exact: true }) })
  await expect(row('compose.yaml')).toContainText(text(info, 'stacks.kinds.compose'))
  await expect(row('nginx.conf')).toContainText(text(info, 'stacks.kinds.config'))
  await expect(row('.env')).toContainText(text(info, 'stacks.kinds.secret'))
  await expect(page.getByText(text(info, 'stacks.secretHint'))).toBeVisible()
  // What the containers store and what the files hold is nowhere on the page.
  await expect(page.getByText('data/pages.txt')).toHaveCount(0)
  expect(await page.content()).not.toContain('e2e-only-in-the-file')
  await noOverflow(page)
  await targetsBigEnough(page)

  // A new file shows after the button.
  const added = join(dir, 'wiki', 'notes.txt')
  try {
    writeFileSync(added, 'new\n')
    await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
    await expect(row('notes.txt')).toContainText(text(info, 'stacks.fileStates.only-host'))
    appendFileSync(added, 'x'.repeat(300 * 1024))
    await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
    await expect(row('notes.txt')).toHaveCount(0)
  } finally {
    rmSync(added, { force: true })
  }

  // A stack whose env_file is a variable may name any file: then no stack of the host has its
  // other files read, and the page says which stack is the reason.
  const wide = `wide-${info.project.name}`
  try {
    mkdirSync(join(dir, wide), { recursive: true })
    writeFileSync(join(dir, wide, 'compose.yaml'), "services: {a: {image: x, env_file: ['${ENV_FILE}']}}\n")
    await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
    await expect(page.getByText(text(info, 'stacks.unclearBy', { name: wide }))).toBeVisible()
    await expect(row('nginx.conf')).toContainText(text(info, 'stacks.kinds.secret'))
    await noOverflow(page)
  } finally {
    rmSync(join(dir, wide), { recursive: true, force: true })
  }
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await expect(row('nginx.conf')).toContainText(text(info, 'stacks.kinds.config'))
  await expect(page.getByText(text(info, 'stacks.unclearBy', { name: wide }))).toHaveCount(0)

  // Last, after the check: the browser itself reports the 404 in its console.
  await check()
  await page.goto(`/hosts/${host}/stacks/none`)
  await expect(page.getByRole('alert')).toContainText(text(info, 'errors.stack.not_found'))
})

/** A stack folder of this test alone, read again by the server on the next scan. */
function stackDir(name: string, files: Record<string, string>) {
  for (const [path, content] of Object.entries(files)) {
    mkdirSync(join(dir, name, path, '..'), { recursive: true })
    writeFileSync(join(dir, name, path), content)
  }
}

test('stacks: taking over into the repository, a finding of gitleaks, single files', async ({ page }, info) => {
  const check = await watch(page)
  const name = `take-${info.project.name}`
  stackDir(name, {
    'compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n',
    'app.conf': 'admin_password = e2e-Hk3m9Qz7\n',
    'notes.txt': 'what I did\n',
  })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  const table = page.getByRole('table', { name: text(info, 'host.tabs.stacks') })
  await table.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByText(text(info, 'stacks.meaning.not-in-repo'))).toBeVisible()

  // The proposal: the Compose file and the mounted file go in, the notes are offered only.
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  await expect(dialog).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.adopt.checked'))).toBeVisible()
  await expect(dialog.getByLabel(text(info, 'stacks.adopt.choiceFor', { path: 'app.conf' }))).toHaveValue('take')
  const notes = dialog.getByLabel(text(info, 'stacks.adopt.choiceFor', { path: 'notes.txt' }))
  await expect(notes).toHaveValue('skip')
  await notes.selectOption('ignore')
  await noOverflow(page)
  await targetsBigEnough(page)

  // gitleaks finds the password: nothing goes in, the dialog shows where, never the value.
  const submit = dialog.getByRole('button', { name: text(info, 'stacks.adopt.submit') })
  await submit.click()
  await expect(dialog.getByText(text(info, 'stacks.adopt.leaksIntro', { count: 1 }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.adopt.leakLine', { line: 1, rule: 'rosdock-password-assignment' }))).toBeVisible()
  expect(await page.content()).not.toContain('e2e-Hk3m9Qz7')
  await noOverflow(page)
  await targetsBigEnough(page)
  // Back to the choice, which is kept, and on again.
  await dialog.getByRole('button', { name: text(info, 'common.back') }).click()
  await expect(notes).toHaveValue('ignore')
  await submit.click()
  // Taking it over anyway needs a reason.
  await dialog.getByLabel(text(info, 'stacks.adopt.decide.reason')).check()
  await submit.click()
  await expect(dialog.getByText(text(info, 'stacks.adopt.reasonMissing', { path: 'app.conf' }))).toBeVisible()
  await dialog.getByLabel(text(info, 'stacks.adopt.reason', { path: 'app.conf' })).fill('An example value of the test')
  await submit.click()
  await expect(dialog).toBeHidden()
  const done = page.getByRole('status').filter({ hasText: text(info, 'stacks.adopt.done', { count: 2, ignored: 1 }) })
  await expect(done).toContainText(text(info, 'stacks.adopt.doneHidden', { files: 'app.conf' }))

  const files = page.getByRole('table', { name: text(info, 'stacks.files') })
  const row = (path: string) => files.getByRole('row').filter({ has: page.getByRole('rowheader', { name: path, exact: true }) })
  await expect(row('compose.yaml')).toContainText(text(info, 'stacks.fileStates.same'))
  await expect(row('app.conf')).toContainText(text(info, 'stacks.fileStates.same'))
  await expect(row('notes.txt')).toContainText(text(info, 'stacks.fileStates.ignored'))
  await expect(page.getByRole('button', { name: text(info, 'stacks.adopt.button') })).toHaveCount(0)

  // Later: a new file into the repository, another one ignored, and the host's version of a changed one.
  stackDir(name, { 'extra.yml': 'a: 1\n', 'todo.md': 'x\n', 'compose.yaml': 'services:\n  web:\n    image: nginx:1.30\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n' })
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await expect(row('extra.yml')).toContainText(text(info, 'stacks.fileStates.only-host'))
  await expect(row('compose.yaml')).toContainText(text(info, 'stacks.fileStates.differs'))
  await noOverflow(page)
  await targetsBigEnough(page)

  const one = page.getByRole('dialog', { name: text(info, 'stacks.adopt.titleFile') })
  await row('extra.yml').getByRole('button', { name: text(info, 'stacks.adopt.intoRepo') }).click()
  await expect(one.getByLabel(text(info, 'stacks.adopt.choiceFor', { path: 'extra.yml' }))).toHaveValue('take')
  await one.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(one).toBeHidden()
  await expect(row('extra.yml')).toContainText(text(info, 'stacks.fileStates.same'))
  await expect(page.getByRole('status').filter({ hasText: text(info, 'stacks.adopt.done', { count: 1, ignored: 0 }) })).toBeVisible()

  await row('todo.md').getByRole('button', { name: text(info, 'stacks.adopt.ignore') }).click()
  await expect(one.getByLabel(text(info, 'stacks.adopt.choiceFor', { path: 'todo.md' }))).toHaveValue('ignore')
  await one.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(one).toBeHidden()
  await expect(row('todo.md')).toContainText(text(info, 'stacks.fileStates.ignored'))

  await row('compose.yaml').getByRole('button', { name: text(info, 'stacks.adopt.hostVersion') }).click()
  await one.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(one).toBeHidden()
  await expect(row('compose.yaml')).toContainText(text(info, 'stacks.fileStates.same'))
  await expect(page.getByText(text(info, 'stacks.meaning.in-sync'))).toBeVisible()

  // The file taken over with a reason is a hidden finding, which leads to the stack.
  await page.goto(`/hosts/${host}/findings`)
  const finding = page.getByRole('listitem').filter({ hasText: text(info, 'findings.kinds.file', { name: `${name}/app.conf` }) })
  await expect(finding).toContainText('An example value of the test')
  expect(await page.content()).not.toContain('e2e-Hk3m9Qz7')
  await finding.getByRole('link', { name: text(info, 'findings.kinds.file', { name: `${name}/app.conf` }) }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await check()
})

// D-169: a Compose file named like a password that only docker compose -f uses: rosdock cannot
// tell it while the stack does not run; the button of the stack page and the box of the takeover
// write it into compose_files. A file of the list missing on the host is a finding.
test('stacks: a Compose file named like a password, in compose_files', async ({ page }, info) => {
  const check = await watch(page)
  const name = `cf-${info.project.name}`
  const other = `cft-${info.project.name}`
  stackDir(name, { 'compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n', 'credentials.yaml': 'services:\n  web:\n    environment: [A=1]\n' })
  stackDir(other, { 'compose.yaml': 'services:\n  db:\n    image: postgres:18\n', 'passwords.yaml': 'services: {}\n' })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  const table = page.getByRole('table', { name: text(info, 'host.tabs.stacks') })
  await table.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  const files = page.getByRole('table', { name: text(info, 'stacks.files') })
  const row = (path: string) => files.getByRole('row').filter({ has: page.getByRole('rowheader', { name: path, exact: true }) })
  await expect(row('credentials.yaml')).toContainText(text(info, 'stacks.kinds.secret'))
  await expect(page.getByText(text(info, 'stacks.compose.unsure', { files: 'credentials.yaml' }))).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)
  await page.getByRole('button', { name: text(info, 'stacks.compose.markButton', { path: 'credentials.yaml' }) }).click()
  await expect(page.getByRole('status').filter({ hasText: text(info, 'stacks.compose.marked', { files: 'credentials.yaml' }) })).toBeVisible()
  await expect(row('credentials.yaml')).toContainText(text(info, 'stacks.compose.alsoCompose'))
  await expect(page.getByText('compose.yaml, credentials.yaml', { exact: true })).toBeVisible()
  await expect(page.getByText(text(info, 'stacks.compose.unsure', { files: 'credentials.yaml' }))).toHaveCount(0)
  await noOverflow(page)
  await targetsBigEnough(page)

  // At the takeover: the box goes into compose_files in the same commit.
  await page.goto(`/hosts/${host}/stacks/${other}`)
  await expect(page.getByRole('heading', { level: 1, name: other })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: other }) })
  await dialog.getByLabel(text(info, 'stacks.compose.mark', { path: 'passwords.yaml' })).check()
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('status').filter({ hasText: text(info, 'stacks.adopt.doneCompose', { files: 'compose.yaml, passwords.yaml' }) })).toBeVisible()
  await expect(row('passwords.yaml')).toContainText(text(info, 'stacks.compose.alsoCompose'))

  // A file of the list that is gone from the host is a warning at the file of the stack.
  rmSync(join(dir, name, 'credentials.yaml'))
  await page.goto(`/hosts/${host}/stacks/${name}`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await expect(row('credentials.yaml')).toHaveCount(0)
  // The findings follow the scan a moment later.
  const missing = page.getByRole('listitem').filter({ hasText: text(info, 'findings.codes.stack.compose-file-missing.title') })
    .filter({ hasText: `${name}/_rosdock.yml` })
  await expect(async () => {
    await page.goto(`/hosts/${host}/findings`)
    await expect(missing).toBeVisible({ timeout: 3_000 })
  }).toPass({ timeout: 30_000 })
  await check()
})

// D-163: the password goes encrypted into the .env, the Compose file in the repository gets
// ${NAME}. encryption.spec.ts runs before and sets up the key.
test('stacks: a password taken over as a secret', async ({ page }, info) => {
  const check = await watch(page)
  const name = `secret-${info.project.name}`
  stackDir(name, {
    'compose.yaml': 'services:\n  db:\n    image: postgres:18\n    environment:\n      POSTGRES_PASSWORD: e2e-Pw8kq2Zx\n',
    '.env': 'TZ=UTC\n',
  })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  const submit = dialog.getByRole('button', { name: text(info, 'stacks.adopt.submit') })
  await submit.click()
  await expect(dialog.getByText(text(info, 'stacks.adopt.leakLine', { line: 5, rule: 'rosdock-password-assignment' }))).toBeVisible()

  // Proposed first, with a name from the key; a name that cannot stand in the .env is explained.
  await expect(dialog.getByLabel(text(info, 'stacks.adopt.decide.secret'))).toBeChecked()
  const field = dialog.getByLabel(text(info, 'stacks.adopt.secretName', { line: 5 }))
  await expect(field).toHaveValue('POSTGRES_PASSWORD')
  await expect(dialog.getByText(text(info, 'stacks.adopt.secretNameHint', { ref: '${POSTGRES_PASSWORD}' }))).toBeVisible()
  await field.fill('1 DB')
  await expect(dialog.getByText(text(info, 'stacks.adopt.nameForm'))).toBeVisible()
  await submit.click()
  await expect(dialog.getByText(text(info, 'stacks.adopt.nameInvalid', { path: 'compose.yaml', line: 5 }))).toBeVisible()
  await field.fill('DB_PASSWORD')
  await noOverflow(page)
  await targetsBigEnough(page)
  await submit.click()
  await expect(dialog).toBeHidden()
  const done = page.getByRole('status').filter({ hasText: text(info, 'stacks.adopt.done', { count: 2, ignored: 0 }) })
  await expect(done).toContainText(text(info, 'stacks.adopt.doneMoved', { names: 'DB_PASSWORD' }))

  // On the host the password still stands in the file: the same, with a hint.
  const row = page.getByRole('table', { name: text(info, 'stacks.files') }).getByRole('row')
    .filter({ has: page.getByRole('rowheader', { name: 'compose.yaml', exact: true }) })
  await expect(row).toContainText(text(info, 'stacks.fileStates.same'))
  await expect(row).toContainText(text(info, 'stacks.moved'))
  await expect(page.getByText(text(info, 'stacks.meaning.in-sync'))).toBeVisible()
  expect(await page.content()).not.toContain('e2e-Pw8kq2Zx')
  await noOverflow(page)
  await targetsBigEnough(page)
  await check()
})

// D-163 at the finding: a password taken over readable, with a reason, goes into the .env later.
test('stacks: a password in the repository taken over as a secret', async ({ page }, info) => {
  const check = await watch(page)
  const name = `later-${info.project.name}`
  stackDir(name, {
    'compose.yaml': 'services:\n  db:\n    image: postgres:18\n    environment:\n      POSTGRES_PASSWORD: e2e-Lt5wq9Rv\n',
    '.env': 'TZ=UTC\n',
  })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const adopt = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  const submit = adopt.getByRole('button', { name: text(info, 'stacks.adopt.submit') })
  await submit.click()
  await adopt.getByLabel(text(info, 'stacks.adopt.decide.reason')).check()
  await adopt.getByLabel(text(info, 'stacks.adopt.reason', { path: 'compose.yaml' })).fill('Moved later')
  await submit.click()
  await expect(adopt).toBeHidden()

  // The finding of the file offers to take the password over as a secret, and says that the
  // old value stays in the history of the repository.
  await page.goto(`/hosts/${host}/findings`)
  const where = text(info, 'findings.kinds.file', { name: `${name}/compose.yaml` })
  const finding = page.getByRole('listitem').filter({ hasText: where })
  await finding.getByRole('button', { name: text(info, 'stacks.move.open') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.move.title') })
  const field = dialog.getByLabel(text(info, 'stacks.move.name'))
  await expect(field).toHaveValue('POSTGRES_PASSWORD')
  await expect(dialog.getByText(text(info, 'stacks.move.history'))).toBeVisible()
  await field.fill('DB_PASSWORD')
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'stacks.move.submit') }).click()
  await expect(dialog).toBeHidden()
  // gitleaks checks the new commit in the background: then the finding is gone.
  await expect(async () => {
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: where })).toHaveCount(0, { timeout: 2_000 })
  }).toPass({ timeout: 60_000 })

  // On the host the password still stands in the file: the same, with a hint.
  await page.goto(`/hosts/${host}/stacks/${name}`)
  const row = page.getByRole('table', { name: text(info, 'stacks.files') }).getByRole('row')
    .filter({ has: page.getByRole('rowheader', { name: 'compose.yaml', exact: true }) })
  await expect(row).toContainText(text(info, 'stacks.fileStates.same'))
  await expect(row).toContainText(text(info, 'stacks.moved'))
  expect(await page.content()).not.toContain('e2e-Lt5wq9Rv')
  await check()
})

test('stacks: taking over all stacks of a host', async ({ page }, info) => {
  const check = await watch(page)
  const name = `all-${info.project.name}`
  stackDir(name, { 'compose.yaml': 'services:\n  app:\n    image: alpine:3.25\n' })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  const table = page.getByRole('table', { name: text(info, 'host.tabs.stacks') })
  const row = table.getByRole('row').filter({ has: page.getByRole('link', { name, exact: true }) })
  await expect(row).toContainText(text(info, 'stacks.states.not-in-repo'))

  // The button counts every stack with a folder that is not in the repository yet.
  const open = table.getByRole('row').filter({ hasText: text(info, 'stacks.states.not-in-repo') }).filter({ has: page.getByRole('link') })
  const count = await open.count()
  await page.getByRole('button', { name: text(info, 'stacks.adopt.all', { count }) }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.adopt.allTitle') })
  await expect(dialog).toContainText(name)
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'stacks.adopt.allSubmit') }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('status').first()).toBeVisible()
  await expect(row).toContainText(text(info, 'stacks.states.in-sync'))
  await check()
})

// B2.1: deploying a stack from the repository. The host of the test server cannot run Docker
// Compose, so the check of the host and the job are answered here; the pages are the real ones:
// the dialog with the access the services would get (D-176) and the stopped services (D-179),
// then the page of the job with its result and its log. A host that takes no deploy says why
// (D-184).
test('stacks: deploying, the page of the job, a host that takes no deploy', async ({ page }, info) => {
  const name = `deploy-${info.project.name}`
  // The deploy that needs a confirmation answers 409 on purpose.
  const check = await watch(page, new RegExp(`/api/stacks/[^/]+/${name}/deploy$`))
  stackDir(name, { 'compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n' })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  const table = page.getByRole('table', { name: text(info, 'host.tabs.stacks') })
  await table.getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByText(text(info, 'stacks.meaning.not-in-repo'))).toBeVisible()
  await expect(page.getByRole('table', { name: text(info, 'stacks.files') }).getByText('compose.yaml')).toBeVisible()
  // Not in the repository yet: nothing to deploy.
  await expect(page.getByRole('button', { name: text(info, 'stacks.deploy.button') })).toHaveCount(0)
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const adopt = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  await adopt.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(adopt).toBeHidden()
  await expect(page.getByText(text(info, 'stacks.meaning.in-sync'))).toBeVisible()

  const commit = '0123456789abcdef0123456789abcdef01234567'
  const bind = { service: 'web', kind: 'bind', detail: '/srv/data' }
  // A folder above the stacks directory: that service may change every stack.
  const above = { service: 'files', kind: 'bind', detail: join(dir, '..') }
  const socket = { service: 'ui', kind: 'bind', detail: '/var/run/docker.sock' }
  const job = '01KDEPLOYE2E0000000000000A'
  // The first check finds nothing new; by the click another deploy changed the last one, so
  // the server wants a confirmation, and the second check marks what is new (D-176).
  let previews = 0
  await page.route(`**/api/stacks/*/${name}/deploy/preview`, async (r) => {
    previews++
    await r.fulfill({
      json: {
        commit, last_commit: 'fedcba9876543210fedcba9876543210fedcba98', access: [bind, above, socket], gained: previews > 1 ? [bind] : [],
        stopped: ['worker'], running: ['web'], orphans: ['old-cache'],
      },
    })
  })
  await page.route(`**/api/stacks/*/${name}/deploy`, (r) => r.fulfill({ status: 409, json: { error: { code: 'deploy.confirm_needed', params: { count: '1' } } } }))
  let sent: { start_stopped?: boolean; remove_orphans?: boolean; allowed?: unknown[] } = {}
  await page.route(`**/api/confirm/stacks/*/${name}/deploy`, async (r) => {
    sent = r.request().postDataJSON() as typeof sent
    await r.fulfill({ status: 202, json: { job } })
  })
  const now = new Date().toISOString()
  await page.route(new RegExp(`/api/jobs/${job}$`), (r) => r.fulfill({
    json: {
      id: job, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'succeeded',
      created: now, expires: now, finished: now, log: true, data: { written: 1, restarted: ['web'], stopped: [] },
    },
  }))
  // Every page of the log: the page asks again after the first one when it reads the job again,
  // and the server of the test does not know this job.
  await page.route(new RegExp(`/api/jobs/${job}/log\\?after=\\d+$`), (r) => r.fulfill({
    json: new URL(r.request().url()).searchParams.get('after') === '0'
      ? { entries: [{ seq: 1, at: now, stream: 'stdout', text: ' Container web  Started\n<img src=x onerror="document.title=1">\n' }], next: 1, done: true }
      : { entries: [], next: 1, done: true },
  }))

  // The dialog: nothing new at first, then the new access, marked, and the stopped service, which may start too.
  await page.getByRole('button', { name: text(info, 'stacks.deploy.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.deploy.title', { stack: name }) })
  await expect(dialog.getByText(text(info, 'stacks.deploy.intro', { commit: '0123456', host }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.gained'), { exact: true })).toHaveCount(0)
  await dialog.getByRole('button', { name: text(info, 'stacks.deploy.submit') }).click()
  await expect(dialog.getByText(text(info, 'stacks.deploy.changed'))).toBeVisible()
  expect(previews).toBe(2)
  await expect(page).not.toHaveURL(/\/jobs\//)
  await expect(dialog.getByText(text(info, 'stacks.deploy.last', { commit: 'fedcba9' }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.kinds.bind', { detail: '/srv/data' }), { exact: false })).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.gained'), { exact: true })).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.gainedNotice', { count: 1 }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.allStacks', { service: 'files' }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.allStacks', { service: 'web' }))).toHaveCount(0)
  await expect(dialog.getByText(text(info, 'stacks.deploy.socket', { service: 'ui' }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.stopped', { services: 'worker' }))).toBeVisible()
  await dialog.getByLabel(text(info, 'stacks.deploy.startStopped')).check()
  // D-189: the containers of a service the files no longer have go only when ticked.
  await expect(dialog.getByText(text(info, 'stacks.deploy.orphans', { services: 'old-cache' }))).toBeVisible()
  await dialog.getByLabel(text(info, 'stacks.deploy.removeOrphans')).check()
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'stacks.deploy.submit') }).click()

  // The page of the job, which the deploy goes on to.
  await expect(page).toHaveURL(new RegExp(`/jobs/${job}$`))
  expect(sent.start_stopped).toBe(true)
  expect(sent.remove_orphans).toBe(true)
  expect(sent.allowed).toEqual([bind, above, socket])
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'jobs.title', { stack: name }) })).toBeVisible()
  const done = page.getByRole('status').filter({ hasText: text(info, 'jobs.done.title') })
  await expect(done).toContainText(text(info, 'jobs.done.files', { written: 1, removed: 0 }))
  await expect(done).toContainText(text(info, 'jobs.done.restarted', { services: 'web' }))
  await expect(page.getByText('Container web  Started')).toBeVisible()
  // What the host sends is text, never HTML.
  await expect(page.getByText('<img src=x onerror="document.title=1">')).toBeVisible()
  await expect(page.locator('pre img')).toHaveCount(0)
  await noOverflow(page)
  await targetsBigEnough(page)

  // A failed deploy names the step and leads back to the stack.
  const failed = '01KDEPLOYE2E0000000000000B'
  await page.route(new RegExp(`/api/jobs/${failed}$`), (r) => r.fulfill({
    json: {
      id: failed, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'failed',
      code: 'deploy.step_failed', params: { step: '<b>up</b>', exit_code: '1' }, created: now, expires: now, finished: now,
    },
  }))
  await page.goto(`/jobs/${failed}`)
  const why = page.getByRole('alert')
  await expect(why).toContainText(text(info, 'errors.deploy.step_failed', { step: '<b>up</b>', exit_code: '1' }))
  await expect(why.locator('b')).toHaveCount(0)
  await expect(page.getByText(text(info, 'jobs.noLog'))).toBeVisible()

  // A code that no job ends with shows as an unknown one, not as the text of another page.
  const odd = '01KDEPLOYE2E0000000000000C'
  await page.route(new RegExp(`/api/jobs/${odd}$`), (r) => r.fulfill({
    json: {
      id: odd, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'failed',
      code: 'auth.session.missing', created: now, expires: now, finished: now,
    },
  }))
  await page.goto(`/jobs/${odd}`)
  await expect(page.getByRole('alert')).toContainText(text(info, 'errors.unknown', { code: 'auth.session.missing' }))
  await page.getByRole('alert').getByRole('link', { name: text(info, 'jobs.toStack') }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()

  // Compose refuses the files: the dialog shows what it said, and there is nothing to send.
  await page.unroute(`**/api/stacks/*/${name}/deploy/preview`)
  await answer(page, `**/api/stacks/*/${name}/deploy/preview`, { commit, error: 'services.web.image: <b>must</b> be a string', access: [], gained: [], stopped: [], running: [] })
  await page.getByRole('button', { name: text(info, 'stacks.deploy.button') }).click()
  await expect(dialog.getByText('services.web.image: <b>must</b> be a string')).toBeVisible()
  await expect(dialog.locator('pre b')).toHaveCount(0)
  await expect(dialog.getByText(text(info, 'stacks.deploy.never'))).toBeVisible()
  await check.state()
  await expect(dialog.getByRole('button', { name: text(info, 'stacks.deploy.submit') })).toBeDisabled()
  await dialog.getByRole('button', { name: text(info, 'common.cancel') }).click()
  await expect(dialog).toBeHidden()

  // A stacks directory mounted read-only: no button, and both pages say what to change.
  await pretend<{ deploy?: string }>(page, new RegExp(`/api/(stacks/[^/]+/${name}|hosts/[^/]+/stacks)$`), (b) => ({ ...b, deploy: 'read_only' }))
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page.getByText(text(info, 'stacks.deploy.blocked.read_only'))).toBeVisible()
  await expect(page.getByRole('button', { name: text(info, 'stacks.deploy.button') })).toHaveCount(0)
  await page.goto(`/hosts/${host}/stacks`)
  await expect(page.getByText(text(info, 'stacks.deploy.blocked.read_only'))).toBeVisible()
  await check()
})

test('stacks: a deploy that stopped at files changed on the host, taking over and overwriting', async ({ page }, info) => {
  const name = `conflict-${info.project.name}`
  const check = await watch(page)
  stackDir(name, {
    'compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n',
    'app.conf': 'listen = 80\n',
  })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await expect(page.getByText(text(info, 'stacks.meaning.not-in-repo'))).toBeVisible()
  await expect(page.getByRole('table', { name: text(info, 'stacks.files') }).getByText('app.conf')).toBeVisible()
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const adopt = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  await adopt.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(adopt).toBeHidden()
  await expect(page.getByText(text(info, 'stacks.meaning.in-sync'))).toBeVisible()
  // Someone changes both files on the host after rosdock wrote them. rosdock has not read them
  // since: its last reading still says they match.
  stackDir(name, {
    'compose.yaml': 'services:\n  web:\n    image: nginx:1.30\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n',
    'app.conf': 'listen = 8080\n',
  })

  // The deploy stopped at them and wrote nothing (O-17); the host named what it has now.
  const commit = '0123456789abcdef0123456789abcdef01234567'
  const composeSum = 'a'.repeat(64)
  const job = '01KDEPLOYE2E0000000000000D'
  const next = '01KDEPLOYE2E0000000000000E'
  const now = new Date().toISOString()
  await page.route(new RegExp(`/api/jobs/${job}$`), (r) => r.fulfill({
    json: {
      id: job, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'failed',
      code: 'deploy.changed_on_host', created: now, expires: now, finished: now,
      data: { conflicts: [{ path: 'compose.yaml', sha256: composeSum }, { path: 'app.conf', sha256: 'b'.repeat(64) }] },
    },
  }))
  await page.route(new RegExp(`/api/jobs/${next}$`), (r) => r.fulfill({
    json: { id: next, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'queued', created: now, expires: now },
  }))
  await answer(page, `**/api/stacks/*/${name}/deploy/preview`, { commit, last_commit: commit, access: [], gained: [], stopped: [], running: ['web'], orphans: ['old'] })
  let sent: { overwrite?: unknown[] } = {}
  await page.route(`**/api/stacks/*/${name}/deploy`, async (r) => {
    sent = r.request().postDataJSON() as typeof sent
    await r.fulfill({ status: 202, json: { job: next } })
  })

  // The stack cannot be loaded at first: the page says so, and reads again on the button.
  let stackLoads = 0
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}$`), async (r) => {
    if (++stackLoads === 1) {
      await r.fulfill({ status: 429, json: { error: { code: 'http.rate_limited' } } })
    } else {
      await r.fallback()
    }
  })
  await page.goto(`/jobs/${job}`)
  await expect(page.getByRole('alert')).toContainText(text(info, 'errors.deploy.changed_on_host'))
  const box = page.locator('section', { has: page.getByRole('heading', { name: text(info, 'jobs.changed.title'), exact: true }) }).last()
  await expect(box.getByText(text(info, 'jobs.changed.intro'))).toBeVisible()
  await expect(box.getByText(text(info, 'jobs.changed.unread'))).toBeVisible()
  const item = (path: string) => box.getByRole('listitem').filter({ hasText: path })
  await expect(item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.take') })).toHaveCount(0)
  await box.getByRole('button', { name: text(info, 'jobs.changed.retry') }).click()
  // The last reading is older than the end of the job, so the host reads the files again first:
  // both differ, though the reading before said they match.
  await expect(box.getByText(text(info, 'jobs.changed.unread'))).toHaveCount(0)
  await expect(item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.take') })).toBeVisible()
  await expect(box.getByRole('button', { name: text(info, 'jobs.changed.overwrite', { count: 2 }) })).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  // The state of the host goes into the repository for one file.
  const one = page.getByRole('dialog', { name: text(info, 'stacks.adopt.titleFile') })
  await item('app.conf').getByRole('button', { name: text(info, 'jobs.changed.take') }).click()
  await expect(one.getByText('app.conf', { exact: true })).toBeVisible()
  await one.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(one).toBeHidden()
  await expect(item('app.conf')).toContainText(text(info, 'jobs.changed.taken'))

  // The other one is overwritten with the repository: the deploy names it with what the host has.
  await box.getByRole('button', { name: text(info, 'jobs.changed.overwrite', { count: 1 }) }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.deploy.title', { stack: name }) })
  const notice = dialog.locator('section', { hasText: text(info, 'stacks.deploy.overwriteTitle', { count: 1 }) })
  await expect(notice).toContainText(text(info, 'stacks.deploy.overwrite'))
  await expect(notice.getByText('compose.yaml', { exact: true })).toBeVisible()
  await expect(notice.getByText('app.conf')).toHaveCount(0)
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'stacks.deploy.submit') }).click()
  await expect(page).toHaveURL(new RegExp(`/jobs/${next}$`))
  expect(sent.overwrite).toEqual([{ path: 'compose.yaml', sha256: composeSum }])
  // Leftover containers named but not ticked: the body does not name them (an older agent refuses the field).
  expect(sent).not.toHaveProperty('remove_orphans')

  // Back on the stopped job: what matches now counts as settled, also after loading the page again.
  await page.goto(`/jobs/${job}`)
  await expect(item('app.conf')).toContainText(text(info, 'jobs.changed.taken'))
  await item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.take') }).click()
  await expect(one.getByText('compose.yaml', { exact: true })).toBeVisible()
  await one.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(one).toBeHidden()
  await expect(item('compose.yaml')).toContainText(text(info, 'jobs.changed.taken'))
  // Nothing left to overwrite: the deploy runs again as it is.
  await expect(box.getByRole('button', { name: text(info, 'jobs.changed.overwrite', { count: 1 }) })).toHaveCount(0)
  await box.getByRole('button', { name: text(info, 'jobs.changed.again') }).click()
  await expect(dialog.getByText(text(info, 'stacks.deploy.intro', { commit: '0123456', host }))).toBeVisible()
  await expect(dialog.getByText(text(info, 'stacks.deploy.overwrite'))).toHaveCount(0)
  await dialog.getByRole('button', { name: text(info, 'stacks.deploy.submit') }).click()
  await expect(page).toHaveURL(new RegExp(`/jobs/${next}$`))
  expect(sent.overwrite).toEqual([])

  // A file rosdock does not read from the host can only be overwritten.
  const unread = '01KDEPLOYE2E0000000000000F'
  await page.route(new RegExp(`/api/jobs/${unread}$`), (r) => r.fulfill({
    json: {
      id: unread, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'failed',
      code: 'deploy.changed_on_host', created: now, expires: now, finished: now, data: { conflicts: [{ path: 'db.key', sha256: 'c'.repeat(64) }] },
    },
  }))
  await page.goto(`/jobs/${unread}`)
  await expect(item('db.key')).toContainText(text(info, 'jobs.changed.cannotTake'))
  await expect(item('db.key').getByRole('button', { name: text(info, 'jobs.changed.take') })).toHaveCount(0)
  await expect(box.getByRole('button', { name: text(info, 'jobs.changed.overwrite', { count: 1 }) })).toBeVisible()

  // A file ignored in the dialog stays in the repository, and the deploy writes it: it stays one
  // to overwrite, and says so.
  stackDir(name, { 'app.conf': 'listen = 9090\n' })
  const ignoredJob = '01KDEPLOYE2E0000000000000H'
  const later = new Date().toISOString()
  await page.route(new RegExp(`/api/jobs/${ignoredJob}$`), (r) => r.fulfill({
    json: {
      id: ignoredJob, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'failed',
      code: 'deploy.changed_on_host', created: later, expires: later, finished: later, data: { conflicts: [{ path: 'app.conf', sha256: 'd'.repeat(64) }] },
    },
  }))
  await page.goto(`/jobs/${ignoredJob}`)
  await item('app.conf').getByRole('button', { name: text(info, 'jobs.changed.take') }).click()
  await one.getByLabel(text(info, 'stacks.adopt.choiceFor', { path: 'app.conf' })).selectOption('ignore')
  await one.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(one).toBeHidden()
  await expect(item('app.conf')).toContainText(text(info, 'jobs.changed.ignored'))
  await expect(box.getByRole('button', { name: text(info, 'jobs.changed.overwrite', { count: 1 }) })).toBeVisible()
  await expect(box.getByRole('button', { name: text(info, 'jobs.changed.again') })).toHaveCount(0)

  // A log whose cursor does not move on although the server says "more": shown once, then the
  // page stops asking.
  const looping = '01KDEPLOYE2E0000000000000G'
  await page.route(new RegExp(`/api/jobs/${looping}$`), (r) => r.fulfill({
    json: { id: looping, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'acked', created: now, expires: now, log: true },
  }))
  let logReads = 0
  await page.route(new RegExp(`/api/jobs/${looping}/log\\?after=\\d+$`), async (r) => {
    logReads++
    await r.fulfill({ json: { entries: [{ seq: 1, at: now, stream: 'stdout', text: 'Container web  Pulling\n' }], next: 1, more: true, done: false } })
  })
  await page.goto(`/jobs/${looping}`)
  await expect(page.getByText('Container web  Pulling')).toBeVisible()
  await expect.poll(() => logReads).toBeGreaterThanOrEqual(2)
  // Nothing asks again on its own: only a new event or the stream coming back reads once more,
  // where a loop would ask hundreds of times in this second.
  await page.waitForTimeout(1000)
  expect(logReads).toBeLessThanOrEqual(4)
  expect((await page.locator('pre').filter({ hasText: 'Pulling' }).innerText()).split('Pulling').length - 1).toBe(1)
  await check()
})

// O-17: before a file is overwritten, the page shows how it differs from the repository. The
// host reads it, gitleaks checks both sides first: a password never reaches the page, the .env is
// never shown. A file compared is overwritten as it was shown.
test('stacks: a file changed on the host, compared before it is overwritten', async ({ page }, info) => {
  const name = `compare-${info.project.name}`
  const check = await watch(page, new RegExp(`/api/stacks/[^/]+/${name}/compare$`))
  stackDir(name, {
    'compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n',
    'app.conf': 'listen = 80\n',
  })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const adopt = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  await adopt.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(adopt).toBeHidden()
  await expect(page.getByText(text(info, 'stacks.meaning.in-sync'))).toBeVisible()
  // Changed on the host since: a newer image, HTML in a comment, a password. The planted value
  // is joined at run time, so that the secret scan of the repository does not take it for a key;
  // its name is no password's, as the hash below is the one of the file, not of a password.
  const planted = ['Xq7vLm', '2pTr9zQ4'].join('')
  const composeNow = 'services:\n  web:\n    image: nginx:1.30 # <b>newer</b>\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n'
  const appNow = `listen = 80\npassword = "${planted}"\n`
  stackDir(name, { 'compose.yaml': composeNow, 'app.conf': appNow })

  const commit = '0123456789abcdef0123456789abcdef01234567'
  const job = '01KDEPLOYE2E0000000000000J'
  const next = '01KDEPLOYE2E0000000000000K'
  const now = new Date().toISOString()
  const appSum = 'b'.repeat(64)
  const envSum = 'c'.repeat(64)
  await page.route(new RegExp(`/api/jobs/${job}$`), (r) => r.fulfill({
    json: {
      id: job, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'failed',
      code: 'deploy.changed_on_host', created: now, expires: now, finished: now,
      // The host named compose.yaml before it changed once more.
      data: { conflicts: [{ path: 'compose.yaml', sha256: 'a'.repeat(64) }, { path: 'app.conf', sha256: appSum }, { path: '.env', sha256: envSum }] },
    },
  }))
  await page.route(new RegExp(`/api/jobs/${next}$`), (r) => r.fulfill({
    json: { id: next, class: 'queued', kind: 'stack.deploy', agent: host, stack: name, commit, actor: 'admin', status: 'queued', created: now, expires: now },
  }))
  await answer(page, `**/api/stacks/*/${name}/deploy/preview`, { commit, last_commit: commit, access: [], gained: [], stopped: [], running: ['web'] })
  let sent: { overwrite?: unknown[] } = {}
  await page.route(`**/api/stacks/*/${name}/deploy`, async (r) => {
    sent = r.request().postDataJSON() as typeof sent
    await r.fulfill({ status: 202, json: { job: next } })
  })

  await page.goto(`/jobs/${job}`)
  const box = page.locator('section', { has: page.getByRole('heading', { name: text(info, 'jobs.changed.title'), exact: true }) }).last()
  const item = (path: string) => box.getByRole('listitem').filter({ has: page.getByText(path, { exact: true }) })
  await expect(item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.take') })).toBeVisible()

  // The difference: what the host has now against the repository; HTML stays text.
  const first = page.waitForResponse((r) => r.url().endsWith('/compare'))
  await item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.show') }).click()
  const firstReply = await first
  expect(firstReply.status()).toBe(200)
  const compared = ((await firstReply.json()) as { commit: string }).commit
  expect(compared).not.toBe(commit)
  const diff = item('compose.yaml').getByRole('table', { name: text(info, 'ui.diff.label', { name: 'compose.yaml' }) })
  await expect(diff.getByText('image: nginx:1.30 # <b>newer</b>')).toBeVisible()
  await expect(diff.getByText('image: nginx:1.29')).toBeVisible()
  await expect(diff.locator('b')).toHaveCount(0)
  await expect(item('compose.yaml').getByText(text(info, 'jobs.changed.changedSince'))).toBeVisible()
  // The password is left out, its line still counts.
  await item('app.conf').getByRole('button', { name: text(info, 'jobs.changed.show') }).click()
  await expect(item('app.conf').getByText(text(info, 'ui.diff.hidden'))).toBeVisible()
  expect(await page.content()).not.toContain(planted)
  // Two differences open at once: each has a name of its own.
  await check.state()
  await item('app.conf').getByRole('button', { name: text(info, 'jobs.changed.hide') }).click()
  await expect(item('app.conf').getByRole('table')).toHaveCount(0)
  // The .env is never shown; after the refusal the button asks again.
  await item('.env').getByRole('button', { name: text(info, 'jobs.changed.show') }).click()
  await expect(item('.env').getByRole('alert')).toContainText(text(info, 'errors.compare.secret'))
  const again = page.waitForResponse((r) => r.url().endsWith('/compare'))
  await item('.env').getByRole('button', { name: text(info, 'jobs.changed.show') }).click()
  expect((await again).status()).toBe(409)
  await expect(item('.env').getByRole('alert')).toContainText(text(info, 'errors.compare.secret'))
  // Read again, but refused this time: compose.yaml is still overwritten as last seen, and the
  // page says so. While the host reads, the button to overwrite waits.
  await item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.hide') }).click()
  let release = () => {}
  const held = new Promise<void>((resolve) => { release = resolve })
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/compare$`), async (r) => {
    await held
    await r.fulfill({ status: 409, json: { error: { code: 'compare.unreadable' } } })
  })
  const overwrite = box.getByRole('button', { name: text(info, 'jobs.changed.overwrite', { count: 3 }) })
  await item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.show') }).click()
  await expect(overwrite).toBeDisabled()
  release()
  await expect(item('compose.yaml').getByRole('alert')).toContainText(text(info, 'errors.compare.unreadable'))
  // The commit is the one of the repository the comparison took, not the one of the job; the
  // .env, never compared, has no such line.
  await expect(item('compose.yaml').getByText(text(info, 'jobs.changed.lastSeen', { commit: compared.slice(0, 7) }))).toBeVisible()
  await expect(item('.env').getByText(text(info, 'jobs.changed.lastSeen', { commit: '@' }).split('@')[0])).toHaveCount(0)
  await expect(item('compose.yaml').getByRole('button', { name: text(info, 'jobs.changed.show') })).toBeVisible()
  await expect(overwrite).toBeEnabled()
  await noOverflow(page)
  await targetsBigEnough(page)

  // Overwritten: compose.yaml and app.conf as they were last shown, even if hidden again, and
  // the .env as the host named it. The deploy takes another commit than the one compared with,
  // and the dialog says so.
  await overwrite.click()
  const dialog = page.getByRole('dialog', { name: text(info, 'stacks.deploy.title', { stack: name }) })
  await expect(dialog.getByText(text(info, 'stacks.deploy.newer', { commit: '0123456' }))).toBeVisible()
  await dialog.getByRole('button', { name: text(info, 'stacks.deploy.submit') }).click()
  await expect(page).toHaveURL(new RegExp(`/jobs/${next}$`))
  const sum = (s: string) => createHash('sha256').update(s).digest('hex')
  expect(sent.overwrite).toEqual([{ path: 'compose.yaml', sha256: sum(composeNow) }, { path: 'app.conf', sha256: sum(appNow) }, { path: '.env', sha256: envSum }])
  await check()
})

// B2.2 (D-187): a deploy that watches its services after up, then what watching saw, on the page
// of the job and on the page of a container of the stack. The host of the test server cannot run
// Docker, so the server's answers are made up here.
test('stacks: watching after a deploy, on the page of the job and of a container', async ({ page }, info) => {
  const check = await watch(page)
  const job = '01KDEPLOYE2E0000000000000W'
  const now = new Date().toISOString()
  const base = {
    id: job, class: 'queued', kind: 'stack.deploy', agent: host, stack: 'shop', commit: '0123456789abcdef', actor: 'admin',
    created: now, expires: now, log: true,
  }
  const result = {
    result: 'errors', seconds: 120, incomplete: true, errors: 1, warnings: 1,
    services: [{ service: 'app', restarts: 2, problem: 'restarted', health: 'healthy' }, { service: 'db' }],
    lines: [
      { service: 'app', level: 'error', at: now, text: 'ERROR <img src=x onerror="document.title=1"> password=[hidden]' },
      { service: 'db', level: 'warn', text: 'WARN slow query' },
    ],
  }
  let shown: Record<string, unknown> = { ...base, status: 'acked', watching: true }
  await page.route(new RegExp(`/api/jobs/${job}$`), (r) => r.fulfill({ json: shown }))
  // Every page of the log: a job that still runs is read again once the live connection is up,
  // and then asks for the page after the first one, which the server of the test does not know.
  await page.route(new RegExp(`/api/jobs/${job}/log\\?after=\\d+$`), (r) => r.fulfill({
    json: new URL(r.request().url()).searchParams.get('after') === '0'
      ? { entries: [{ seq: 1, at: now, stream: 'rosdock', text: 'Watching the services\n' }], next: 1, done: true }
      : { entries: [], next: 1, done: true },
  }))

  // While it watches: said so, with no result yet.
  await signIn(page, info, `/jobs/${job}`)
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'jobs.title', { stack: 'shop' }) })).toBeVisible()
  await expect(page.getByRole('status').filter({ hasText: text(info, 'jobs.watching.title') })).toBeVisible()
  await expect(page.getByText(text(info, 'jobs.statuses.watching'), { exact: true }).first()).toBeVisible()
  await expect(page.getByRole('heading', { name: text(info, 'jobs.watched') })).toHaveCount(0)
  await noOverflow(page)

  // Done: the result, each service, and the lines as text.
  shown = { ...base, status: 'succeeded', finished: now, data: { written: 1, watch: result } }
  await page.reload()
  const box = page.locator('section').filter({ has: page.getByRole('heading', { name: text(info, 'jobs.watched') }) })
  await expect(box.locator('.watch-head').getByText(text(info, 'watch.results.errors'), { exact: true })).toBeVisible()
  await expect(box.getByText(text(info, 'watch.incomplete'))).toBeVisible()
  await expect(box.getByRole('row').filter({ hasText: 'app' })).toContainText(text(info, 'watch.problems.restarted'))
  await expect(box.getByText('ERROR <img src=x onerror="document.title=1"> password=[hidden]')).toBeVisible()
  await expect(page.locator('pre img')).toHaveCount(0)
  await expect(page.getByRole('status').filter({ hasText: text(info, 'jobs.watching.title') })).toHaveCount(0)
  await noOverflow(page)
  await targetsBigEnough(page)

  // The page of a container of the stack shows only its own service, and leads to the job. Its
  // project has another name than the stack: the stack is the one of its folder.
  await pretend<{ container: { labels?: Record<string, string> } }>(page, '**/api/hosts/*/containers/rosdock-sample-exited', (d) => {
    d.container.labels = {
      ...d.container.labels, 'com.docker.compose.project': 'shop-prod', 'com.docker.compose.service': 'db',
      'com.docker.compose.project.working_dir': '/opt/docker/shop',
    }
    return d
  })
  await pretend<{ stacks: unknown[] }>(page, new RegExp('/api/hosts/[^/]+/stacks$'), (d) => ({
    ...d, stacks: [...d.stacks, { name: 'shop', state: 'in-sync', dir: '/opt/docker/shop', project: 'shop-prod', containers: 2, running: 2 }],
  }))
  await page.route('**/api/stacks/*/shop/last-deploy', (r) => r.fulfill({ json: shown }))
  await page.goto(`/hosts/${host}/containers/rosdock-sample-exited`)
  const own = page.locator('section').filter({ has: page.getByRole('heading', { name: text(info, 'container.watch.title') }) })
  await expect(own.locator('.watch-head').getByText(text(info, 'watch.results.warnings'), { exact: true })).toBeVisible()
  await expect(own.getByText('WARN slow query')).toBeVisible()
  await expect(own.getByText('ERROR', { exact: false })).toHaveCount(0)
  await expect(own.getByRole('link', { name: text(info, 'container.watch.toJob') })).toHaveAttribute('href', `/jobs/${job}`)
  await noOverflow(page)
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})

test('stacks: the editor, a conflict, a finding of gitleaks, a new file, restoring', async ({ page }, info) => {
  const name = `edit-${info.project.name}`
  const check = await watch(page)
  stackDir(name, { 'compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n    volumes:\n      - ./app.conf:/etc/app.conf:ro\n', 'app.conf': 'level = info\n' })
  await signIn(page, info, `/hosts/${host}/stacks`)
  await page.getByRole('button', { name: text(info, 'stacks.readAgain') }).click()
  await page.getByRole('table', { name: text(info, 'host.tabs.stacks') }).getByRole('link', { name, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  // Not in the repository yet: nothing to edit.
  await expect(page.getByRole('link', { name: text(info, 'editor.button') })).toHaveCount(0)
  await page.getByRole('button', { name: text(info, 'stacks.adopt.button') }).click()
  const adopt = page.getByRole('dialog', { name: text(info, 'stacks.adopt.title', { stack: name }) })
  await adopt.getByRole('button', { name: text(info, 'stacks.adopt.submit') }).click()
  await expect(adopt).toBeHidden()

  // A deleted file, which the real repository of the test does not have.
  await pretend<{ deleted: unknown[] }>(page, new RegExp(`/api/stacks/[^/]+/${name}/files$`), (b) => ({
    ...b, deleted: [{ path: 'old.env.example', commit: '0123456789abcdef0123456789abcdef01234567', at: new Date().toISOString() }],
  }))
  await page.getByRole('link', { name: text(info, 'editor.button') }).click()
  await expect(page).toHaveURL(new RegExp(`/stacks/${name}/files$`))
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'editor.title', { stack: name }) })).toBeVisible()
  const files = page.getByRole('table', { name: text(info, 'stacks.files') })
  const row = (path: string) => files.getByRole('row').filter({ has: page.getByRole('rowheader', { name: path, exact: true }) })
  await expect(row('compose.yaml')).toBeVisible()
  await expect(row('app.conf')).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  // Opening a file: CodeMirror in its shadow root, under the strict CSP (watch reports any violation).
  await row('compose.yaml').getByRole('button', { name: text(info, 'editor.open') }).click()
  const editor = page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'compose.yaml' }) })
  await expect(editor).toContainText('image: nginx:1.29')
  // The keys of YAML have a colour of their own: the styles of CodeMirror reached its shadow root.
  const colours = await page.locator('.cm-content').evaluate((el) => {
    const spans = [...el.querySelectorAll('.cm-line span')].map((s) => getComputedStyle(s).color)
    return { text: getComputedStyle(el).color, spans }
  })
  expect(colours.spans.some((c) => c !== colours.text)).toBe(true)
  await editor.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# TOKEN: x')
  await expect(row('compose.yaml')).toContainText(text(info, 'editor.states.changed'))
  await expect(page.getByText(text(info, 'editor.pending', { count: 1 }))).toBeVisible()
  const oid = (await (await page.request.get(`/api/stacks/${host}/${name}/files/compose.yaml`)).json() as { oid: string }).oid

  // Saving: a conflict first, then a finding of gitleaks, then the commit.
  const empty = { saved: [], deleted: [], conflicts: [], leaks: [], hidden: [] }
  const sent: { base: string; files: { path: string; oid: string; content: string }[]; reasons?: Record<string, string> }[] = []
  const answers = [
    { ...empty, conflicts: [{ path: 'compose.yaml', oid: 'a'.repeat(40) }] },
    { ...empty, leaks: [{ path: 'compose.yaml', line: 5, rule: 'generic-api-key' }] },
    { ...empty, leaks: [{ path: 'compose.yaml', line: 6, rule: 'generic-api-key' }] },
    { ...empty, error: 'services.web.environment must be a mapping\n<img src=x onerror="document.title=1">' },
    { ...empty, commit: 'b'.repeat(40), saved: ['compose.yaml'], hidden: ['compose.yaml'], objects: { 'compose.yaml': 'e'.repeat(40) } },
    { ...empty, conflicts: [{ path: 'compose.yaml', oid: 'c'.repeat(40) }] },
    { ...empty, commit: 'd'.repeat(40), saved: ['compose.yaml'], objects: { 'compose.yaml': 'f'.repeat(40) } },
  ]
  // The answer of the commit waits, to type on while saving runs.
  let release = () => {}
  const held = new Promise<void>((r) => (release = r))
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/files$`), async (r) => {
    if (r.request().method() !== 'PUT') {
      await r.fallback()
      return
    }
    sent.push(r.request().postDataJSON() as (typeof sent)[number])
    if (sent.length === 5) {
      await held
    }
    await r.fulfill({ json: answers[sent.length - 1] })
  })
  // Reading the version of the repository fails once: nothing to keep before it was seen.
  let busyOnce = true
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/files/compose\\.yaml$`), async (r) => {
    if (busyOnce && r.request().method() === 'GET') {
      busyOnce = false
      await r.fulfill({ status: 429, json: { error: { code: 'http.too_many_requests' } } })
      return
    }
    await r.fallback()
  })
  const save = page.getByRole('button', { name: text(info, 'editor.save'), exact: true })
  await save.click()
  await expect(page.getByRole('heading', { name: text(info, 'editor.conflicts.title') })).toBeVisible()
  await expect(page.getByText(text(info, 'editor.conflicts.unread'))).toBeVisible()
  await expect(page.getByRole('button', { name: text(info, 'editor.conflicts.keepMine') })).toHaveCount(0)
  await page.getByRole('button', { name: text(info, 'editor.conflicts.readAgain') }).click()
  expect(sent[0].files).toEqual([{ path: 'compose.yaml', oid, content: expect.stringContaining('TOKEN: x') }])
  expect(sent[0].base).toMatch(/^[0-9a-f]{40}$/)
  // Both versions, side by side, and what was typed stays at the next save.
  await expect(page.getByText(text(info, 'editor.conflicts.theirs'), { exact: true }).first()).toBeVisible()
  await page.getByRole('button', { name: text(info, 'editor.conflicts.keepMine') }).click()
  await noOverflow(page)
  await save.click()
  expect(sent[1].files[0].oid).toBe('a'.repeat(40))
  await expect(page.getByRole('heading', { name: text(info, 'editor.leaks.title') })).toBeVisible()
  await expect(page.getByText(text(info, 'stacks.adopt.leakLine', { line: 5, rule: 'generic-api-key' }))).toBeVisible()
  await save.click()
  await expect(page.getByText(text(info, 'editor.leaks.reasonMissing', { path: 'compose.yaml' }))).toBeVisible()
  expect(sent).toHaveLength(2)
  // A reason covers only the findings shown: changed since, the file is checked again without it.
  const reason = page.getByLabel(text(info, 'stacks.adopt.reason', { path: 'compose.yaml' }))
  await reason.fill('An example value')
  await editor.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# more')
  await save.click()
  await expect(page.getByText(text(info, 'stacks.adopt.leakLine', { line: 6, rule: 'generic-api-key' }))).toBeVisible()
  expect(sent[2].reasons).toBeUndefined()
  await expect(reason).toHaveValue('')
  await reason.fill('An example value')
  await save.click()
  expect(sent[3].reasons).toEqual({ 'compose.yaml': 'An example value' })
  // What Compose said is text, never HTML.
  await expect(page.getByText(text(info, 'editor.composeTitle'))).toBeVisible()
  await expect(page.getByText('<img src=x onerror="document.title=1">', { exact: false })).toBeVisible()
  await expect(page.locator('.stack-files-error img')).toHaveCount(0)
  // Typed while saving runs: saved is what was sent, the rest stays a change.
  await save.click()
  await editor.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# late')
  release()
  await expect(page.getByText(text(info, 'editor.saved', { saved: 1, deleted: 0 }))).toBeVisible()
  await expect(page.getByText(text(info, 'editor.savedHidden', { files: 'compose.yaml' }))).toBeVisible()
  expect(sent[4].files[0].content).not.toContain('# late')
  await expect(row('compose.yaml')).toContainText(text(info, 'editor.states.changed'))
  await expect(page.getByText(text(info, 'editor.pending', { count: 1 }))).toBeVisible()

  // Another conflict: taking the version of the repository drops what was typed.
  await editor.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# second')
  await save.click()
  // Saved against the object the commit holds, not one of a list read later.
  expect(sent[5].files[0].oid).toBe('e'.repeat(40))
  await expect(page.getByRole('heading', { name: text(info, 'editor.conflicts.title') })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'editor.conflicts.takeTheirs') }).click()
  await expect(page.getByRole('heading', { name: text(info, 'editor.conflicts.title') })).toHaveCount(0)
  await expect(editor).not.toContainText('# second')
  await expect(page.getByText(text(info, 'editor.pending', { count: 1 }))).toHaveCount(0)
  // Save and deploy: saved against the version taken, then the dialog of deploying opens.
  await answer(page, `**/api/stacks/*/${name}/deploy/preview`, { commit: 'd'.repeat(40), access: [], gained: [], stopped: ['web'], running: [], orphans: ['old'] })
  await editor.click()
  await page.keyboard.press('ControlOrMeta+End')
  await page.keyboard.type('# third')
  await page.getByRole('button', { name: text(info, 'editor.saveDeploy') }).click()
  expect(sent[6].files).toEqual([{ path: 'compose.yaml', oid: 'c'.repeat(40), content: expect.stringContaining('# third') }])
  const deploying = page.getByRole('dialog', { name: text(info, 'stacks.deploy.title', { stack: name }) })
  await expect(deploying.getByText(text(info, 'stacks.deploy.intro', { commit: 'ddddddd', host }))).toBeVisible()
  // Nothing starts, so leftover containers stay too (D-189): said, not offered.
  await expect(deploying.getByText(text(info, 'stacks.deploy.orphansStay'))).toBeVisible()
  await expect(deploying.getByLabel(text(info, 'stacks.deploy.removeOrphans'))).toHaveCount(0)
  await deploying.getByLabel(text(info, 'stacks.deploy.startStopped')).check()
  await expect(deploying.getByLabel(text(info, 'stacks.deploy.removeOrphans'))).not.toBeChecked()
  await page.keyboard.press('Escape')
  await expect(deploying).toBeHidden()

  // A new file and a deletion, then all discarded. Escape closes the dialog without a file.
  await page.getByRole('button', { name: text(info, 'editor.new.button') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'editor.new.title') })
  await expect(dialog).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await page.getByRole('button', { name: text(info, 'editor.new.button') }).click()
  await dialog.getByLabel(text(info, 'editor.new.path')).fill('../out.txt')
  await dialog.getByRole('button', { name: text(info, 'editor.new.add') }).click()
  await expect(dialog.getByText(text(info, 'editor.new.form'))).toBeVisible()
  await dialog.getByLabel(text(info, 'editor.new.path')).fill('conf/new.yml')
  await dialog.getByRole('button', { name: text(info, 'editor.new.add') }).click()
  await expect(dialog).toBeHidden()
  const fresh = page.getByRole('textbox', { name: text(info, 'editor.textOf', { path: 'conf/new.yml' }) })
  await expect(fresh).toBeVisible()
  await expect(row('conf/new.yml')).toContainText(text(info, 'editor.states.new'))
  // A new file dropped in the list or above its text is gone again.
  const addNew = async () => {
    await page.getByRole('button', { name: text(info, 'editor.new.button') }).click()
    await dialog.getByLabel(text(info, 'editor.new.path')).fill('conf/new.yml')
    await dialog.getByRole('button', { name: text(info, 'editor.new.add') }).click()
    await expect(dialog).toBeHidden()
  }
  await row('conf/new.yml').getByRole('button', { name: text(info, 'editor.drop') }).click()
  await expect(row('conf/new.yml')).toHaveCount(0)
  await addNew()
  await page.getByRole('button', { name: text(info, 'editor.drop') }).last().click()
  await expect(row('conf/new.yml')).toHaveCount(0)
  // A file closed stays in the list with its change and opens again.
  await addNew()
  await page.getByRole('button', { name: text(info, 'editor.close') }).click()
  await expect(fresh).toHaveCount(0)
  await expect(row('conf/new.yml')).toContainText(text(info, 'editor.states.new'))
  await row('conf/new.yml').getByRole('button', { name: text(info, 'editor.open') }).click()
  await expect(fresh).toBeVisible()
  await row('app.conf').getByRole('button', { name: text(info, 'editor.delete') }).click()
  await expect(row('app.conf')).toContainText(text(info, 'editor.states.deleting'))
  // Not deleting after all, then deleting again.
  await row('app.conf').getByRole('button', { name: text(info, 'editor.keep') }).click()
  await expect(row('app.conf')).not.toContainText(text(info, 'editor.states.deleting'))
  await row('app.conf').getByRole('button', { name: text(info, 'editor.delete') }).click()
  await expect(row('app.conf')).toContainText(text(info, 'editor.states.deleting'))
  await expect(page.getByText(text(info, 'editor.pending', { count: 2 }))).toBeVisible()
  // Restoring waits for the open changes.
  const gone = page.getByRole('table', { name: text(info, 'editor.deleted.title') }).getByRole('row').filter({ hasText: 'old.env.example' })
  const restore = gone.getByRole('button', { name: text(info, 'editor.deleted.restore') })
  await expect(restore).toBeDisabled()
  await noOverflow(page)
  await targetsBigEnough(page)
  await page.getByRole('button', { name: text(info, 'editor.discardAll') }).click()
  await expect(page.getByText(text(info, 'editor.pending', { count: 2 }))).toHaveCount(0)

  // Restoring a deleted file: a finding first, then with a reason.
  const restores: { path: string; reasons?: Record<string, string> }[] = []
  await page.route(new RegExp(`/api/stacks/[^/]+/${name}/files/restore$`), async (r) => {
    restores.push(r.request().postDataJSON() as (typeof restores)[number])
    await r.fulfill({
      json: restores.length === 1
        ? { ...empty, leaks: [{ path: 'old.env.example', line: 1, rule: 'generic-api-key' }] }
        : { ...empty, commit: 'c'.repeat(40), saved: ['old.env.example'], hidden: ['old.env.example'] },
    })
  })
  await restore.click()
  await expect(page.getByRole('heading', { name: text(info, 'editor.leaks.title') })).toBeVisible()
  await page.getByLabel(text(info, 'stacks.adopt.reason', { path: 'old.env.example' })).fill('Only an example')
  await gone.getByRole('button', { name: text(info, 'editor.deleted.restoreWith') }).click()
  expect(restores).toEqual([{ path: 'old.env.example' }, { path: 'old.env.example', reasons: { 'old.env.example': 'Only an example' } }])
  await expect(page.getByText(text(info, 'editor.saved', { saved: 1, deleted: 0 }))).toBeVisible()
  await check()
})
