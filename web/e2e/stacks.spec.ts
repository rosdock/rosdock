import { appendFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage B1 in the browser: the stacks of the own host from its folder (playwright.config.ts
// writes it) and from Docker, one stack with its files, and reading them again after a change
// (prompt 6.3, 6.4, D-150, D-151).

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

  // Last, after the check: the browser itself reports the 404 in its console.
  await check()
  await page.goto(`/hosts/${host}/stacks/none`)
  await expect(page.getByRole('alert')).toContainText(text(info, 'errors.stack.not_found'))
})
