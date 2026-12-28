import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, targetsBigEnough, text, watch } from './helpers'

// D-174, step 6b in the browser: the thresholds of the metrics for all hosts and for the own
// host, each saved by a commit and taken back; a fault shows at its field before saving; in
// every size and both languages. The settings are empty again at the end.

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

/** cleanUp empties the thresholds over the API: after a failure, so that the tests that follow
 *  start as before. */
async function cleanUp(page: Page) {
  await page.evaluate(async (h) => {
    const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
    const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
    await fetch('/api/settings/thresholds', { method: 'PUT', headers, body: '{}' })
    await fetch(`/api/hosts/${encodeURIComponent(h)}/thresholds`, { method: 'PUT', headers, body: '{}' })
  }, host)
}

/** row is the frame of one threshold. */
const row = (page: Page, info: TestInfo, name: string) => page.getByRole('group', { name: text(info, `thresholdSettings.names.${name}`), exact: true })

test('thresholds: for all hosts and for the own host, a fault at its field', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/settings')
  try {
    await page.getByRole('link', { name: new RegExp(`^${text(info, 'thresholdSettings.title')}`) }).click()
    await expect(page).toHaveURL(/\/settings\/thresholds$/)
    await expect(page.getByRole('heading', { name: text(info, 'thresholdSettings.title'), level: 1 })).toBeVisible()

    // All hosts: 10 minutes, the CPU from 85 % and 95 %.
    const duration = page.getByRole('group', { name: text(info, 'thresholdSettings.minutes'), exact: true })
    await duration.getByLabel(text(info, 'thresholdSettings.minutesMode'), { exact: true }).selectOption('own')
    // Emptying the field to type a new number keeps the field and the choice.
    const minutes = duration.getByLabel(text(info, 'thresholdSettings.minutesField'), { exact: true })
    await minutes.fill('')
    await expect(minutes).toBeVisible()
    await minutes.fill('10')
    const cpu = row(page, info, 'host_cpu_percent')
    await cpu.getByLabel(text(info, 'thresholdSettings.mode'), { exact: true }).selectOption('own')
    await cpu.getByLabel(text(info, 'thresholdSettings.warningPercent'), { exact: true }).fill('85')
    await cpu.getByLabel(text(info, 'thresholdSettings.errorPercent'), { exact: true }).fill('95')
    // A size without its unit: the fault shows at the field, nothing is saved.
    const disk = row(page, info, 'docker_disk_bytes')
    await disk.getByLabel(text(info, 'thresholdSettings.mode'), { exact: true }).selectOption('own')
    await disk.getByLabel(text(info, 'thresholdSettings.warning'), { exact: true }).fill('200')
    await expect(disk.getByText(text(info, 'thresholdSettings.faults.bytes'))).toBeVisible()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'thresholdSettings.save') }).click()
    await expect(page.getByText(text(info, 'thresholdSettings.fix'))).toBeVisible()
    await disk.getByLabel(text(info, 'thresholdSettings.warning'), { exact: true }).fill('200GB')
    await page.getByRole('button', { name: text(info, 'thresholdSettings.save') }).click()
    await expect(page.getByText(text(info, 'thresholdSettings.saved'))).toBeVisible()
    await page.reload()
    await expect(row(page, info, 'host_cpu_percent').getByLabel(text(info, 'thresholdSettings.warningPercent'), { exact: true })).toHaveValue('85')
    await expect(row(page, info, 'docker_disk_bytes').getByLabel(text(info, 'thresholdSettings.warning'), { exact: true })).toHaveValue('200GB')

    // The own host takes them over, and turns the CPU off: on its settings page, which the tab
    // "Auslastung" links to.
    await page.goto(`/hosts/${host}/metrics`)
    await page.getByRole('link', { name: text(info, 'thresholdSettings.editHost') }).click()
    await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/settings$`))
    await expect(page.getByRole('heading', { name: text(info, 'thresholdSettings.hostTitle'), exact: true })).toBeVisible()
    // The page has more boxes with a button "Save": the one of the thresholds.
    const thresholds = page.locator('.host-thresholds')
    const hostCPU = row(page, info, 'host_cpu_percent')
    const mode = hostCPU.getByLabel(text(info, 'thresholdSettings.mode'), { exact: true })
    const above = text(info, 'thresholdSettings.inheritGlobal', { value: text(info, 'thresholdSettings.both', { warning: '85 %', error: '95 %' }) })
    await expect(mode.locator('option:checked')).toHaveText(above)
    await expect(
      page
        .getByRole('group', { name: text(info, 'thresholdSettings.minutes'), exact: true })
        .getByLabel(text(info, 'thresholdSettings.minutesMode'), { exact: true })
        .locator('option:checked'),
    ).toHaveText(text(info, 'thresholdSettings.inheritGlobal', { value: text(info, 'thresholdSettings.minutesValue', { minutes: 10 }) }))
    await mode.selectOption('off')
    await looksRight(page)
    await thresholds.getByRole('button', { name: text(info, 'thresholdSettings.save') }).click()
    await expect(page.getByText(text(info, 'thresholdSettings.saved'))).toBeVisible()
    await page.reload()
    await expect(row(page, info, 'host_cpu_percent').getByLabel(text(info, 'thresholdSettings.mode'), { exact: true })).toHaveValue('off')

    // Taken back: the host as above again, all hosts without thresholds.
    await row(page, info, 'host_cpu_percent').getByLabel(text(info, 'thresholdSettings.mode'), { exact: true }).selectOption('inherit')
    await thresholds.getByRole('button', { name: text(info, 'thresholdSettings.save') }).click()
    await expect(page.getByText(text(info, 'thresholdSettings.saved'))).toBeVisible()
    await page.goto('/settings/thresholds')
    await page
      .getByRole('group', { name: text(info, 'thresholdSettings.minutes'), exact: true })
      .getByLabel(text(info, 'thresholdSettings.minutesMode'), { exact: true })
      .selectOption('inherit')
    for (const name of ['host_cpu_percent', 'docker_disk_bytes']) {
      await row(page, info, name).getByLabel(text(info, 'thresholdSettings.mode'), { exact: true }).selectOption('inherit')
    }
    await page.getByRole('button', { name: text(info, 'thresholdSettings.save') }).click()
    await expect(page.getByText(text(info, 'thresholdSettings.saved'))).toBeVisible()
    await page.reload()
    await expect(row(page, info, 'host_cpu_percent').getByLabel(text(info, 'thresholdSettings.mode'), { exact: true })).toHaveValue('inherit')
  } catch (e) {
    await cleanUp(page).catch(() => undefined)
    throw e
  }
  await check()
})
