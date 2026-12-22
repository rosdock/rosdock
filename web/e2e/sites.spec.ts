import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage A4.2 in the browser: a machine with a site, the own host on it, the start page with
// its site, the site and the machine, the search, graph and IP plan of the host and the
// settings of the IP plan; in every size and both languages (prompt 9, 10, D-93, D-98 to
// D-101). Every project uses its own machine and site; the own host leaves them at the end,
// so that the start page is the host list again for the tests that follow.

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

/** cleanUp takes the own host off its machine and site, deletes the machine and the purpose
 *  web of the IP plan, over the API: after a failure, so that the tests that follow start as before. */
async function cleanUp(page: Page, machine: string) {
  await page.evaluate(
    async ([h, m]) => {
      const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
      const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json' }
      const enc = encodeURIComponent
      await fetch(`/api/hosts/${enc(h)}/machine`, { method: 'DELETE', headers })
      await fetch(`/api/hosts/${enc(h)}/site`, { method: 'DELETE', headers })
      await fetch(`/api/machines/${enc(m)}`, { method: 'DELETE', headers })
      const plan = ((await (await fetch('/api/settings/ip-plan')).json()) as { ip_plan: { purposes: { name: string }[] | null } }).ip_plan
      const kept = (plan.purposes ?? []).filter((p) => p.name !== 'web')
      if (kept.length !== (plan.purposes ?? []).length) {
        await fetch('/api/settings/ip-plan', { method: 'PUT', headers: { ...headers, 'Content-Type': 'application/json' }, body: JSON.stringify({ ...plan, purposes: kept }) })
      }
    },
    [host, machine],
  )
}

