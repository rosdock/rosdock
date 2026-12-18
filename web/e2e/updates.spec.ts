import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { navTo, noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage A4.4 in the browser: the page "Updates" from the navigation, by stack and by image
// (D-139, D-141), "All images" from there, and on the page "Registries and updates" a registry, a
// changelog rule and an update command added and removed again (D-75, D-129, D-139, D-141); in every size and both
// languages. Removing them brings back the defaults, which take the keys out of
// /_rosdock.yml, so later tests find the settings as before.

const password = process.env.E2E_PASSWORD ?? ''
const registry = 'registry.e2e.example.org'
const pattern = 'ghcr.io/e2e/*'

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
