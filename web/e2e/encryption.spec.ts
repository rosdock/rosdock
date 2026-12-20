import { readFileSync } from 'node:fs'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// Stage B3 in the browser: the encryption of the .env files (prompt 6.8, D-152 to D-155).
// First against the real server: create the key, confirm its backup, add an emergency key and
// remove it. Then the states that need a Git remote or encrypted files, with answers of the
// server that the test makes up. The projects share one server, so the first one sets it up.

const password = process.env.E2E_PASSWORD ?? ''

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

async function reconfirm(page: Page, info: TestInfo) {
  const dialog = page.getByRole('dialog', { name: text(info, 'reconfirm.title') })
  await expect(dialog).toBeVisible()
  await dialog.getByLabel(text(info, 'reconfirm.password')).fill(password)
  await dialog.getByRole('button', { name: text(info, 'reconfirm.submit') }).click()
  await expect(dialog).toBeHidden()
}

async function looksRight(page: Page) {
  await noOverflow(page)
  await targetsBigEnough(page)
}

/** A public key whose private half nobody has kept. */
const publicKey = readFileSync(new URL('./age-public-key.txt', import.meta.url), 'utf8').trim()

test('encryption: key, backup, emergency key', async ({ page }, info) => {
  const check = await watch(page, /\/api\/confirm\/secrets\/recipients$/)
  await signIn(page, info, '/settings')
  await page.getByRole('link', { name: text(info, 'encryption.title') }).click()
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'encryption.title') })).toBeVisible()
  const create = page.getByRole('button', { name: text(info, 'encryption.key.create') })
  const ready = page.getByText(text(info, 'encryption.key.ready'), { exact: true })
  await expect(create.or(ready)).toBeVisible()
  let asked = false
  if (await create.isVisible()) {
    await looksRight(page)
    await create.click()
    await reconfirm(page, info)
    asked = true
    await expect(page.getByText(text(info, 'encryption.key.saveTitle'))).toBeVisible()
    await expect(page.getByText('docker exec rosdock-server rosdock-server age-key show')).toBeVisible()
    await page.getByRole('button', { name: text(info, 'encryption.copyCommand') }).click()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'encryption.key.confirm') }).click()
  }
  await expect(ready).toBeVisible()
  if (asked) {
    // Later projects find the .env files that stacks.spec.ts took over.
    await expect(page.getByText(text(info, 'encryption.files.empty'))).toBeVisible()
  }

  // Wrong keys are explained while typing.
  const name = `Emergency ${info.project.name}`
  const key = page.getByLabel(text(info, 'encryption.people.newKey'), { exact: true })
  const add = page.getByRole('button', { name: text(info, 'encryption.people.add'), exact: true })
  await page.getByLabel(text(info, 'encryption.people.newName'), { exact: true }).fill(name)
  for (const [value, problem] of [
    ['AGE-SECRET-KEY-PQ-1EXAMPLE', 'private'],
    ['age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p', 'classic'],
    ['age1pq1short', 'invalid'],
  ] as const) {
    await key.fill(value)
    await expect(page.getByText(text(info, `encryption.people.keyProblem.${problem}`))).toBeVisible()
    await expect(add).toBeDisabled()
  }
  await looksRight(page)
  // The right form but damaged: the server refuses it.
  await key.fill(publicKey.slice(0, -1) + (publicKey.endsWith('q') ? 'p' : 'q'))
  await add.click()
  if (!asked) {
    await reconfirm(page, info)
  }
  await expect(page.getByRole('alert')).toContainText(text(info, 'errors.secrets.recipient.invalid'))
  await key.fill(publicKey)
  await add.click()
  await expect(page.getByText(text(info, 'encryption.people.addedDone', { name }))).toBeVisible()
  await expect(page.getByRole('table', { name: text(info, 'encryption.people.title') })).toContainText(name)
  await looksRight(page)
  await page.getByRole('button', { name: text(info, 'encryption.people.remove', { name }) }).click()
  await expect(page.getByText(text(info, 'encryption.people.removedDone', { name }))).toBeVisible()
  await expect(page.getByText(text(info, 'encryption.people.onlyOwn'))).toBeVisible()
  await check()
})

