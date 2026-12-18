import { readFile } from 'node:fs/promises'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { text, watch } from './helpers'

// Stage A5 in the browser: the export from the host list (6.17, D-140). The PNG is drawn
// from the SVG through a blob: image and a canvas, which only a real browser does, under the
// strict CSP; watch fails on any violation. An anonymised export holds no real name.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
const canary = 'c4n4ry-s3cr3t-9f1e'

async function signIn(page: Page, info: TestInfo) {
  await page.context().clearCookies()
  await page.goto('/hosts')
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
  await expect(page.getByRole('heading', { name: text(info, 'hosts.title'), level: 1 })).toBeVisible()
}

async function save(page: Page, info: TestInfo, format: 'svg' | 'png' | 'json'): Promise<{ name: string; body: Buffer }> {
  await page.getByRole('button', { name: text(info, 'export.button'), exact: true }).first().click()
  const dialog = page.getByRole('dialog', { name: text(info, 'export.title') })
  await expect(dialog).toBeVisible()
  await dialog.getByLabel(text(info, `export.formats.${format}`)).check()
  await expect(dialog.getByLabel(text(info, 'export.anonymize'))).toBeChecked()
  const download = page.waitForEvent('download')
  await dialog.getByRole('button', { name: text(info, 'export.start'), exact: true }).click()
  const file = await download
  await expect(dialog).toBeHidden()
  return { name: file.suggestedFilename(), body: await readFile(await file.path()) }
}

test('export: anonymised PNG, SVG and JSON from the host list', async ({ page }, info) => {
  const check = await watch(page)
  await signIn(page, info)
  await page.getByLabel(text(info, 'export.choose', { host }), { exact: true }).check()

  const png = await save(page, info, 'png')
  expect(png.name).toMatch(/^rosdock-.*-anon\.png$/)
  expect([...png.body.subarray(0, 8)]).toEqual([137, 80, 78, 71, 13, 10, 26, 10])
  expect(png.body.toString('latin1')).not.toContain(host)

  const svg = await save(page, info, 'svg')
  expect(svg.name).toMatch(/^rosdock-.*-anon\.svg$/)
  const s = svg.body.toString('utf8')
  expect(s).toContain('<svg ')
  // The embedded font is base64 and may hold any letters, such as "hrEF": left out here.
  expect(s.replace(/base64,[A-Za-z0-9+/=]+/g, 'base64,')).not.toMatch(/<script|href|<image|<foreignObject/i)
  // The stack names stay (chosen at first); the container names do not.
  expect(s).not.toContain(host)
  expect(s).not.toContain('rosdock-sample-web-1')

  const json = await save(page, info, 'json')
  const data = JSON.parse(json.body.toString('utf8')) as { format: string; anonymized: boolean; instance: string; hosts: unknown[] }
  expect(data).toMatchObject({ format: 'rosdock-export/2', anonymized: true, instance: 'rosdock' })
  expect(data.hosts).toHaveLength(1)
  const raw = json.body.toString('utf8')
  for (const real of [host, canary, 'rosdock-sample-web-1']) {
    expect(raw).not.toContain(real)
  }
  // The choice taken back at once.
  await page.getByRole('button', { name: text(info, 'export.clear', { count: 1 }) }).click()
  await expect(page.getByLabel(text(info, 'export.choose', { host }), { exact: true })).not.toBeChecked()
  await check()
})
