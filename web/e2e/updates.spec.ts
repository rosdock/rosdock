import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { answer, navTo, noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// Stage A4.4 in the browser: the page "Updates" from the navigation, by stack and by image
// (D-139, D-141), "All images" from there, and on the page "Registries and updates" a registry, a
// changelog rule and an update command added and removed again (D-75, D-129, D-139, D-141); in every size and both
// languages. Removing them brings back the defaults, which take the keys out of
// /_rosdock.yml, so later tests find the settings as before.

const password = process.env.E2E_PASSWORD ?? ''
const registry = 'registry.e2e.example.org'
const pattern = 'ghcr.io/e2e/*'
/** A stack of the recording and the image of its container rosdock-sample-web-1. */
const stack = 'rosdock-sample'
const image = 'nginx:1.31-alpine'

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

// What the page of the real server lacks: the test server asks no registry, so no container has
// an update and so no command. Every container and stack gets one here (D-141), and the checks
// by hand are answered here, so that no registry on the internet is asked.
const command = 'cd /opt/e2e && docker compose pull app && docker compose up -d app'
type Container = { host: string; project?: string; name: string; command?: string }
type Stack = { host: string; project?: string; command?: string; command_there?: string; containers: Container[] }
type Command = { host: string; project?: string; containers: string[]; command: string }
type Meta = { enabled: boolean; running: boolean; done: number; total: number; finished?: string; trigger?: string; settings: { check_interval_hours: number } }
type Access = { ssh?: string; ssh_link?: string; url?: string }
type Updates = { access: Record<string, Access>; meta: Meta; groups: { commands?: Command[]; containers: Container[] }[]; stacks: Stack[] }
async function withCommands(page: Page, running: () => boolean) {
  await pretend<Updates>(page, '**/api/updates', (u) => {
    Object.assign(u.meta, { enabled: true, running: running(), done: 3, total: 9, trigger: 'schedule' })
    u.meta.finished = new Date(Date.now() - 5 * 60_000).toISOString()
    u.meta.settings.check_interval_hours = 24
    for (const c of [...u.groups, ...u.stacks].flatMap((g) => g.containers)) {
      c.command = command
    }
    for (const st of u.stacks) {
      st.command = `ssh root@192.0.2.5 "${command}"`
      st.command_there = command
      u.access[st.host] = { ssh: 'root@192.0.2.5', ssh_link: 'ssh://root@192.0.2.5', url: 'https://mesh.example.org/' }
    }
    for (const g of u.groups) {
      g.commands = g.containers.map((c) => ({ host: c.host, project: c.project, containers: [c.name], command: `${command} ${c.name}` }))
      // A second command for one image: the page shows every command, not only the first.
      if (g.containers.some((c) => c.name === 'rosdock-sample-worker-1')) {
        g.commands.push(...g.commands.map((c) => ({ ...c, command: `${c.command} again` })))
      }
    }
    return u
  })
  // As the server answers: 202 without a body, the check runs on.
  await answer(page, '**/api/updates/check', undefined, 202)
  await answer(page, '**/api/updates/check/refs', { queued: 1 })
}

/** cleanUp sets the default list again over the API: after a failure, so that the tests
 *  that follow start as before. */
async function cleanUp(page: Page) {
  await page.evaluate(async () => {
    const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
    const settings = (await (await fetch('/api/settings/updates')).json()) as { known: { registry: string }[] }
    await fetch('/api/settings/registries', {
      method: 'PUT',
      headers: { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ registries: settings.known.map((k) => k.registry) }),
    })
    await fetch('/api/settings/changelogs', {
      method: 'PUT',
      headers: { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ changelogs: [] }),
    })
    await fetch('/api/settings/update-commands', {
      method: 'PUT',
      headers: { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ update_commands: [] }),
    })
  })
}

