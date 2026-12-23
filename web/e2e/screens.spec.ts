import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { text } from './helpers'
import { checkHtml } from './html'

// Screenshots of every page for the design stage G1 (architecture D-106), to compare before and
// after the move to the design system. Runs only with E2E_SCREENS=1, after the tests of
// desktop-de, whose data (a site, a machine, an agent, tokens) the pages show. The pictures land
// in web/screens/<project>/. With E2E_HTML_REPORT the same walk checks the rendered HTML of every
// page (e2e/html.ts), in the projects html-* without pictures.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'

async function shoot(page: Page, info: TestInfo, name: string, heading = true) {
  if (heading) {
    await expect(page.locator('h1').first()).toBeVisible()
  }
  // Live data, charts and fonts settle; the event stream keeps the network busy, so no
  // waiting for an idle network.
  await page.waitForTimeout(600)
  if (info.project.name.startsWith('screens-')) {
    await page.screenshot({ path: `screens/${info.project.name}/${name}.png`, fullPage: true })
  }
  await checkHtml(page, info, name)
}

// follow opens the first link that matches selector on the page from and shoots its target.
async function follow(page: Page, info: TestInfo, from: string, selector: string, name: string) {
  await page.goto(from)
  const link = page.locator(selector).first()
  const found = await link.waitFor({ timeout: 15_000 }).then(
    () => true,
    () => false,
  )
  if (!found) {
    return
  }
  await page.goto((await link.getAttribute('href')) ?? from)
  await shoot(page, info, name)
}

/** The IP plan of the pictures: two purposes, a stack range over the networks of the
 *  recording, a forbidden range and the front network as the old flat one. */
const ipPlan = {
  purposes: [
    { name: 'web', label: 'Web (Traefik)', cidr: '10.20.0.0/16', pattern: '{service}_web', hub: 'traefik', color: '' },
    { name: 'db', label: 'Datenbank', cidr: '10.21.0.0/16', pattern: '', hub: '', color: '' },
  ],
  stack_cidr: '172.16.0.0/14',
  stack_reserved_cidrs: ['172.16.0.0/20'],
  forbidden_cidrs: ['192.168.0.0/16'],
  legacy_network: 'rosdock-sample_front',
}
const noPlan = { purposes: [], stack_cidr: '', stack_reserved_cidrs: [], forbidden_cidrs: [], legacy_network: '' }

/** data puts a machine with a site under the own host, adds an agent that waits for its
 *  setup on the same site (D-110) and sets an IP plan, over the API; with remove it takes the
 *  machine and the plan away again. The agent stays: agents are revoked, never deleted, and
 *  the test server is new each run. */
async function data(page: Page, machine: string, agent: string, remove = false) {
  await page.evaluate(
    async ([h, m, a, site, off, plan, none]) => {
      const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
      const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
      const enc = encodeURIComponent
      const send = (method: string, path: string, body?: unknown) =>
        fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
      if (off) {
        await send('DELETE', `/api/hosts/${enc(h)}/machine`)
        await send('DELETE', `/api/machines/${enc(m)}`)
        await send('PUT', '/api/settings/ip-plan', none)
        return
      }
      await send('PUT', '/api/settings/ip-plan', plan)
      await send('PUT', `/api/machines/${enc(m)}`, { site, guests: [] })
      await send('PUT', `/api/hosts/${enc(h)}/machine`, { name: m, kind: 'lxc', vmid: 101 })
      await send('POST', '/api/agents', { name: a, site, server_urls: [] })
    },
    [host, machine, agent, 'keller', remove, ipPlan, noPlan] as const,
  )
}

