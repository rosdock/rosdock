import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage A4.3.1 in the browser: the routes tab of the own host, its route settings and those
// of all hosts, each saved by a commit and taken back; in every size and both languages
// (prompt 6.15, D-117, D-123). The settings are empty again at the end.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

async function looksRight(page: Page) {
  await noOverflow(page)
  await targetsBigEnough(page)
}

/** cleanUp empties the route settings over the API: after a failure, so that the tests that
 *  follow start as before. */
async function cleanUp(page: Page) {
  await page.evaluate(async (h) => {
    const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
    const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
    await fetch('/api/settings/routes', { method: 'PUT', headers, body: '{}' })
    await fetch(`/api/hosts/${encodeURIComponent(h)}/route-settings`, { method: 'PUT', headers, body: '{}' })
  }, host)
}

test('routes: the tab of the own host, route settings of the host and of all hosts', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, `/hosts/${host}`)
  try {
    await page.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.routes')}`) }).click()
    await expect(page).toHaveURL(/\/routes$/)
    // The recording has Traefik in front of the sample stack, with one open route.
    const proxies = page.getByRole('table', { name: text(info, 'routes.proxies') })
    await expect(proxies.getByRole('link', { name: 'rosdock-sample-proxy-1' })).toBeVisible()
    await expect(page.getByRole('table', { name: text(info, 'routes.title') }).getByText('status.example.org')).toBeVisible()
    await looksRight(page)

    // The host: not reachable from the internet, with a VPN range.
    await page.getByText(text(info, 'routeSettings.editHost')).click()
    const inbound = page.getByLabel(text(info, 'routeSettings.inbound'), { exact: true })
    await expect(inbound).toBeVisible()
    await inbound.selectOption({ label: text(info, 'routeSettings.in.none') })
    await page.getByLabel(text(info, 'routeSettings.vpnRanges'), { exact: true }).fill('10.8.0.0/24')
    await page.getByRole('button', { name: text(info, 'routeSettings.addProxy') }).click()
    await page.getByLabel(text(info, 'routeSettings.container'), { exact: true }).fill('traefik')
    // An entrypoint of the proxy, added and taken away again before the save.
    await page.getByRole('button', { name: text(info, 'routeSettings.addEntrypoint') }).click()
    await page.getByLabel(text(info, 'routeSettings.entrypoint'), { exact: true }).fill('websecure')
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'routeSettings.removeEntrypoint', { name: 'websecure' }) }).click()
    await expect(page.getByLabel(text(info, 'routeSettings.entrypoint'), { exact: true })).toHaveCount(0)
    await page.getByRole('button', { name: text(info, 'routeSettings.save') }).click()
    await expect(page.getByText(text(info, 'routeSettings.saved'))).toBeVisible()
    await expect(page.getByText(text(info, 'routes.inbound.none'))).toBeVisible()
    await page.reload()
    await page.getByText(text(info, 'routeSettings.editHost')).click()
    await expect(page.getByLabel(text(info, 'routeSettings.vpnRanges'), { exact: true })).toHaveValue('10.8.0.0/24')
    await expect(page.getByLabel(text(info, 'routeSettings.container'), { exact: true })).toHaveValue('traefik')
    // Taken back: the fields empty, the values from above again.
    await page.getByLabel(text(info, 'routeSettings.inbound'), { exact: true }).selectOption({ index: 0 })
    await page.getByLabel(text(info, 'routeSettings.vpnRanges'), { exact: true }).fill('')
    await page.getByRole('button', { name: text(info, 'routeSettings.removeProxy', { name: 'traefik' }) }).click()
    await page.getByRole('button', { name: text(info, 'routeSettings.save') }).click()
    await expect(page.getByText(text(info, 'routeSettings.saved'))).toBeVisible()
    await expect(page.getByText(text(info, 'routes.inbound.public'))).toBeVisible()

    // All hosts: a login service of one's own.
    await page.goto('/settings/routes')
    await expect(page.getByRole('heading', { name: text(info, 'routeSettings.title'), level: 1 })).toBeVisible()
    await page.getByRole('button', { name: text(info, 'routeSettings.addAuth') }).click()
    await page.getByLabel(text(info, 'routeSettings.authName'), { exact: true }).fill('my-sso')
    await page.getByLabel(text(info, 'routeSettings.middlewares'), { exact: true }).fill('sso@file')
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'routeSettings.save') }).click()
    await expect(page.getByText(text(info, 'routeSettings.saved'))).toBeVisible()
    await page.reload()
    await expect(page.getByLabel(text(info, 'routeSettings.authName'), { exact: true })).toHaveValue('my-sso')
    await page.getByRole('button', { name: text(info, 'routeSettings.removeAuth', { name: 'my-sso' }) }).click()
    await page.getByRole('button', { name: text(info, 'routeSettings.save') }).click()
    await expect(page.getByText(text(info, 'routeSettings.saved'))).toBeVisible()
    await expect(page.getByText(text(info, 'routeSettings.noAuth'))).toBeVisible()
  } catch (e) {
    await cleanUp(page).catch(() => undefined)
    throw e
  }
  await check()
})