test('updates: the page, all images, a registry added and removed', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/')
  try {
    await navTo(page, info, 'updates')
    await expect(page).toHaveURL(/\/updates$/)
    await expect(page.getByRole('heading', { name: text(info, 'updates.title'), level: 1 })).toBeVisible()
    await expect(page.getByRole('heading', { name: text(info, 'updates.meta.title') })).toBeVisible()
    await looksRight(page)

    // "Filter: All containers" stands in the address and lists every container of the
    // recording, by stack first, then by image once the stack view is off (D-141).
    await page.getByLabel(text(info, 'updates.show.label'), { exact: true }).selectOption({ label: text(info, 'updates.show.all') })
    await expect(page).toHaveURL(/show=all/)
    await expect(page.getByRole('heading', { name: text(info, 'updates.listTitleStacks'), exact: true })).toBeVisible()
    await expect(page.getByRole('table').first()).toBeVisible()
    await looksRight(page)
    await page.getByLabel(text(info, 'updates.stackView'), { exact: true }).uncheck()
    await expect(page).toHaveURL(/stacks=off/)
    await expect(page.getByRole('table', { name: text(info, 'updates.listTitle') })).toBeVisible()

    await page.getByRole('link', { name: text(info, 'updates.allImages') }).click()
    await expect(page).toHaveURL(/\/updates\/images$/)
    await expect(page.getByRole('heading', { name: text(info, 'allImages.title'), level: 1 })).toBeVisible()
    await expect(page.getByRole('table', { name: text(info, 'allImages.title') })).toBeVisible()
    await looksRight(page)

    // Commands and checks by hand (D-141), with the commands from withCommands: the whole
    // check, a stack at once, the command of a stack and of a container.
    // While a check runs, the button says how far it is and its symbol turns (D-143).
    let running = true
    await withCommands(page, () => running)
    await page.goto('/updates?show=all')
    const now = page.locator('.updates-actions').getByRole('button', { name: text(info, 'updates.checkNow') })
    await expect(now).toContainText(text(info, 'updates.meta.running', { done: 3, total: 9 }))
    await expect(now).toBeDisabled()
    const turns = () => now.locator('.icon').evaluate((i) => getComputedStyle(i).animationName)
    expect(await turns()).toMatch(/ui-button-turn/)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    expect(await turns()).toBe('none')
    await page.emulateMedia({ reducedMotion: null })
    await looksRight(page)
    running = false
    await page.reload()
    // Then it says when the last one was, with the exact time as a hint, and what started it.
    await expect(now).toContainText(text(info, 'updates.checkedAgo', { ago: info.project.name.endsWith('de') ? 'vor 5 Minuten' : '5 minutes ago' }))
    expect(await turns()).toBe('none')
    await now.focus()
    await expect(page.locator('.updates-actions .ui-tip-bubble')).toBeVisible()
    await expect(page.getByText(text(info, 'audit.triggers.auto'), { exact: true })).toBeVisible()
    await expect(page.getByText(text(info, 'updates.meta.hint'))).toBeVisible()
    await looksRight(page)
    // The server answers 202 without a body: no error may show (the error "code ui").
    const started = page.waitForResponse((r) => r.url().endsWith('/api/updates/check') && r.request().method() === 'POST')
    await now.click()
    expect((await started).status()).toBe(202)
    await expect(now).toBeEnabled()
    await expect(page.locator('.ui-notice-error')).toHaveCount(0)
    await page.getByRole('button', { name: text(info, 'updates.checkOne.stack', { stack }) }).click()
    const shown = page.getByRole('dialog').filter({ hasText: command })
    const run = page.getByRole('button', { name: text(info, 'updates.run.stackTitle', { project: stack }) })
    // The name of a symbol shows as a hint, for the keyboard too (D-142).
    await run.focus()
    await expect(page.locator('.ui-tip-bubble').filter({ hasText: text(info, 'updates.run.stackTitle', { project: stack }) })).toBeVisible()
    await run.click()
    await expect(shown).toBeVisible()
    await expect(shown.locator('pre')).toHaveText(`ssh root@192.0.2.5 "${command}"`)
    await looksRight(page)
    // Connecting first (D-145): the window shows the command without ssh, then opens the page in
    // a tab of its own, or the program for ssh, which the browser of the test does not have.
    await page.context().route('https://mesh.example.org/**', (r) => r.fulfill({ contentType: 'text/plain', body: 'mesh' }))
    const tab = page.context().waitForEvent('page')
    await shown.getByRole('button', { name: text(info, 'updates.run.openPage') }).click()
    const mesh = await tab
    await expect(mesh).toHaveURL('https://mesh.example.org/')
    await mesh.close()
    await expect(shown.locator('pre')).toHaveText(command)
    await shown.getByRole('button', { name: text(info, 'updates.run.openSSH') }).click()
    await expect(page).toHaveURL(/\/updates/)
    await looksRight(page)
    await shown.getByRole('button', { name: text(info, 'common.close') }).last().click()
    await expect(shown).toBeHidden()
    // The same two symbols for one image: its command and its check.
    const runImage = page.getByRole('button', { name: text(info, 'updates.run.imageTitle', { image }) })
    const checkImage = page.getByRole('button', { name: text(info, 'updates.checkOne.image', { image }) })
    await runImage.first().click()
    await expect(shown).toBeVisible()
    await expect(page.getByRole('dialog', { name: text(info, 'updates.run.imageTitle', { image }) })).toBeVisible()
    await shown.getByRole('button', { name: text(info, 'common.close') }).last().click()
    await checkImage.first().click()
    // The block of a stack folds away and back.
    const fold = page.getByRole('button', { name: text(info, 'common.fold', { name: stack }), exact: true })
    const web = page.getByRole('link', { name: 'rosdock-sample-web-1', exact: true })
    await expect(web).toBeVisible()
    await fold.click()
    await expect(web).toHaveCount(0)
    await looksRight(page)
    await fold.click()
    await expect(web).toBeVisible()
    // By image: the same symbols beside the image, or beside each stack when several use it.
    await page.getByLabel(text(info, 'updates.stackView'), { exact: true }).uncheck()
    await expect(page.getByRole('table', { name: text(info, 'updates.listTitle') })).toBeVisible()
    await looksRight(page)
    await runImage.first().click()
    await expect(shown).toBeVisible()
    await shown.getByRole('button', { name: text(info, 'common.close') }).last().click()
    const several = [text(info, 'updates.run.imageTitle', { image: 'alpine:3.25' }), text(info, 'updates.stacks.on', { project: stack, host: 'rosdock.example.org' })].join(' · ')
    await page.getByRole('button', { name: several }).last().click()
    await expect(shown).toContainText('again')
    await shown.getByRole('button', { name: text(info, 'common.close') }).last().click()
    await checkImage.first().click()
    await page.unrouteAll({ behavior: 'wait' })

    // The settings: add a registry, see it in the list, remove it again.
    await page.goto('/settings/registries')
    await expect(page.getByRole('heading', { name: text(info, 'registrySettings.title'), level: 1 })).toBeVisible()
    await looksRight(page)
    await page.getByLabel(text(info, 'registrySettings.add'), { exact: true }).fill(registry)
    await page.getByRole('button', { name: text(info, 'registrySettings.addButton'), exact: true }).click()
    await expect(page.getByRole('status').filter({ hasText: text(info, 'registrySettings.added', { name: registry }) })).toBeVisible()
    const list = page.getByRole('list', { name: text(info, 'registrySettings.allowedTitle') })
    await expect(list.getByText(registry, { exact: true })).toBeVisible()
    await page.getByRole('button', { name: text(info, 'registrySettings.remove', { name: registry }) }).click()
    await expect(page.getByRole('status').filter({ hasText: text(info, 'registrySettings.removed', { name: registry }) })).toBeVisible()
    await expect(list.getByText(registry, { exact: true })).toHaveCount(0)
    await expect(page.getByText(text(info, 'registrySettings.defaultList'))).toBeVisible()
    // Added once more and taken back with the default list.
    await page.getByLabel(text(info, 'registrySettings.add'), { exact: true }).fill(registry)
    await page.getByRole('button', { name: text(info, 'registrySettings.addButton'), exact: true }).click()
    await expect(list.getByText(registry, { exact: true })).toBeVisible()
    await page.getByRole('button', { name: text(info, 'registrySettings.restore') }).click()
    await expect(list.getByText(registry, { exact: true })).toHaveCount(0)
    await expect(page.getByText(text(info, 'registrySettings.defaultList'))).toBeVisible()
    // The settings of the check: a fixed time of day (D-166) needs an interval that fits into a
    // day; saved with one, then without it again as it was.
    const interval = page.getByLabel(text(info, 'registrySettings.interval'), { exact: true })
    const checkAt = page.getByLabel(text(info, 'registrySettings.checkAt'), { exact: true })
    const save = page.getByRole('button', { name: text(info, 'registrySettings.save') })
    const before = await interval.inputValue()
    await interval.fill('5')
    await checkAt.fill('03:00')
    await expect(page.getByText(text(info, 'registrySettings.checkAtInterval'))).toBeVisible()
    await expect(save).toBeDisabled()
    await interval.fill('6')
    await save.click()
    await expect(page.getByText(text(info, 'registrySettings.saved'), { exact: true })).toBeVisible()
    await page.reload()
    await expect(checkAt).toHaveValue('03:00')
    await expect(interval).toHaveValue('6')
    await interval.fill(before)
    await checkAt.fill('')
    await save.click()
    await expect(page.getByText(text(info, 'registrySettings.saved'), { exact: true })).toBeVisible()

    // A rule for changelog links: added with its link, removed again.
    await page.getByLabel(text(info, 'registrySettings.changelogs.image'), { exact: true }).fill(pattern)
    await page.getByLabel(text(info, 'registrySettings.changelogs.url'), { exact: true }).fill('https://changes.e2e.example.org/')
    await page.getByRole('button', { name: text(info, 'registrySettings.changelogs.add') }).click()
    await expect(page.getByRole('status').filter({ hasText: text(info, 'registrySettings.changelogs.added', { image: pattern }) })).toBeVisible()
    const rules = page.getByRole('list', { name: text(info, 'registrySettings.changelogs.title') })
    await expect(rules.getByText(pattern, { exact: true })).toBeVisible()
    await page.getByRole('button', { name: text(info, 'registrySettings.changelogs.remove', { image: pattern }) }).click()
    await expect(page.getByRole('status').filter({ hasText: text(info, 'registrySettings.changelogs.removed', { image: pattern }) })).toBeVisible()
    await expect(rules).toHaveCount(0)

    // An update command of one's own for a stack (D-141): added, shown with its command, removed again.
    const what = text(info, 'registrySettings.commands.target.stack', { name: 'e2e-stack' })
    await page.getByLabel(text(info, 'registrySettings.commands.name.stack'), { exact: true }).fill('e2e-stack')
    await page.getByLabel(text(info, 'registrySettings.commands.command'), { exact: true }).fill('ssh admin@192.0.2.5 ./update-e2e.sh')
    await page.getByRole('button', { name: text(info, 'registrySettings.commands.add') }).click()
    await expect(page.getByRole('status').filter({ hasText: text(info, 'registrySettings.commands.added', { what }) })).toBeVisible()
    const commands = page.getByRole('list', { name: text(info, 'registrySettings.commands.title') })
    await expect(commands.getByText('ssh admin@192.0.2.5 ./update-e2e.sh', { exact: true })).toBeVisible()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'registrySettings.commands.remove', { what }) }).click()
    await expect(page.getByRole('status').filter({ hasText: text(info, 'registrySettings.commands.removed', { what }) })).toBeVisible()
    await expect(commands).toHaveCount(0)
  } finally {
    await cleanUp(page)
  }
  await check()
})
