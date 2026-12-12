import { expect, test } from '@playwright/test'
import { text, watch } from './helpers'

// Mode proxy: the login proxy (here the header of the test) names the user; there is no
// login page and no sign-out button (prompt 5.2).
test('signed in by the proxy header', async ({ page }, info) => {
  const check = await watch(page)
  await page.goto('/')
  await expect(page).toHaveURL(/\/audit$/)
  await expect(page.locator('.actor')).toHaveText('alice')
  await expect(page.getByRole('button', { name: text(info, 'header.logout') })).toHaveCount(0)
  await expect(page.locator('tbody tr').first()).toContainText(text(info, 'events.auth.session.started', { ip: '' }).trim())

  await page.goto('/settings')
  await expect(page.getByText(text(info, 'header.proxyHint', { actor: 'alice' }))).toBeVisible()
  await expect(page.getByText(text(info, 'notices.config.proxy_confirm_text_only'))).toBeVisible()
  await page.goto('/login')
  await expect(page).toHaveURL(/\/audit$/)
  check()
})

// Straight to rosdock, past the proxy (M-AUTH-08): from the address of the proxy but without
// the user header, and from another address (::1 is not in the trusted ranges).
test('past the proxy nothing is served', async ({ request }) => {
  const host = { Host: 'localhost:8081' }
  for (const [url, code] of [
    ['http://127.0.0.1:8082', 'auth.proxy.header_missing'],
    ['http://[::1]:8082', 'auth.proxy.untrusted'],
  ] as const) {
    for (const path of ['/api/auth/session', '/', '/sw.js']) {
      const resp = await request.get(url + path, { headers: host })
      expect(resp.status(), url + path).toBe(403)
      expect(await resp.json()).toEqual({ error: { code } })
    }
  }
  const spoofed = await request.get('http://[::1]:8082/api/auth/session', { headers: { ...host, 'Remote-User': 'alice', 'X-Forwarded-For': '127.0.0.1' } })
  expect(spoofed.status()).toBe(403)
  expect((await request.get('http://[::1]:8082/healthz')).status()).toBe(200)
})
