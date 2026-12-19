import { expect, test } from '@playwright/test'
import { chooseLanguage, navTo, noOverflow, pageSize, targetsBigEnough, text, watch } from './helpers'

const password = process.env.E2E_PASSWORD ?? ''

test.beforeEach(async ({ context }) => {
  await context.clearCookies()
})

test('sign in, audit log live, settings, language, sign out', async ({ page, request, baseURL }, info) => {
  const check = await watch(page)
  const wide = (page.viewportSize()?.width ?? 0) >= 640

  // The shell is public and carries the strict policy (D-11, prompt 5.10).
  const resp = await page.goto('/audit')
  const csp = resp?.headers()['content-security-policy'] ?? ''
  expect(csp).toContain("script-src 'self'")
  expect(csp).toContain("require-trusted-types-for 'script'")
  expect(csp).not.toContain('unsafe-')
  await expect(page).toHaveURL(/\/login\?next=(%2F|\/)audit$/)
  await expect(page.getByRole('heading', { name: text(info, 'app.name') })).toBeVisible()
  await expect(page.getByLabel(text(info, 'login.totp'))).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  // A wrong password: the same message whichever factor failed.
  await page.getByLabel(text(info, 'login.password')).fill('wrong password, long enough')
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
  await expect(page.getByRole('alert')).toHaveText(text(info, 'errors.auth.login.invalid'))

  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
  await expect(page).toHaveURL(/\/audit$/)
  await expect(page.getByRole('heading', { name: text(info, 'audit.title'), level: 1 })).toBeVisible()
  const ip = /(127\.0\.0\.1|::1)/
  await expect(page.getByText(text(info, 'events.auth.login.succeeded', { ip: '' }).trim()).first()).toBeVisible()
  await expect(page.locator('tbody tr').first()).toContainText(ip)

  // A filter that finds nothing, taken back; then two entries a page, so the log has more.
  // What a person did says so, and the filter takes only that (D-143).
  await page.getByLabel(text(info, 'audit.trigger'), { exact: true }).selectOption('person')
  await page.getByRole('button', { name: text(info, 'audit.apply') }).click()
  const table = page.getByRole('table', { name: text(info, 'audit.title') })
  await expect(table.getByText(text(info, 'audit.triggers.person'), { exact: true }).first()).toBeVisible()
  await expect(table.getByText(text(info, 'audit.triggers.auto'), { exact: true })).toHaveCount(0)
  await page.getByLabel(text(info, 'audit.actor'), { exact: true }).fill('nobody-e2e')
  await page.getByRole('button', { name: text(info, 'audit.apply') }).click()
  await expect(page.getByText(text(info, 'audit.empty'))).toBeVisible()
  await pageSize(page, /\/api\/audit(\?|$)/, 2)
  await page.getByRole('button', { name: text(info, 'audit.reset') }).click()
  // The live log may add an entry meanwhile: count from what shows.
  await expect(page.getByRole('button', { name: text(info, 'audit.more') })).toBeVisible()
  const rows = await page.locator('tbody tr').count()
  await page.getByRole('button', { name: text(info, 'audit.more') }).click()
  await expect.poll(() => page.locator('tbody tr').count()).toBeGreaterThan(rows)
  await page.unrouteAll({ behavior: 'wait' })

  // The UTC time of an entry (prompt 8.1): in a tooltip on focus, so a tap or the keyboard
  // reach it without hover (prompt 9), in every size.
  const when = page.locator('.when-tip').first()
  const utc = when.locator('.ui-tip-bubble')
  await page.mouse.move(0, 0) // the pointer of the sign-in click may rest on the first time
  await expect(utc).toBeHidden()
  await when.focus()
  await expect(utc).toBeVisible()
  await expect(utc).toHaveText(/UTC$/)
  await when.blur()

  // Navigation at the bottom below 640 px, at the side from there on (prompt 9).
  const nav = page.getByRole('navigation', { name: text(info, 'nav.label') })
  const box = await nav.boundingBox()
  const vp = page.viewportSize()
  expect(box).not.toBeNull()
  if (wide) {
    expect(box!.x).toBeLessThan(5)
    expect(box!.height).toBeGreaterThan(box!.width)
  } else {
    expect(box!.y + box!.height).toBeGreaterThan(vp!.height - 5)
  }
  await noOverflow(page)
  await targetsBigEnough(page)

  // Live: an entry from elsewhere appears without a reload (architecture 7.5).
  const failed = await request.post('/api/auth/login', {
    headers: { Origin: baseURL ?? '' },
    data: { password: 'another wrong password', totp: '' },
  })
  expect(failed.status()).toBe(401)
  await expect(page.locator('tbody tr').first()).toContainText(text(info, 'factors.password'))

  // Settings: the password only as ***, with the notice that it is set directly.
  await navTo(page, info, 'settings')
  await expect(page).toHaveURL(/\/settings$/)
  await expect(page.getByText(text(info, 'notices.config.secret_direct', { name: 'ROSDOCK_AUTH_PASSWORD' }))).toBeVisible()
  const row = page.getByRole('row').filter({ has: page.getByText('ROSDOCK_AUTH_PASSWORD', { exact: true }) })
  await expect(row).toContainText('***')
  expect(await page.content()).not.toContain(password)
  await noOverflow(page)
  await targetsBigEnough(page)

  // A deep link loads the shell (D-42); an unknown page says so.
  await page.reload()
  await expect(page.getByRole('heading', { name: text(info, 'settings.title'), level: 1 })).toBeVisible()
  await page.goto('/no/such/page')
  await expect(page.getByRole('heading', { name: text(info, 'notFound.title') })).toBeVisible()

  // The language can be switched and is remembered.
  const other = info.project.use.locale?.startsWith('de') ? 'en' : 'de'
  await page.goto('/audit')
  await chooseLanguage(page, info, other)
  await expect(page.locator('html')).toHaveAttribute('lang', other)
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('lang', other)
  await page.evaluate(() => localStorage.removeItem('rosdock.language'))

  // Sign out ends the session at once.
  await page.reload()
  await page.getByRole('button', { name: text(info, 'header.logout') }).click()
  await expect(page).toHaveURL(/\/login$/)
  await page.goto('/settings')
  await expect(page).toHaveURL(/\/login\?next=(%2F|\/)settings$/)
  await check()
})