test('sites and machines: a machine with a site, the own host on it, search, graph, IP plan', async ({ page }, info) => {
  const check = await watch(page)
  // A host name with a dot as the machine name; typed in capitals, kept in lowercase.
  const machine = `m.${info.project.name}`
  const site = `s-${info.project.name}`
  await signIn(page, info, '/')
  // Without sites the start page is the host list (1.9).
  await expect(page).toHaveURL(/\/hosts$/)
  try {
    // A machine with a site
    await page.goto('/machines')
    await expect(page.getByRole('heading', { name: text(info, 'machines.title'), level: 1 })).toBeVisible()
    await page.getByRole('button', { name: text(info, 'machines.create') }).click()
    await page.getByLabel(text(info, 'machines.name'), { exact: true }).fill(machine.toUpperCase())
    await expect(page.getByLabel(text(info, 'machines.name'), { exact: true })).toHaveValue(machine)
    await page.getByLabel(text(info, 'agents.siteOptional')).fill(site)
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'machines.form.save') }).click()
    await expect(page.getByRole('heading', { name: machine, level: 1 })).toBeVisible()
    await expect(page.getByRole('link', { name: site })).toBeVisible()
    // Editing: a guest added and taken away again, then cancelled.
    await page.getByRole('button', { name: text(info, 'machines.edit') }).click()
    await page.getByRole('button', { name: text(info, 'machines.form.addGuest') }).click()
    await expect(page.getByLabel(text(info, 'machines.form.vmid'), { exact: true })).toBeVisible()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'machines.form.removeGuest', { name: 1 }) }).click()
    await expect(page.getByLabel(text(info, 'machines.form.vmid'), { exact: true })).toHaveCount(0)
    await page.getByRole('button', { name: text(info, 'common.cancel') }).click()
    await expect(page.getByRole('button', { name: text(info, 'machines.edit') })).toBeVisible()

    // The own host on it: its site comes from the machine (D-93, D-98).
    await page.goto(`/hosts/${host}/settings`)
    await page.getByRole('button', { name: text(info, 'placement.edit') }).click()
    await page.getByLabel(text(info, 'hosts.machine'), { exact: true }).selectOption({ label: text(info, 'placement.machineAt', { machine, site }) })
    await expect(page.getByText(text(info, 'placement.siteOfMachine', { site }))).toBeVisible()
    // Directly on the machine (bare metal) there is no VMID.
    await expect(page.getByLabel(text(info, 'machines.form.vmid'), { exact: true })).toBeVisible()
    await page.getByLabel(text(info, 'machines.form.kind'), { exact: true }).selectOption('bare-metal')
    await expect(page.getByLabel(text(info, 'machines.form.vmid'), { exact: true })).toHaveCount(0)
    await looksRight(page)
    await page.locator('.host-placement-form').getByRole('button', { name: text(info, 'placement.save'), exact: true }).click()
    await expect(page.getByRole('link', { name: machine })).toBeVisible()
    await expect(page.getByRole('link', { name: site })).toBeVisible()
    await expect(page.getByText(text(info, 'placement.fromMachine'))).toBeVisible()

    // The start page with the site, the site, the machine
    await page.goto('/')
    await expect(page.getByRole('heading', { name: text(info, 'overview.title'), level: 1 })).toBeVisible()
    await page.getByRole('link', { name: site }).click()
    await expect(page.getByRole('heading', { name: site, level: 1 })).toBeVisible()
    await expect(page.getByRole('link', { name: host, exact: true })).toBeVisible()
    await looksRight(page)
    await page.getByRole('link', { name: machine }).first().click()
    await expect(page.getByRole('heading', { name: machine, level: 1 })).toBeVisible()
    await expect(page.getByRole('link', { name: host, exact: true })).toBeVisible()
    await expect(page.getByText(text(info, 'agents.state.connected')).first()).toBeVisible()
    await looksRight(page)

    // The search (D-100): from the top bar to a container
    await page.getByRole('button', { name: text(info, 'search.open') }).click()
    await page.getByRole('dialog', { name: text(info, 'search.title') }).getByRole('combobox').fill('sample-web')
    await expect(page.getByRole('option').filter({ hasText: 'rosdock-sample-web-1' })).toBeVisible()
    await looksRight(page)
    await page.keyboard.press('Enter')
    await expect(page.getByRole('heading', { name: 'rosdock-sample-web-1', level: 1 })).toBeVisible()

    // Graph and IP plan of the host (D-101, D-95). Phones show a hint instead of the graph;
    // it opens full screen.
    await page.goto(`/hosts/${host}/graph`)
    if (info.project.name.startsWith('phone')) {
      await expect(page.getByRole('heading', { name: text(info, 'graph.narrowTitle') })).toBeVisible()
      await looksRight(page)
      await page.getByRole('button', { name: text(info, 'graph.openFull') }).click()
    }
    await expect(page.getByText('rosdock-sample-web-1').first()).toBeVisible()
    await looksRight(page)
    for (const tool of ['graph.zoomIn', 'graph.zoomOut', 'graph.fit']) {
      await page.getByRole('button', { name: text(info, tool), exact: true }).click()
    }
    // The colour of a network for this host: the message stays after the reload (D-97). The
    // graph names the network in a chip (D-101).
    const front = 'rosdock-sample_front'
    await page
      .getByRole('button', { name: text(info, 'graph.networkLabel', { network: front }), exact: true })
      .filter({ visible: true })
      .first()
      .click()
    // The details lie beside or below the graph, never over it, and the graph fits again into
    // its smaller stage: the proxy on its far side stays in view.
    const stage = page.locator('.graph-stage')
    const proxyCard = stage.getByRole('button', { name: /rosdock-sample-proxy-1/ })
    await expect
      .poll(async () => {
        const [s, p, c] = await Promise.all([stage.boundingBox(), page.locator('.graph-panel').boundingBox(), proxyCard.boundingBox()])
        if (!s || !p || !c) {
          return 'missing'
        }
        if (p.x < s.x + s.width - 1 && p.x + p.width > s.x + 1 && p.y < s.y + s.height - 1 && p.y + p.height > s.y + 1) {
          return 'details over the graph'
        }
        const inside = c.x >= s.x - 1 && c.y >= s.y - 1 && c.x + c.width <= s.x + s.width + 1 && c.y + c.height <= s.y + s.height + 1
        return inside ? 'ok' : 'proxy outside the graph'
      })
      .toBe('ok')
    // A colour picked, taken back to automatic, picked again.
    await page.getByRole('group', { name: text(info, 'colors.palette') }).getByRole('button').first().click()
    await page.getByRole('button', { name: text(info, 'colors.reset') }).click()
    await expect(page.getByRole('button', { name: text(info, 'colors.reset') })).toHaveCount(0)
    await page.getByRole('group', { name: text(info, 'colors.palette') }).getByRole('button').first().click()
    await page.getByLabel(text(info, 'graph.scopeHost', { host })).check()
    // Each save is a commit; the server then reloads its settings and the page loads twice, once
    // itself and once on the live event. The message stays after both (seen in CI: it vanished).
    let loads = 0
    page.on('response', (r) => {
      if (r.url().includes(`/api/hosts/${host}/graph`)) {
        loads++
      }
    })
    const save = page.getByRole('button', { name: text(info, 'graph.saveColor') })
    for (const button of ['graph.saveColor', 'graph.resetColor']) {
      const before = loads
      await page.getByRole('button', { name: text(info, button) }).click()
      await expect.poll(() => loads - before).toBeGreaterThanOrEqual(2)
      await expect(page.getByText(text(info, 'graph.colorSaved'))).toBeVisible()
    }
    // After the reset the network is automatic again: the picker shows that, with the scope "all
    // hosts", and there is nothing to save (found by the AI review: it kept the old colour).
    await expect(save).toBeDisabled()
    await expect(page.getByLabel(text(info, 'graph.scopeGlobal'))).toBeChecked()
    await page.goto(`/hosts/${host}/ip-plan`)
    await expect(page.getByText(text(info, 'ipPlan.empty'))).toBeVisible()
    await looksRight(page)

    // A purpose of the IP plan, saved by a commit and taken back (D-92)
    await page.goto('/settings/ip-plan')
    await expect(page.getByRole('heading', { name: text(info, 'ipSettings.title'), level: 1 })).toBeVisible()
    await page.getByRole('button', { name: text(info, 'ipSettings.addPurpose') }).click()
    await page.getByLabel(text(info, 'ipSettings.name'), { exact: true }).fill('web')
    await page.getByLabel(text(info, 'ipSettings.cidr')).fill('10.20.0.0/16')
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'ipSettings.savePlan') }).click()
    await expect(page.getByText(text(info, 'ipSettings.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(page.getByLabel(text(info, 'ipSettings.name'), { exact: true })).toHaveValue('web')
    // A second purpose, moved before the first and back.
    await page.getByRole('button', { name: text(info, 'ipSettings.addPurpose') }).click()
    await page.getByLabel(text(info, 'ipSettings.name'), { exact: true }).last().fill('db')
    await page.getByRole('button', { name: text(info, 'ipSettings.up', { name: 'db' }) }).click()
    await expect(page.getByLabel(text(info, 'ipSettings.name'), { exact: true }).first()).toHaveValue('db')
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'ipSettings.down', { name: 'db' }) }).click()
    await expect(page.getByLabel(text(info, 'ipSettings.name'), { exact: true }).first()).toHaveValue('web')
    await page.getByRole('button', { name: text(info, 'ipSettings.remove', { name: 'db' }) }).click()
    await page.getByRole('button', { name: text(info, 'ipSettings.remove', { name: 'web' }) }).click()
    await page.getByRole('button', { name: text(info, 'ipSettings.savePlan') }).click()
    await expect(page.getByText(text(info, 'ipSettings.saved'), { exact: true })).toBeVisible()
    // The settings of the graph, saved as they are.
    await page.reload()
    await page.getByRole('button', { name: text(info, 'ipSettings.saveGraph') }).click()
    await expect(page.getByText(text(info, 'ipSettings.saved'), { exact: true })).toBeVisible()

    // The host leaves the machine, then the machine goes: one still named is kept.
    await page.goto(`/hosts/${host}/settings`)
    await page.getByRole('button', { name: text(info, 'placement.edit') }).click()
    await page.getByLabel(text(info, 'hosts.machine'), { exact: true }).selectOption({ label: text(info, 'machines.without') })
    await page.locator('.host-placement-form').getByRole('button', { name: text(info, 'placement.save'), exact: true }).click()
    // While the form is open there is no link either: wait for the saved facts, so that leaving
    // the page cannot cut the request short.
    await expect(page.getByRole('button', { name: text(info, 'placement.edit') })).toBeVisible()
    await expect(page.getByRole('link', { name: machine })).toHaveCount(0)
    await page.goto(`/machines/${machine}`)
    await page.getByRole('button', { name: text(info, 'machines.delete') }).first().click()
    await expect(page.getByText(text(info, 'machines.deleteConfirm', { name: machine }))).toBeVisible()
    check.mark()
    await page.getByRole('button', { name: text(info, 'machines.delete') }).last().click()
    await expect(page).toHaveURL(/\/machines$/)
  } catch (e) {
    await cleanUp(page, machine).catch(() => undefined)
    throw e
  }
  // The server reloads its settings after the commit of the deletion; until then the start
  // page still sees the site and stays the overview. Load it again until the host list comes,
  // so that a slow runner does not leave the tests that follow on the overview (seen in CI).
  // The start page sends to the host list only after it has loaded: wait for that each time.
  await expect(async () => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/hosts$/, { timeout: 3_000 })
  }).toPass({ timeout: 30_000 })
  // While the server reloads its settings, a page may still ask for the machine or site just
  // deleted and get a 404 (seen in CI): only that is let through, and only after the deletion.
  const esc = (s: string) => encodeURIComponent(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  await check(new RegExp(`/api/\\S*(${esc(machine)}|${esc(site)})(?=[/?#)]|$)`))
})
