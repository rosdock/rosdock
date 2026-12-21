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

// D-147 to D-149: the integrations switched off and on again, and what the labels of Sablier
// and dnsweaver say. The recording has no such labels, so the answer of the server gets them.
test('integrations: the switches, a container that sleeps, its DNS records', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/settings')
  try {
    await page.getByRole('link', { name: new RegExp(`^${text(info, 'integrationSettings.title')}`) }).click()
    await expect(page.getByRole('heading', { name: text(info, 'integrationSettings.title'), level: 1 })).toBeVisible()
    const box = page.getByLabel(text(info, 'integrationSettings.on'), { exact: true })
    await expect(box).toHaveCount(2)
    const save = page.getByRole('button', { name: text(info, 'integrationSettings.save'), exact: true })
    await expect(save).toBeDisabled()
    await looksRight(page)
    // A switch says on hover what a click does.
    await box.first().hover()
    await expect(page.locator('.ui-tip-bubble').filter({ hasText: text(info, 'integrationSettings.turnOff', { integration: 'Sablier' }) })).toBeVisible()
    for (const on of [false, true]) {
      await box.first().setChecked(on)
      await save.click()
      await expect(page.getByText(text(info, 'integrationSettings.saved'), { exact: true })).toBeVisible()
      await page.reload()
      await expect(box.first()).toBeChecked({ checked: on })
      await expect(box.last()).toBeChecked()
    }
  } catch (e) {
    await page.evaluate(async () => {
      const s = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
      const headers = { 'X-CSRF-Token': s.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
      await fetch('/api/settings/integrations', { method: 'PUT', headers, body: '{"sablier":true,"dnsweaver":true}' })
    }).catch(() => undefined)
    throw e
  }

  const name = 'rosdock-sample-web-1'
  await page.route(/\/api\/hosts\/[^/]+\/routes\?container=/, async (r) => {
    const answer = await r.fetch()
    const body = (await answer.json()) as { routes: { dns?: string }[]; sleepers?: object[]; dns?: object }
    body.routes.forEach((x) => (x.dns = 'dnsweaver'))
    body.sleepers = [{
      container: name, groups: ['shop', 'team'], running_hours: '22:00-06:00', invalid: ['sablier.running-days'],
      wakes: [{ proxy: 'traefik', hosts: ['status.example.org'], session: '30m' }],
    }]
    body.dns = { container: 'dnsweaver', records: [{ container: name, name: 'mc.example.org', type: 'SRV', target: '192.0.2.7' }, { container: name, name: 'a.example.org' }] }
    await r.fulfill({ response: answer, json: body })
  })
  await page.goto(`/hosts/${host}/containers/${name}`)
  const sablier = page.locator('section', { has: page.getByRole('heading', { name: text(info, 'container.sablier.title'), exact: true }) }).last()
  await expect(sablier.getByText('shop, team')).toBeVisible()
  await expect(sablier.getByText('30m')).toBeVisible()
  await expect(sablier.getByText('status.example.org')).toBeVisible()
  await expect(sablier.getByText(text(info, 'container.sablier.invalid', { label: 'sablier.running-days' }))).toBeVisible()
  const records = page.getByRole('table', { name: text(info, 'container.dns.title') })
  await expect(records.getByText('mc.example.org')).toBeVisible()
  await expect(records.getByText(text(info, 'container.dns.default')).first()).toBeVisible()
  await expect(page.getByText(text(info, 'routes.dns.label', { name: 'dnsweaver' })).first()).toBeVisible()
  await looksRight(page)
  await check()
})

// D-162: the DNS check switched on with a DNS server of one's own, checked now, and what it found
// at a container. Nothing in the recording answers DNS, so the answer of the server gets results.
test('dns check: the settings, check now, the results at a container', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/settings/integrations')
  const reset = () =>
    page.evaluate(async () => {
      const s = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
      const headers = { 'X-CSRF-Token': s.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
      await fetch('/api/settings/dns-check', { method: 'PUT', headers, body: '{"enabled":false,"interval_minutes":60,"servers":[{"name":"System","address":"system"}]}' })
    })
  try {
    await expect(page.getByRole('heading', { name: text(info, 'dnsCheck.title'), exact: true })).toBeVisible()
    const on = page.getByLabel(text(info, 'dnsCheck.switch'), { exact: true })
    const save = page.getByRole('button', { name: text(info, 'dnsCheck.save'), exact: true })
    await expect(on).not.toBeChecked()
    await expect(save).toBeDisabled()
    await on.setChecked(true)
    await page.getByLabel(text(info, 'dnsCheck.interval'), { exact: true }).selectOption('30')
    await page.getByLabel(text(info, 'dnsCheck.server'), { exact: true }).selectOption('own')
    const address = page.getByLabel(text(info, 'dnsCheck.address'), { exact: true })
    await address.fill('192.0.2')
    await save.click()
    await expect(page.getByText(text(info, 'dnsCheck.addressInvalid'))).toBeVisible()
    await looksRight(page)
    await address.fill('127.0.0.1:9')
    await page.getByLabel(text(info, 'dnsCheck.name'), { exact: true }).fill('Testnetz')
    await save.click()
    await expect(page.getByText(text(info, 'dnsCheck.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(on).toBeChecked()
    await expect(address).toHaveValue('127.0.0.1:9')
    // Check now: at most once a minute. The other language may have pressed it just before.
    const now = page.getByRole('button', { name: text(info, 'dnsCheck.now'), exact: true })
    const tooSoon = page.getByText(text(info, 'errors.dns_check.too_soon'), { exact: true })
    await now.click()
    await expect(page.getByText(text(info, 'dnsCheck.started'), { exact: true }).or(tooSoon)).toBeVisible()
    await now.click()
    await expect(page.getByText(text(info, 'errors.dns_check.too_soon'), { exact: true })).toBeVisible()
    await looksRight(page)
  } finally {
    await reset().catch(() => undefined)
  }

  const name = 'rosdock-sample-web-1'
  await page.route(/\/api\/hosts\/[^/]+\/routes\?container=/, async (r) => {
    const answer = await r.fetch()
    const body = (await answer.json()) as { dns_check?: object[] | null }
    body.dns_check = [
      { container: name, name: 'shop.example.org', server: 'Testnetz', state: 'missing', report: true, at: new Date().toISOString() },
      { container: name, name: 'app.example.org', target: '192.0.2.10', server: 'Testnetz', state: 'other-target', answers: ['192.0.2.99'], at: new Date().toISOString() },
      { container: name, name: '*.example.org', server: 'Testnetz', state: 'skipped', code: 'wildcard' },
    ]
    await r.fulfill({ response: answer, json: body })
  })
  await page.goto(`/hosts/${host}/containers/${name}`)
  const results = page.getByRole('table', { name: text(info, 'dnsCheck.result.title') })
  await expect(results.getByText('shop.example.org')).toBeVisible()
  await expect(results.getByText(text(info, 'dnsCheck.state.missing'), { exact: true })).toBeVisible()
  await expect(results.getByText('192.0.2.99')).toBeVisible()
  await expect(results.getByText(`${text(info, 'dnsCheck.state.skipped')}: ${text(info, 'dnsCheck.code.wildcard')}`)).toBeVisible()
  await looksRight(page)
  await check()
})
