import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// Stage A4.3.1 in the browser: the routes tab of the own host, its route settings and those
// of all hosts, each saved by a commit and taken back; in every size and both languages
// (prompt 6.15, D-117, D-123). The settings are empty again at the end.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
// hostRe is host written for a regular expression: its dots match only dots.
const hostRe = 'rosdock\\.example\\.org'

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

// D-190: a Traefik router that names an entry point the proxy does not have spelled exactly so.
// The recording has none, so the answer of the server gets one that Traefik turns off and one
// that it uses on its other entry point only.
test.describe(() => {
  // Once the service worker controls the page after the sign-in, page.route no longer sees the
  // requests of the page: without it here.
  test.use({ serviceWorkers: 'block' })

  test('routes: entry points the proxy does not have', async ({ page }, info) => {
    const check = await watch(page)
    await signIn(page, info, `/hosts/${host}`)
    type Answer = { routes: { listeners?: string[]; missing_entrypoints?: string[]; missing_like?: string[] }[] }
    await pretend<Answer>(page, new RegExp(`/api/hosts/${hostRe}/routes$`), (body) => {
      const [off, part] = [body.routes[0], { ...body.routes[0], name: 'part', hosts: ['part.example.org'] }]
      Object.assign(off, { listeners: ['websecure'], missing_entrypoints: ['websecure'], missing_like: ['webSecure'] })
      Object.assign(part, { listeners: ['web', 'nope'], missing_entrypoints: ['nope'], missing_like: [] })
      body.routes.push(part)
      return body
    })
    await page.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.routes')}`) }).click()
    const table = page.getByRole('table', { name: text(info, 'routes.title') })
    await expect(table.getByText(text(info, 'routes.missingEntrypoints.off', { list: 'websecure' }))).toBeVisible()
    await expect(table.getByText(text(info, 'routes.missingEntrypoints.part', { list: 'nope' }))).toBeVisible()
    // The name meant, only where there is one.
    await expect(table.getByText(text(info, 'routes.missingEntrypoints.like', { list: 'webSecure' }))).toHaveCount(1)
    await looksRight(page)
    await check()
  })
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

// D-162: the DNS check switched on with DNS servers of one's own (a plain one and one over HTTPS,
// both on 127.0.0.1, so nothing leaves the machine), tested, checked now, one left out on the host,
// and what it found at a container. Nothing in the recording answers DNS, so the answer of the
// server gets results. D-171: the agents look the names up too; the recording has no agent of its
// own, so the host page and the results are shown as if it had one.
test('dns check: the settings, check now, the results at a container', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/settings/integrations')
  const reset = () =>
    page.evaluate(async () => {
      const s = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
      const headers = { 'X-CSRF-Token': s.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
      await fetch('/api/settings/dns-check', { method: 'PUT', headers, body: '{"enabled":false,"interval_minutes":60,"servers":[{"name":"System","address":"system"}],"agents":false,"agent_findings":false}' })
    }).then(() =>
      page.evaluate(async (h) => {
        const s = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
        const headers = { 'X-CSRF-Token': s.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
        await fetch(`/api/hosts/${encodeURIComponent(h)}/dns-check/names`, { method: 'PUT', headers, body: '{"target":"","names":[]}' })
        await fetch(`/api/hosts/${encodeURIComponent(h)}/dns-check/agent`, { method: 'PUT', headers, body: '{"enabled":null}' })
      }, host),
    )
  try {
    await expect(page.getByRole('heading', { name: text(info, 'dnsCheck.title'), exact: true })).toBeVisible()
    const on = page.getByLabel(text(info, 'dnsCheck.switch'), { exact: true })
    const save = page.getByRole('button', { name: text(info, 'dnsCheck.save'), exact: true })
    await expect(on).not.toBeChecked()
    await expect(save).toBeDisabled()
    await on.setChecked(true)
    await page.getByLabel(text(info, 'dnsCheck.interval'), { exact: true }).selectOption('30')
    const server = page.locator('fieldset.dns-server')
    const first = server.first()
    await expect(server).toHaveCount(1)
    await first.getByLabel(text(info, 'dnsCheck.server'), { exact: true }).selectOption('dns')
    const address = first.getByLabel(text(info, 'dnsCheck.address'), { exact: true })
    await address.fill('192.0.2')
    await save.click()
    await expect(page.getByText(text(info, 'dnsCheck.addressInvalid'))).toBeVisible()
    await looksRight(page)
    await address.fill('127.0.0.1:9')
    await first.getByLabel(text(info, 'dnsCheck.name'), { exact: true }).fill('Testnetz')
    await expect(first.getByText(text(info, 'dnsCheck.serverN', { n: 1, name: 'Testnetz' }), { exact: true })).toBeVisible()

    // Test asks at once, with the name above; without one it says so.
    const test = first.getByRole('button', { name: text(info, 'dnsCheck.test'), exact: true })
    await test.click()
    await expect(first.getByText(text(info, 'dnsCheck.testNameMissing'), { exact: true })).toBeVisible()
    await page.getByLabel(text(info, 'dnsCheck.testName'), { exact: true }).fill('app.example.org')
    await test.click()
    await expect(first.getByRole('status')).toContainText(text(info, 'dnsCheck.state.failed'), { timeout: 20_000 })

    // A second DNS server: over HTTPS, a wrong URL first, then one that only shows its answers.
    await page.getByRole('button', { name: text(info, 'dnsCheck.add'), exact: true }).click()
    await expect(server).toHaveCount(2)
    const second = server.nth(1)
    await second.getByLabel(text(info, 'dnsCheck.server'), { exact: true }).selectOption('https')
    const url = second.getByLabel(text(info, 'dnsCheck.url'), { exact: true })
    await url.fill('https://127.0.0.1:9/dns-query?x=1')
    await second.getByLabel(text(info, 'dnsCheck.name'), { exact: true }).fill('testnetz')
    await second.getByLabel(text(info, 'dnsCheck.target'), { exact: true }).fill('not an address')
    await save.click()
    await expect(second.getByText(text(info, 'dnsCheck.urlInvalid'))).toBeVisible()
    await expect(second.getByText(text(info, 'dnsCheck.nameTwice'))).toBeVisible()
    await expect(second.getByText(text(info, 'dnsCheck.targetInvalid'))).toBeVisible()
    await expect(second.getByLabel(text(info, 'dnsCheck.findings'), { exact: true })).not.toBeChecked()
    await looksRight(page)
    await url.fill('https://127.0.0.1:9/dns-query')
    await second.getByLabel(text(info, 'dnsCheck.name'), { exact: true }).fill('Öffentlich')
    await second.getByLabel(text(info, 'dnsCheck.target'), { exact: true }).fill('192.0.2.1')
    // A third one, removed again before saving.
    await page.getByRole('button', { name: text(info, 'dnsCheck.add'), exact: true }).click()
    await expect(server).toHaveCount(3)
    await server.nth(2).getByRole('button', { name: text(info, 'dnsCheck.remove'), exact: true }).click()
    await expect(server).toHaveCount(2)
    // The agents too, their answers only shown at first.
    const agents = page.getByLabel(text(info, 'dnsCheck.agents.switch'), { exact: true })
    const agentFindings = page.getByLabel(text(info, 'dnsCheck.agents.findings'), { exact: true })
    await expect(agents).not.toBeChecked()
    await expect(agentFindings).toHaveCount(0)
    await agents.setChecked(true)
    await expect(agentFindings).not.toBeChecked()
    await save.click()
    await expect(page.getByText(text(info, 'dnsCheck.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(on).toBeChecked()
    await expect(server).toHaveCount(2)
    await expect(address).toHaveValue('127.0.0.1:9')
    await expect(url).toHaveValue('https://127.0.0.1:9/dns-query')
    await expect(agents).toBeChecked()
    await expect(agentFindings).not.toBeChecked()
    // Check now: at most once a minute. The other language may have pressed it just before.
    const now = page.getByRole('button', { name: text(info, 'dnsCheck.now'), exact: true })
    const tooSoon = page.getByText(text(info, 'errors.dns_check.too_soon'), { exact: true })
    await now.click()
    await expect(page.getByText(text(info, 'dnsCheck.started'), { exact: true }).or(tooSoon)).toBeVisible()
    await now.click()
    await expect(page.getByText(text(info, 'errors.dns_check.too_soon'), { exact: true })).toBeVisible()
    await looksRight(page)

    // The host leaves the public one out, not both; kept after a reload. Shown as a host with an
    // agent of its own, it can switch the lookup by its agent off.
    await page.route(new RegExp(`/api/hosts/${hostRe}$`), async (r) => {
      const answer = await r.fetch()
      const body = (await answer.json()) as { integrations?: { remote?: boolean } }
      if (body.integrations) {
        body.integrations.remote = true
      }
      await r.fulfill({ response: answer, json: body })
    })
    await page.goto(`/hosts/${host}/settings`)
    const integrations = page.locator('form.host-integrations')
    const asked = integrations.getByRole('group', { name: text(info, 'host.integrations.dnsServers') })
    const saveHost = integrations.getByRole('button', { name: text(info, 'host.integrations.save') })
    await expect(asked.getByLabel('Testnetz', { exact: true })).toBeChecked()
    await asked.getByLabel('Testnetz', { exact: true }).setChecked(false)
    await asked.getByLabel('Öffentlich', { exact: true }).setChecked(false)
    await expect(integrations.getByText(text(info, 'host.integrations.dnsServersNone'), { exact: true })).toBeVisible()
    await expect(saveHost).toBeDisabled()
    await looksRight(page)
    await asked.getByLabel('Testnetz', { exact: true }).setChecked(true)
    await saveHost.click()
    await expect(integrations.getByText(text(info, 'host.integrations.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(asked.getByLabel('Öffentlich', { exact: true })).not.toBeChecked()
    const byAgent = integrations.getByLabel(text(info, 'host.integrations.dnsAgent'), { exact: true })
    await expect(byAgent).toHaveValue('inherit')
    await expect(byAgent.locator('option[value="inherit"]')).toHaveText(text(info, 'host.integrations.inherit', { state: 'on' }))
    await byAgent.selectOption('off')
    await asked.getByLabel('Öffentlich', { exact: true }).setChecked(true)
    await saveHost.click()
    await expect(integrations.getByText(text(info, 'host.integrations.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(byAgent).toHaveValue('off')

    // A target for the host and names entered by hand: wrong ones and one twice first, one
    // removed, kept after a reload, and their results on the page of the host.
    await integrations.getByLabel(text(info, 'host.integrations.dnsTarget'), { exact: true }).fill('192.0.2.10')
    const add = integrations.getByRole('button', { name: text(info, 'host.integrations.dnsNameAdd'), exact: true })
    const nameN = (n: number) => integrations.getByLabel(text(info, 'host.integrations.dnsName', { n }), { exact: true })
    await add.click()
    await nameN(1).fill('nas')
    await add.click()
    await nameN(2).fill('fotos.example.org')
    await add.click()
    await nameN(3).fill('Fotos.example.org.')
    await integrations.getByLabel(text(info, 'host.integrations.dnsNameTarget', { n: 3 }), { exact: true }).fill('not a target')
    await saveHost.click()
    await expect(integrations.getByText(text(info, 'host.integrations.dnsNameInvalid'), { exact: true })).toBeVisible()
    await expect(integrations.getByText(text(info, 'host.integrations.dnsNameTwice'), { exact: true })).toHaveCount(2)
    await expect(integrations.getByText(text(info, 'dnsCheck.targetInvalid'), { exact: true })).toBeVisible()
    await expect(saveHost).toBeDisabled()
    await looksRight(page)
    await integrations.getByRole('button', { name: text(info, 'host.integrations.dnsNameRemove', { n: 3 }), exact: true }).click()
    await nameN(1).fill('nas.example.org')
    await integrations.getByLabel(text(info, 'host.integrations.dnsNameTarget', { n: 1 }), { exact: true }).fill('proxy.example.org')
    await saveHost.click()
    await expect(integrations.getByText(text(info, 'host.integrations.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(integrations.getByLabel(text(info, 'host.integrations.dnsTarget'), { exact: true })).toHaveValue('192.0.2.10')
    await expect(nameN(1)).toHaveValue('nas.example.org')
    await expect(nameN(2)).toHaveValue('fotos.example.org')
    await expect(nameN(3)).toHaveCount(0)
    const results = page.getByRole('table', { name: text(info, 'dnsCheck.result.title') })
    await expect(results.getByText('nas.example.org', { exact: true }).first()).toBeVisible({ timeout: 20_000 })
    await expect(results.getByText(text(info, 'dnsCheck.result.expect', { target: 'proxy.example.org' })).first()).toBeVisible()
    await looksRight(page)
  } finally {
    await reset().catch(() => undefined)
  }

  const name = 'rosdock-sample-web-1'
  await page.route(/\/api\/hosts\/[^/]+\/routes\?container=/, async (r) => {
    const answer = await r.fetch()
    const body = (await answer.json()) as { dns_check?: object[] | null }
    body.dns_check = [
      { container: name, name: 'shop.example.org', source: 'caddy', server: 'Testnetz', state: 'missing', report: true, at: new Date().toISOString() },
      { container: name, name: 'app.example.org', source: 'dnsweaver', target: '192.0.2.10', server: 'Testnetz', state: 'other-target', answers: ['192.0.2.99'], at: new Date().toISOString() },
      { container: name, name: '*.example.org', server: 'Testnetz', state: 'skipped', code: 'wildcard' },
      { container: name, name: 'app.example.org', target: '192.0.2.10', server: 'Öffentlich', state: 'ok', answers: ['192.0.2.1'], expect: '192.0.2.1', quiet: true, at: new Date().toISOString() },
      { container: name, name: 'app.example.org', target: '192.0.2.10', view: 'nas.example.org', server: '127.0.0.11:53', state: 'failed', code: 'dns.agent_old' },
    ]
    await r.fulfill({ response: answer, json: body })
  })
  await page.goto(`/hosts/${host}/containers/${name}`)
  const results = page.getByRole('table', { name: text(info, 'dnsCheck.result.title') })
  await expect(results.getByText('shop.example.org')).toBeVisible()
  await expect(results.getByText(text(info, 'dnsCheck.state.missing'), { exact: true })).toBeVisible()
  await expect(results.getByText('192.0.2.99')).toBeVisible()
  await expect(results.getByText(`${text(info, 'dnsCheck.state.skipped')}: ${text(info, 'dnsCheck.code.wildcard')}`)).toBeVisible()
  // Where a name comes from (D-185): the route of a proxy, or dnsweaver.
  await expect(results.getByText(text(info, 'dnsCheck.result.sourceRoute', { proxy: text(info, 'routes.kinds.caddy') }), { exact: true })).toBeVisible()
  await expect(results.getByText(text(info, 'dnsCheck.result.sourceDNSWeaver'), { exact: true })).toBeVisible()
  // A DNS server that only shows, its expected target, and the two answers apart (split DNS).
  await expect(results.getByText(text(info, 'dnsCheck.result.quiet'), { exact: true })).toBeVisible()
  await expect(results.getByText(text(info, 'dnsCheck.result.expect', { target: '192.0.2.1' }), { exact: true })).toBeVisible()
  await expect(results.getByText(text(info, 'dnsCheck.result.split'), { exact: true })).toHaveCount(2)
  // The view of an agent, with the DNS server of its host and why it gave no answer.
  await expect(results.getByText(text(info, 'dnsCheck.result.view', { host: 'nas.example.org' }))).toBeVisible()
  await expect(results.getByText(text(info, 'dnsCheck.result.viewServer', { address: '127.0.0.11:53' }), { exact: true })).toBeVisible()
  await expect(results.getByText(`${text(info, 'dnsCheck.state.failed')}: ${text(info, 'dnsCheck.code.dns_agent_old')}`)).toBeVisible()
  await looksRight(page)
  await check()
})

// D-186: the domains of all hosts and the tab of a host. The recording has Traefik with three
// host names; nothing answers DNS there, so the answer of the server gets the results of a
// DNS server and of agents for one of them.
test('domains: the page of all hosts, its filters, and the tab of a host', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/hosts')
  await page.getByRole('link', { name: text(info, 'domains.fromHosts'), exact: true }).click()
  await expect(page).toHaveURL(/\/domains$/)
  await expect(page.getByRole('heading', { name: text(info, 'domains.title'), level: 1 })).toBeVisible()
  const table = page.getByRole('table', { name: text(info, 'domains.title') })
  for (const n of ['web.example.org', 'traefik.example.org', 'status.example.org']) {
    await expect(table.getByText(n, { exact: true })).toBeVisible()
  }
  await expect(table.getByText(text(info, 'dnsCheck.result.sourceRoute', { proxy: 'Traefik' }), { exact: false }).first()).toBeVisible()
  await looksRight(page)
  // The text and the state filter: no name has a problem without answers.
  await page.getByRole('searchbox', { name: text(info, 'list.search'), exact: true }).fill('status')
  await expect(table.getByText('web.example.org', { exact: true })).toHaveCount(0)
  await expect(table.getByText('status.example.org', { exact: true })).toBeVisible()
  await page.getByLabel(text(info, 'domains.problem'), { exact: true }).selectOption('true')
  await expect(page.getByText(text(info, 'domains.empty'), { exact: true })).toBeVisible()
  await looksRight(page)

  // The answers of one DNS server and of agents, with a problem at two of them.
  await page.route(/\/api\/domains(\?|$)/, async (r) => {
    const answer = await r.fetch()
    const body = (await answer.json()) as { enabled: boolean; items: Record<string, unknown>[] }
    body.enabled = true
    for (const d of body.items) {
      d.checked = true
      d.target = '192.0.2.10'
      d.results = [{ container: d.container, name: d.name, server: 'Heimnetz', state: 'missing', report: true, at: new Date().toISOString() }]
      d.agents = { ok: 3, missing: 1, other: 1, failed: 0, pending: 0, problems: ['nas.example.org', 'pi.example.org'] }
      d.problem = true
    }
    await r.fulfill({ response: answer, json: body })
  })
  await page.goto('/domains')
  await expect(table.getByText(text(info, 'dnsCheck.state.missing'), { exact: true }).first()).toBeVisible()
  await expect(table.getByText(text(info, 'domains.agentsOK', { ok: 3, total: 5 })).first()).toBeVisible()
  await expect(table.getByText(text(info, 'domains.agentsProblem', { hosts: 'nas.example.org, pi.example.org', more: 'no' })).first()).toBeVisible()
  await expect(page.getByText(text(info, 'domains.checkOffNotice'))).toHaveCount(0)
  await looksRight(page)
  await page.unroute(/\/api\/domains(\?|$)/)

  // D-186: who checks a name too, and a setting whose name no host names any more. The test has
  // no agent that looks names up, so the list names two, and the changes are caught.
  const sent: unknown[] = []
  await page.route(/\/api\/domains\/also-from$/, async (r) => {
    sent.push(r.request().postDataJSON())
    await r.fulfill({ status: 204 })
  })
  await page.route(/\/api\/domains(\?|$)/, async (r) => {
    const answer = await r.fetch()
    const body = (await answer.json()) as Record<string, unknown>
    body.lookers = [{ host: 'nas.example.org', site: 'home' }, { host: 'pi.example.org' }]
    body.unused = sent.some((x) => (x as { name: string }).name === 'gone.example.org') ? [] : [{ name: 'gone.example.org', agents: ['pi.example.org'] }]
    await r.fulfill({ response: answer, json: body })
  })
  await page.goto('/domains')
  await page.getByRole('button', { name: text(info, 'domains.alsoFrom.buttonFor', { name: 'web.example.org', host }), exact: true }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'domains.alsoFrom.title', { name: 'web.example.org' }) })
  await expect(dialog.getByText(text(info, 'domains.alsoFrom.site', { site: 'home' }), { exact: true })).toBeVisible()
  await dialog.getByLabel('pi.example.org', { exact: true }).check()
  await looksRight(page)
  await dialog.getByRole('button', { name: text(info, 'domains.alsoFrom.save'), exact: true }).click()
  await expect(dialog).toBeHidden()
  expect(sent).toEqual([{ name: 'web.example.org', agents: ['pi.example.org'] }])
  const unused = page.locator('.ui-box').filter({ has: page.getByRole('heading', { name: text(info, 'domains.unused.title'), exact: true }) })
  await expect(unused.getByText('gone.example.org', { exact: true })).toBeVisible()
  await expect(unused.getByText(text(info, 'domains.alsoFrom.list', { agents: 'pi.example.org' }), { exact: true })).toBeVisible()
  await looksRight(page)
  await unused.getByRole('button', { name: text(info, 'domains.unused.removeFor', { name: 'gone.example.org' }), exact: true }).click()
  await expect(unused).toHaveCount(0)
  expect(sent[1]).toEqual({ name: 'gone.example.org', agents: [] })
  await page.unroute(/\/api\/domains\/also-from$/)
  await page.unroute(/\/api\/domains(\?|$)/)

  // The tab of the own host, and from there the page filtered by it.
  await page.goto(`/hosts/${host}`)
  await page.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.domains')}`) }).click()
  await expect(page).toHaveURL(/\/domains$/)
  const tab = page.getByRole('table', { name: text(info, 'host.tabs.domains') })
  await expect(tab.getByText('web.example.org', { exact: true })).toBeVisible()
  await expect(tab.getByRole('columnheader', { name: text(info, 'domains.host'), exact: true })).toHaveCount(0)
  await looksRight(page)
  await page.getByRole('link', { name: text(info, 'domains.allHosts'), exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/domains\\?host=${hostRe}$`))
  await expect(page.getByLabel(text(info, 'domains.host'), { exact: true })).toHaveValue(host)
  await looksRight(page)
  await check()
})