test('installable: manifest, icons and service worker', async ({ page, request }) => {
  const check = await watch(page)
  const manifest = await request.get('/manifest.webmanifest')
  expect(manifest.headers()['content-type']).toBe('application/manifest+json')
  const m = (await manifest.json()) as { icons: { src: string }[] }
  for (const icon of m.icons) {
    expect((await request.get(icon.src)).status(), icon.src).toBe(200)
  }
  await page.goto('/login')
  const scope = await page.evaluate(async () => (await navigator.serviceWorker.ready).scope)
  expect(scope).toMatch(/\/$/)
  // The service worker never answers for the API.
  const api = await page.evaluate(async () => (await fetch('/api/auth/session')).status)
  expect(api).toBe(401)
  await check()
})

// The pattern page is served only by the development server, never by rosdock (D-109).
test('no pattern page in the build', async ({ request }) => {
  // An unknown path gets the shell of the UI (D-42).
  const body = await (await request.get('/patterns.html')).text()
  expect(body).toContain('rosdock-languages')
  expect(body).not.toContain('Musterseite')
  expect(body).not.toContain('src/patterns')
})

// One light design, also when the system asks for a dark one (prompt 4.2).
test('light design only', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/login')
  const looks = await page.evaluate(() => {
    const s = getComputedStyle(document.documentElement)
    return { bg: s.backgroundColor, scheme: s.colorScheme }
  })
  // --color-page of the design system: the grey tint from navy (D-106).
  expect(looks).toEqual({ bg: 'rgb(238, 241, 245)', scheme: 'light' })
})
