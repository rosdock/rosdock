import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { chooseZone, noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// Stage A4.1 in the browser: the own host of the server, read from a replay of a real Docker
// (e2e/docker-replay.mjs), with its containers, a reveal, volumes, images and networks; in
// every size and both languages (prompt 6.18, 9, 10).

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
const canary = 'c4n4ry-s3cr3t-9f1e'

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

test('hosts: the own host, a container with a reveal, volumes, images, networks', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info, '/')
  await expect(page).toHaveURL(/\/hosts$/)
  await expect(page.getByRole('heading', { name: text(info, 'hosts.title'), level: 1 })).toBeVisible()
  const row = page.getByRole('row').filter({ hasText: host })
  // The containers as a ring, the parts in words for screen readers and phones.
  await expect(row).toContainText(text(info, 'hosts.ring.running', { count: 3 }))
  await expect(row).toContainText(text(info, 'hosts.ring.stopped', { count: 1 }))
  await expect(row).toContainText(text(info, 'host.own'))
  await looksRight(page)

  // The host: Docker of the recording, its containers.
  await row.getByRole('link', { name: host }).click()
  await expect(page.getByRole('heading', { name: host, level: 1 })).toBeVisible()
  await expect(page.getByText(text(info, 'host.ownHint'))).toBeVisible()
  await expect(page.getByText('29.10.2', { exact: false }).first()).toBeVisible()
  // Time zones (prompt 8.1): the browser's without a label; the server's (UTC, no TZ) and the
  // host's (its UTC offset from Docker) with one.
  await expect(page.locator('.when .zone')).toHaveCount(0)
  await chooseZone(page, info, 'server')
  await expect(page.locator('.when .zone').first()).toHaveText('UTC')
  await chooseZone(page, info, 'host')
  await expect(page.locator('.when .zone').first()).toHaveText('UTC+00:00')
  await looksRight(page)
  await chooseZone(page, info, 'browser')
  await expect(page.locator('.when .zone')).toHaveCount(0)

  const containers = page.getByRole('table', { name: text(info, 'host.tabs.containers'), exact: true })
  for (const name of ['rosdock-sample-proxy-1', 'rosdock-sample-web-1', 'rosdock-sample-worker-1', 'rosdock-sample-exited']) {
    await expect(containers.getByRole('link', { name })).toBeVisible()
  }
  await looksRight(page)

  // A container: the secret only after a click, gone after the next one.
  await containers.getByRole('link', { name: 'rosdock-sample-web-1' }).click()
  await expect(page.getByRole('heading', { name: 'rosdock-sample-web-1', level: 1 })).toBeVisible()
  await expect(page.getByText('DB_PASSWORD', { exact: true }).first()).toBeVisible()
  expect(await page.content()).not.toContain(canary)
  await looksRight(page)
  await page.getByRole('button', { name: text(info, 'secret.reveal', { name: 'DB_PASSWORD' }) }).click()
  await expect(page.getByText(canary, { exact: true }).first()).toBeVisible()
  await expect(page.getByRole('button', { name: text(info, 'secret.copy', { name: 'DB_PASSWORD' }) })).toBeVisible()
  await looksRight(page)
  await page.getByRole('button', { name: text(info, 'secret.hide', { name: 'DB_PASSWORD' }) }).click()
  expect(await page.content()).not.toContain(canary)
  const all = page.locator('.container-config .ui-box-actions button')
  await all.click()
  await expect(page.getByText(canary, { exact: false }).first()).toBeVisible()
  await expect(all).toContainText(text(info, 'secret.hideAll'))
  await looksRight(page)

  // Leaving the page forgets the values; the path leads back to the host.
  await page.getByRole('navigation', { name: text(info, 'ui.path') }).getByRole('link', { name: host, exact: true }).click()
  await expect(page.getByRole('heading', { name: host, level: 1 })).toBeVisible()
  expect(await page.content()).not.toContain(canary)

  // Volumes: the orphaned one alone with the filter.
  await page.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.volumes')}`) }).click()
  await expect(page.getByText('rosdock-sample_data')).toBeVisible()
  await page.getByRole('combobox', { name: new RegExp(`^${text(info, 'volumes.use')}`) }).selectOption('true')
  await expect(page.getByText('rosdock-sample-orphan')).toBeVisible()
  await expect(page.getByText('rosdock-sample_data')).toBeHidden()
  await looksRight(page)

  // Images and networks.
  await page.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.images')}`) }).click()
  await expect(page.getByText('nginx:1.29-alpine')).toBeVisible()
  await looksRight(page)
  // The short list of the recording has one page: its answer claims more, so there are
  // pages, forward and back.
  await pretend<{ total: number }>(page, /\/api\/hosts\/[^/]+\/images\?/, (p) => ({ ...p, total: 999 }))
  await page.reload()
  const pages = page.getByRole('navigation', { name: text(info, 'list.pages') })
  await pages.getByRole('button', { name: text(info, 'list.next') }).click()
  await expect(pages.getByRole('button', { name: text(info, 'list.previous') })).toBeEnabled()
  await looksRight(page)
  await pages.getByRole('button', { name: text(info, 'list.previous') }).click()
  await expect(pages.getByRole('button', { name: text(info, 'list.previous') })).toBeDisabled()
  await page.unrouteAll({ behavior: 'wait' })
  await page.getByRole('link', { name: new RegExp(`^${text(info, 'host.tabs.networks')}`) }).click()
  await expect(page.getByText('rosdock-sample_front')).toBeVisible()
  await page.getByRole('combobox', { name: new RegExp(`^${text(info, 'networks.members')}`) }).selectOption('true')
  await expect(page.getByText('rosdock-sample_front')).toBeHidden()
  await expect(page.getByRole('cell', { name: text(info, 'networks.emptyTag') }).first()).toBeVisible()
  await looksRight(page)
  // History (D-78): the stopped container with its start and its stop, from Docker's times.
  await page.goto(`/hosts/${host}/containers/rosdock-sample-exited`)
  await expect(page.getByRole('heading', { name: text(info, 'history.title'), level: 2 })).toBeVisible()
  const stop = page.getByRole('row').filter({ hasText: text(info, 'history.kinds.stop') })
  await expect(stop).toContainText(text(info, 'containers.exitCode', { code: 3 }))
  await expect(page.getByRole('row').filter({ hasText: text(info, 'history.kinds.start') })).toBeVisible()
  await expect(page.locator('svg.timeline')).toBeVisible()
  await looksRight(page)
  // A long history shows its last 20 entries, all on demand. The recording has two, so the
  // answer gets 22 here.
  await pretend<{ to: string; entries: { kind: string; time: string; container_id: string }[] }>(
    page,
    '**/api/hosts/*/containers/rosdock-sample-exited/history',
    (h) => {
      const id = h.entries[0]?.container_id ?? 'e2e'
      const end = Date.parse(h.to)
      h.entries = Array.from({ length: 22 }, (_, i) => ({ kind: i % 2 ? 'stop' : 'start', time: new Date(end - (22 - i) * 60_000).toISOString(), container_id: id }))
      return h
    },
  )
  await page.reload()
  await page.getByRole('button', { name: text(info, 'history.showAll', { count: 22 }) }).click()
  await expect(page.getByRole('button', { name: text(info, 'history.showAll', { count: 22 }) })).toHaveCount(0)
  await looksRight(page)
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})