const id = (c: string) => c.repeat(32)
const own = { key: 'age1pq1own', id: id('a'), name: 'rosdock', own: true, refused: false, added: '2026-12-01T10:00:00Z', added_by: 'admin' }
const emergency = { ...own, key: 'age1pq1second', id: id('b'), name: 'Laptop', own: false }
const stranger = { key: 'age1pq1third', id: id('c'), name: '', own: false, refused: false }
const base = { mode: 'encrypted', state: 'ready', key_source: 'file', classic: false, recipients: [own, emergency], files: [] as object[], stray_configs: [] as string[] }

test('encryption: files, changed keys and what can be wrong', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/settings')
  await expect(page.getByRole('heading', { level: 1, name: text(info, 'settings.title') })).toBeVisible()
  let answer: object = base
  const sent: [string, unknown][] = []
  let skipped: string[] = []
  await pretend(page, '**/api/secrets', () => answer)
  await page.route(/\/api\/(confirm\/)?secrets\/.+/, async (route) => {
    const r = route.request()
    const path = new URL(r.url()).pathname
    sent.push([`${r.method()} ${path}`, r.postDataJSON()])
    // The actions on the keys name the files they could not encrypt again.
    await route.fulfill(path.startsWith('/api/confirm/') ? { json: { skipped } } : { status: 204 })
  })
  const show = async (a: object) => {
    answer = { ...base, ...a }
    await page.goto('/settings/encryption')
    await expect(page.getByRole('heading', { level: 1, name: text(info, 'encryption.title') })).toBeVisible()
  }

  // Readable files: one, then all of them.
  await show({
    files: [
      { path: 'nas/shop/.env', state: 'plain' }, { path: 'nas/wiki/.env', state: 'outdated' }, { path: 'nas/mail/.env', state: 'encrypted' },
      { path: 'nas/old/.env', state: 'foreign' }, { path: 'nas/lost/.env', state: 'unreadable' }, { path: 'nas/half/.env', state: 'partly' },
      { path: 'nas/link/.env', state: 'invalid' },
    ],
  })
  await expect(page.getByText(text(info, 'encryption.files.readableTitle'))).toBeVisible()
  await looksRight(page)
  await page.getByRole('button', { name: text(info, 'encryption.files.encryptOne', { path: 'nas/shop/.env' }) }).click()
  await expect(page.getByText(text(info, 'encryption.files.done', { count: 1 }))).toBeVisible()
  await page.getByRole('button', { name: text(info, 'encryption.files.encryptAll', { count: 3 }) }).click()
  await expect(page.getByText(text(info, 'encryption.files.done', { count: 3 }))).toBeVisible()
  expect(sent.splice(0)).toEqual([
    ['POST /api/secrets/encrypt', { paths: ['nas/shop/.env'] }],
    ['POST /api/secrets/encrypt', { paths: ['nas/shop/.env', 'nas/wiki/.env', 'nas/half/.env'] }],
  ])
  // A file that is encrypted another way can still show a password to everybody.
  await show({ files: [{ path: 'nas/old/.env', state: 'foreign', readable: true }] })
  await expect(page.getByText(text(info, 'encryption.files.readableTitle'))).toBeVisible()
  await expect(page.getByText(text(info, 'encryption.files.lostTitle'))).toBeVisible()

  // A key is added and removed.
  const valid = `age1pq1${'q'.repeat(1952)}`
  // A private key in the field of the name never leaves the browser.
  await page.getByLabel(text(info, 'encryption.people.newName'), { exact: true }).fill('AGE-SECRET-KEY-PQ-1QQQQ')
  await page.getByLabel(text(info, 'encryption.people.newKey'), { exact: true }).fill(valid)
  await expect(page.getByText(text(info, 'encryption.people.nameProblem'))).toBeVisible()
  await expect(page.getByRole('button', { name: text(info, 'encryption.people.add'), exact: true })).toBeDisabled()
  await page.getByLabel(text(info, 'encryption.people.newName'), { exact: true }).fill('Tablet')
  await page.getByLabel(text(info, 'encryption.people.newKey'), { exact: true }).fill(valid)
  await page.getByRole('button', { name: text(info, 'encryption.people.add'), exact: true }).click()
  await expect(page.getByText(text(info, 'encryption.people.addedDone', { name: 'Tablet' }))).toBeVisible()
  // Removing a key names the files that it may still open.
  skipped = ['nas/old/.env']
  await page.getByRole('button', { name: text(info, 'encryption.people.remove', { name: 'Laptop' }) }).click()
  await expect(page.getByText(text(info, 'encryption.people.removedDone', { name: 'Laptop' }))).toBeVisible()
  await expect(page.getByText(text(info, 'encryption.skipped.title'))).toBeVisible()
  await expect(page.locator('.ui-notice code', { hasText: 'nas/old/.env' })).toBeVisible()
  await looksRight(page)
  skipped = []
  expect(sent.splice(0)).toEqual([
    ['POST /api/confirm/secrets/recipients', { name: 'Tablet', key: valid }],
    [`DELETE /api/confirm/secrets/recipients/${id('b')}`, null],
  ])

  // A change from the remote: the repository page leads here, a person decides what is shown.
  answer = { ...base, review: { added: [stranger], removed: [emergency] } }
  await page.goto('/repo')
  await page.getByRole('link', { name: text(info, 'repo.secretsLink') }).click()
  await expect(page.getByText(text(info, 'encryption.review.askTitle'))).toBeVisible()
  await looksRight(page)
  await page.getByRole('button', { name: text(info, 'encryption.review.accept') }).click()
  await expect(page.getByText(text(info, 'encryption.review.accepted'))).toBeVisible()
  await page.getByRole('button', { name: text(info, 'encryption.review.reject') }).click()
  await expect(page.getByText(text(info, 'encryption.review.rejected'))).toBeVisible()
  expect(sent.splice(0)).toEqual([
    ['POST /api/confirm/secrets/recipients/review', { accept: true, shown: [id('c'), id('b')] }],
    ['POST /api/confirm/secrets/recipients/review', { accept: false, shown: [id('c'), id('b')] }],
  ])
  // What can never be accepted has no button for it.
  for (const review of [{ added: [{ ...stranger, refused: true }], removed: [] }, { added: [], removed: [own] }]) {
    await show({ review })
    await expect(page.getByRole('button', { name: text(info, 'encryption.review.reject') })).toBeVisible()
    await expect(page.getByRole('button', { name: text(info, 'encryption.review.accept') })).toHaveCount(0)
  }
  await show({ review: { added: [], removed: [], problem: 'foreign' } })
  await expect(page.getByText(text(info, 'encryption.review.foreign'))).toBeVisible()
  await expect(page.getByRole('button', { name: text(info, 'encryption.review.reject') })).toHaveCount(0)

  // A settings file of sops in a subfolder would replace the one rosdock checks.
  await show({ stray_configs: ['nas/shop/.sops.yaml'] })
  await expect(page.getByText(text(info, 'encryption.files.strayTitle'))).toBeVisible()
  await expect(page.locator('.ui-notice code', { hasText: 'nas/shop/.sops.yaml' })).toBeVisible()
  await looksRight(page)

  // After a reinstall the keys of the repository are shown before anybody confirms them.
  await show({ state: 'unconfirmed', recipients: [own, stranger] })
  await expect(page.getByText(text(info, 'encryption.key.others'))).toBeVisible()
  await looksRight(page)
  await page.getByRole('button', { name: text(info, 'encryption.key.confirm') }).click()
  await expect(page.getByText(text(info, 'encryption.key.confirmed'))).toBeVisible()
  expect(sent.splice(0)).toEqual([['POST /api/confirm/secrets/key-backed-up', { shown: [id('a'), id('c')] }]])

  for (const [a, key] of [
    [{ state: 'off', mode: 'off', recipients: [] }, 'encryption.key.off'],
    [{ state: 'off', mode: 'plaintext', recipients: [] }, 'encryption.key.plaintext'],
    [{ state: 'key_missing', recipients: [] }, 'encryption.key.missing'],
    [{ state: 'classic', recipients: [] }, 'encryption.key.classic'],
  ] as const) {
    await show(a)
    await expect(page.getByText(text(info, key))).toBeVisible()
    await looksRight(page)
  }
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})