test('screens of every page', async ({ page }, info) => {
  test.setTimeout(240_000)
  await page.context().clearCookies()
  await page.goto('/login')
  await shoot(page, info, '00-anmeldung')
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
  await expect(page).not.toHaveURL(/\/login/)
  const machine = `pve.${info.project.name}`
  await data(page, machine, `nas.${info.project.name}.example.org`)

  const pages: [string, string][] = [
    ['01-uebersicht', '/'],
    ['02-hosts', '/hosts'],
    ['03-host-container', `/hosts/${host}`],
    ['03b-host-stacks', `/hosts/${host}/stacks`],
    ['03c-stack', `/hosts/${host}/stacks/wiki`],
    ['04-host-volumes', `/hosts/${host}/volumes`],
    ['05-host-images', `/hosts/${host}/images`],
    ['06-host-netze', `/hosts/${host}/networks`],
    ['06b-host-routen', `/hosts/${host}/routes`],
    ['06b2-host-domains', `/hosts/${host}/domains`],
    ['06b3-host-auslastung', `/hosts/${host}/metrics`],
    ['06c-host-funde', `/hosts/${host}/findings`],
    ['06d-host-einstellungen', `/hosts/${host}/settings`],
    ['09-domains', '/domains'],
    ['10-maschinen', '/machines'],
    ['12-agenten', '/agents'],
    ['14-repo', '/repo'],
    ['15-api-tokens', '/tokens'],
    ['16-protokoll', '/audit'],
    ['16b-funde', '/findings'],
    ['16c-updates', '/updates'],
    ['16d-alle-images', '/updates/images'],
    ['16e-aufgaben', '/tasks'],
    ['16f-aufgabe-neu', '/tasks/new'],
    ['17-einstellungen', '/settings'],
    ['18-einstellungen-ip-plan', '/settings/ip-plan'],
    ['18b-einstellungen-routen', '/settings/routes'],
    ['18c-einstellungen-registries', '/settings/registries'],
    ['18d-einstellungen-integrationen', '/settings/integrations'],
    ['18e-einstellungen-verschluesselung', '/settings/encryption'],
    ['19-nicht-gefunden', '/gibt-es-nicht'],
  ]
  for (const [name, path] of pages) {
    await page.goto(path)
    await shoot(page, info, name)
  }

  // The graph, then with a network chosen: its details and colour beside it.
  await page.goto(`/hosts/${host}/graph`)
  await shoot(page, info, '07-host-graph')
  if (info.project.name.endsWith('phone')) {
    // Phones show a hint; the graph opens full screen.
    await page.getByRole('button', { name: text(info, 'graph.openFull') }).click()
  }
  const front = 'rosdock-sample_front'
  await page
    .getByRole('button', { name: text(info, 'graph.networkLabel', { network: front }), exact: true })
    .filter({ visible: true })
    .first()
    .click()
  await shoot(page, info, '07b-host-graph-netz')

  // The IP plan with a new service in the planner.
  await page.goto(`/hosts/${host}/ip-plan`)
  await page.getByLabel(text(info, 'ipPlan.service'), { exact: true }).fill('nextcloud')
  await shoot(page, info, '08-host-ip-plan')

  // Pages reached through a link.
  await follow(page, info, `/hosts/${host}`, `a[href*="/containers/"]`, '09-container')
  await follow(page, info, '/machines', 'a[href^="/machines/"]', '11-maschine')
  await follow(page, info, '/agents', 'a[href^="/agents/"]', '13-agent')
  await follow(page, info, '/', 'a[href^="/sites/"]', '01b-standort')

  // Creating an agent in its dialog: the form, then the invite with the commands.
  await page.goto('/agents')
  await page.getByRole('button', { name: text(info, 'agents.create') }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel(text(info, 'agents.name')).fill(`neu.${info.project.name}.example.org`)
  await shoot(page, info, '12b-agent-anlegen', false)
  await dialog.getByRole('button', { name: text(info, 'agents.createSubmit') }).click()
  await expect(dialog.getByText(text(info, 'invite.once'))).toBeVisible()
  await shoot(page, info, '12c-agent-einladung', false)

  // The form for a new API token.
  await page.goto('/tokens')
  await page.getByRole('button', { name: text(info, 'tokens.create') }).click()
  await page.getByRole('dialog').getByLabel(text(info, 'tokens.name'), { exact: true }).fill('ansible')
  await shoot(page, info, '15b-token-anlegen', false)

  // The export from the host list with a host chosen (6.17): the dialog exists only while it
  // is open, so the tour opens it, once anonymised and once with the real names.
  await page.goto('/hosts')
  await page.getByLabel(text(info, 'export.choose', { host }), { exact: true }).check()
  await page.getByRole('button', { name: text(info, 'export.button'), exact: true }).first().click()
  const exporter = page.getByRole('dialog', { name: text(info, 'export.title') })
  await expect(exporter).toBeVisible()
  await shoot(page, info, '15c-export', false)
  await exporter.getByLabel(text(info, 'export.anonymize')).uncheck()
  await expect(exporter.getByText(text(info, 'export.realNames'))).toBeVisible()
  await shoot(page, info, '15d-export-echt', false)

  // The search over everything (prompt 9: Ctrl+K).
  await page.goto('/hosts')
  await expect(page.locator('h1').first()).toBeVisible()
  await page.keyboard.press('Control+k')
  await page.keyboard.type('sample')
  await expect(page.getByRole('option').first()).toBeVisible()
  await shoot(page, info, '20-suche', false)
  await data(page, machine, '', true)

  // A start that failed: a proxy in front of rosdock answers 502 instead of the session.
  await page.route('**/api/auth/session', (r) => r.fulfill({ status: 502, contentType: 'text/plain', body: 'Bad Gateway' }))
  await page.goto('/hosts')
  await expect(page.getByRole('heading', { name: text(info, 'problem.title') })).toBeVisible()
  await shoot(page, info, '21-problem')
  await page.unroute('**/api/auth/session')
  await page.getByRole('button', { name: text(info, 'problem.retry') }).click()
  await expect(page.getByRole('heading', { name: text(info, 'problem.title') })).toHaveCount(0)
})
