import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { navTo, noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage A4.3.2 in the browser: the page "Findings" from the navigation with its filters, the
// tab of the own host, and a finding hidden with a reason and shown again (D-118, D-122); in
// every size and both languages. The recording has an open route (status.example.org) that is
// a warning, as the host is not set as reachable from the internet (D-119). Showing it again
// at the end takes the entry out of the file of the host, so later tests find it as before.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
const object = 'status.example.org'

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
  await expect(page.getByRole('navigation', { name: text(info, 'nav.label') })).toBeVisible()
}

async function looksRight(page: Page) {
  await noOverflow(page)
  await targetsBigEnough(page)
}

/** cleanUp shows the finding again over the API: after a failure, so that the tests that
 *  follow start as before. */
async function cleanUp(page: Page) {
  await page.evaluate(
    async ([h, o]) => {
      const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
      const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
      await fetch(`/api/hosts/${encodeURIComponent(h)}/findings/show`, { method: 'POST', headers, body: JSON.stringify({ code: 'route.open', kind: 'route', object: o }) })
    },
    [host, object],
  )
}

test('findings: the page, the tab of the host, hide and show again', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/')
  try {
    await navTo(page, info, 'findings')
    await expect(page).toHaveURL(/\/findings$/)
    await expect(page.getByRole('heading', { name: text(info, 'findings.title'), level: 1 })).toBeVisible()
    const title = text(info, 'findings.codes.route.open.title')
    const route = page.getByRole('listitem').filter({ hasText: text(info, 'findings.kinds.route', { name: object }) })
    await expect(route.getByRole('heading', { name: title, level: 3 })).toBeVisible()
    await looksRight(page)

    // A filter stands in the address: only errors, and the warning is gone.
    await page.getByLabel(text(info, 'findings.level'), { exact: true }).selectOption({ label: text(info, 'findings.levels.error') })
    await expect(page).toHaveURL(/level=error/)
    await expect(route).toHaveCount(0)
    await page.getByRole('button', { name: text(info, 'findings.reset') }).click()
    await expect(route).toHaveCount(1)

    // The tab of the host: hide with a reason, then show again.
    await page.goto(`/hosts/${host}`)
    const tabs = page.getByRole('navigation', { name: text(info, 'host.tabs.label') })
    await tabs.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.findings')}`) }).click()
    await expect(page).toHaveURL(/\/findings$/)
    await route.getByRole('button', { name: text(info, 'findings.hide') }).click()
    const dialog = page.getByRole('dialog')
    // Only blanks are no reason.
    await dialog.getByLabel(text(info, 'findings.reason'), { exact: true }).fill('   ')
    await dialog.getByRole('button', { name: text(info, 'findings.hide') }).click()
    await expect(dialog.getByRole('alert')).toHaveText(text(info, 'findings.reasonMissing'))
    await dialog.getByLabel(text(info, 'findings.reason'), { exact: true }).fill('E2E: status page for everyone')
    await looksRight(page)
    await dialog.getByRole('button', { name: text(info, 'findings.hide') }).click()
    await expect(dialog).toBeHidden()
    const hidden = page.getByRole('heading', { name: text(info, 'findings.hiddenTitle') })
    await expect(hidden).toBeVisible()
    await expect(page.getByText('E2E: status page for everyone')).toBeVisible()
    await route.getByRole('button', { name: text(info, 'findings.show') }).click()
    await expect(hidden).toHaveCount(0)
    await expect(route.getByRole('button', { name: text(info, 'findings.hide') })).toBeVisible()
    await looksRight(page)
  } catch (e) {
    await cleanUp(page).catch(() => undefined)
    throw e
  }
  await check()
})
