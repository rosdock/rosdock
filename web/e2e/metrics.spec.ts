import { expect, test, type Page, type Response, type TestInfo } from '@playwright/test'
import { noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// D-174, step 5 in the browser: the tab "Auslastung" of the own host and the usage of a
// container, from the read API of the server; every button of the range in every size and
// both languages (prompt 6.22, 9, 10). Step 5b: the host list with what the containers use.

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

/** span waits for the next answer of the read API and gives the range it was asked for. */
async function span(page: Page, act: () => Promise<void>): Promise<number> {
  const [res] = await Promise.all([page.waitForResponse((r: Response) => /\/metrics\?from=/.test(r.url()) && r.request().method() === 'GET'), act()])
  expect(res.status()).toBe(200)
  const q = new URL(res.url()).searchParams
  return Number(q.get('to')) - Number(q.get('from'))
}

/** earlier gives a time of a field of type datetime-local, hours earlier, as the field writes it. */
function earlier(value: string, hours: number): string {
  const d = new Date(`${value}:00Z`)
  d.setUTCHours(d.getUTCHours() - hours)
  return d.toISOString().slice(0, 16)
}

test('metrics: the usage of a host and a container, and every button of the range', async ({ page }, info) => {
  const check = await watch(page)
  // The states come per minute: a server started a moment ago may have none yet, so the
  // answer gets two minutes of one running container where it has none.
  type States = { now: number; states: { t: number; minutes: number; counts: Record<string, number> | null }[] | null }
  const running = { running: 1, unhealthy: 0, restarting: 0, paused: 0, sleeping: 0, stopped: 0, failed: 0 }
  await pretend<States>(page, /\/api\/hosts\/[^/]+\/metrics\?/, (p) =>
    p.states && !p.states.some((r) => r.counts) ? { ...p, states: [{ t: Math.floor(p.now / 60) * 60 - 120, minutes: 2, counts: running }] } : p,
  )
  await signIn(page, info, `/hosts/${host}`)
  await expect(page.getByRole('heading', { name: host, level: 1 })).toBeVisible()

  // The tab: the charts of the containers, the states, the space of Docker, what is not measured.
  const first = span(page, () => page.getByRole('link', { name: text(info, 'host.tabs.metrics'), exact: true }).click())
  expect(await first).toBe(24 * 3600)
  await expect(page).toHaveURL(new RegExp(`/hosts/${hostRe}/metrics$`))
  for (const key of ['cpu', 'memory', 'disk', 'net', 'docker', 'states']) {
    await expect(page.getByRole('heading', { name: text(info, `metrics.host.${key}`), level: 3 })).toBeVisible()
  }
  await expect(page.getByText(text(info, 'metrics.host.notMeasured'))).toBeVisible()

  // A chart over time and the chart of the states show their values as a table in their place,
  // by the button in their head, and the chart again by the same button.
  for (const key of ['cpu', 'states']) {
    const chart = page.locator(`[data-chart="${key}"]`)
    const toggle = chart.getByRole('button', { name: text(info, 'ui.chart.table', { label: text(info, `metrics.host.${key}`) }), exact: true })
    await expect(toggle).toHaveAttribute('aria-pressed', 'false')
    await expect(chart.getByRole('table')).toHaveCount(0)
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-pressed', 'true')
    await expect(chart.getByRole('table', { name: text(info, `metrics.host.${key}`), exact: true })).toBeVisible()
    await noOverflow(page)
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-pressed', 'false')
    await expect(chart.getByRole('table')).toHaveCount(0)
  }

  // The thresholds of the host are on its settings page; the tab links there.
  await expect(page.getByRole('link', { name: text(info, 'thresholdSettings.editHost'), exact: true })).toHaveAttribute('href', `/hosts/${host}/settings`)
  const presets = page.getByRole('group', { name: text(info, 'ui.range.label') })
  await expect(presets.getByRole('button', { name: text(info, 'ui.range.presets.24h') })).toHaveAttribute('aria-pressed', 'true')
  await noOverflow(page)
  await targetsBigEnough(page)

  // The presets ask for their span.
  expect(await span(page, () => presets.getByRole('button', { name: text(info, 'ui.range.presets.1h') }).click())).toBe(3600)
  await expect(presets.getByRole('button', { name: text(info, 'ui.range.presets.1h') })).toHaveAttribute('aria-pressed', 'true')
  expect(await span(page, () => presets.getByRole('button', { name: text(info, 'ui.range.presets.7d') }).click())).toBe(7 * 24 * 3600)

  // Earlier and later move by the length; later is off while the range follows now.
  const later = page.getByRole('button', { name: text(info, 'ui.range.later') })
  await expect(later).toBeDisabled()
  expect(await span(page, () => page.getByRole('button', { name: text(info, 'ui.range.earlier') }).click())).toBe(7 * 24 * 3600)
  await expect(later).toBeEnabled()
  expect(await span(page, () => later.click())).toBe(7 * 24 * 3600)
  await expect(later).toBeDisabled()

  // A range of choice: two hours up to the time the field holds.
  await presets.getByRole('button', { name: text(info, 'ui.range.presets.custom') }).click()
  const to = await page.getByLabel(text(info, 'ui.range.to'), { exact: true }).inputValue()
  await page.getByLabel(text(info, 'ui.range.from'), { exact: true }).fill(earlier(to, 2))
  const chosen = await span(page, () => page.getByRole('button', { name: text(info, 'ui.range.apply') }).click())
  expect(Math.abs(chosen - 2 * 3600)).toBeLessThanOrEqual(60)
  await expect(presets.getByRole('button', { name: text(info, 'ui.range.presets.custom') })).toHaveAttribute('aria-pressed', 'true')

  // What rosdock itself uses, folded below.
  await page.getByText(text(info, 'metrics.agent.title')).click()
  for (const key of ['cpu', 'memory', 'round', 'buffer']) {
    await expect(page.getByRole('heading', { name: text(info, `metrics.agent.${key}`), level: 4 })).toBeVisible()
  }
  await noOverflow(page)

  // A container: the same range buttons, its own charts.
  await span(page, async () => {
    await page.goto(`/hosts/${host}/containers/rosdock-sample-web-1`)
  })
  await expect(page.getByRole('heading', { name: text(info, 'metrics.container.title') })).toBeVisible()
  for (const key of ['cpu', 'memory', 'disk', 'net', 'pids']) {
    await expect(page.getByRole('heading', { name: text(info, `metrics.container.${key}`), level: 3, exact: true })).toBeVisible()
  }
  const box = page.locator('.container-metrics')
  expect(await span(page, () => box.getByRole('button', { name: text(info, 'ui.range.presets.1h') }).click())).toBe(3600)
  await noOverflow(page)
  await targetsBigEnough(page)
  await check()
})

test('metrics: the host list shows, sorts by and filters on what the containers use', async ({ page }, info) => {
  const check = await watch(page)
  // Fixed values, whatever the own host measured so far: a line with a gap, the share now.
  const day = (v: number) => Array.from({ length: 96 }, (_, i) => (i > 40 && i < 50 ? null : v + (i % 7)))
  await pretend<{ items: Record<string, unknown>[] }>(page, /\/api\/hosts(\?|$)/, (p) => ({
    ...p,
    items: p.items.map((h) => ({ ...h, usage: { at: Math.floor(Date.now() / 1000), cpu: 42, memory: 81, cpu_24h: day(30), memory_24h: day(70) } })),
  }))
  await signIn(page, info, '/hosts')
  await expect(page.getByRole('heading', { name: text(info, 'hosts.title'), level: 1 })).toBeVisible()
  const row = page.getByRole('row').filter({ hasText: host })
  await expect(row.getByRole('img', { name: text(info, 'hosts.usage.cpuLine') })).toBeVisible()
  await expect(row.getByRole('img', { name: text(info, 'hosts.usage.memoryLine') })).toBeVisible()
  await expect(row).toContainText('42')
  await expect(row).toContainText('81')
  await noOverflow(page)
  await targetsBigEnough(page)

  // Sorting and the filter go to the server; what it keeps depends on what the own host
  // really uses, so the test waits for the answer and checks the page in its state.
  const asked = (key: string, value: string) =>
    page.waitForResponse((r) => new URL(r.url()).pathname === '/api/hosts' && new URL(r.url()).searchParams.get(key) === value && r.status() === 200)
  const sorted = asked('sort', '-memory')
  await page.getByLabel(text(info, 'list.sort'), { exact: true }).selectOption({ label: text(info, 'hosts.sort.memory') })
  await sorted
  const filtered = asked('usage', 'memory-80')
  await page.getByLabel(text(info, 'hosts.usage.filter'), { exact: true }).selectOption({ label: text(info, 'hosts.usage.above.memory', { percent: 80 }) })
  // The page shows what the server kept, whatever that is.
  const kept = ((await (await filtered).json()) as { items: { name: string }[] }).items
  // A row by the link of its exact name: one name may be part of another.
  const rowOf = (name: string) => page.getByRole('row').filter({ has: page.getByRole('link', { name, exact: true }) })
  for (const h of kept) {
    await expect(rowOf(h.name)).toBeVisible()
  }
  await expect(rowOf(host)).toHaveCount(kept.some((h) => h.name === host) ? 1 : 0)
  await noOverflow(page)
  await check()
})