// On a wide screen a page uses the full width beside the navigation; a field keeps
// a readable width of its own (--layout-form-max, 48 rem).
test('hosts: a page uses the full width of a wide screen', async ({ page }, info) => {
  test.skip(!info.project.name.startsWith('desktop'), 'the width of a wide screen')
  const check = await watch(page)
  await page.setViewportSize({ width: 2560, height: 1440 })
  await signIn(page, info, '/')
  const row = page.getByRole('row').filter({ hasText: host })
  await expect(row).toContainText(text(info, 'host.own'))
  await row.getByRole('link', { name: host }).click()
  await expect(page.getByRole('heading', { name: host, level: 1 })).toBeVisible()
  const [inner, width] = await page.evaluate(() => {
    const main = document.querySelector('.main') as HTMLElement
    const style = getComputedStyle(main)
    const section = main.querySelector(':scope > .page') as HTMLElement
    return [main.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight), section.getBoundingClientRect().width]
  })
  expect(inner).toBeGreaterThan(2000)
  expect(width).toBeCloseTo(inner, 0)

  await page.getByRole('button', { name: text(info, 'placement.edit') }).click()
  const field = await page.getByLabel(text(info, 'hosts.machine'), { exact: true }).boundingBox()
  expect(field?.width).toBeGreaterThan(0)
  expect(field?.width).toBeLessThanOrEqual(48 * 16)
  await looksRight(page)
  await check()
})
