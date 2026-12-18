import { networkInterfaces } from 'node:os'
import { expect, test } from '@playwright/test'
import { text, watch } from './helpers'

// Mode proxy: the login proxy (here e2e/login-proxy.mjs, always user alice) names the user;
// there is no login page (prompt 5.2).
test('signed in by the proxy header', async ({ page }, info) => {
  const check = await watch(page)
  await page.goto('/')
  await expect(page).toHaveURL(/\/hosts$/)
  await expect(page.locator('.actor')).toHaveText('alice')
  await page.goto('/audit')
  await expect(page.locator('tbody tr').first()).toContainText(text(info, 'events.auth.session.started', { ip: '' }).trim())

  await page.goto('/settings')
  await expect(page.getByText(text(info, 'header.proxyHint', { actor: 'alice' }))).toBeVisible()
  // ROSDOCK_AUTH_PROXY_LOGOUT_URL is set: no hint that signing out works only at the proxy.
  await expect(page.getByText(text(info, 'header.proxyNoLogout'))).toHaveCount(0)
  await page.goto('/login')
  await expect(page).toHaveURL(/\/hosts$/)
  await check()
})

// D-111: mode proxy has no reconfirmation; a machine token is created without the dialog.
test('dangerous actions without reconfirmation', async ({ page }, info) => {
  const check = await watch(page)
  await page.goto('/tokens')
  await page.getByRole('button', { name: text(info, 'tokens.create') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'tokens.create') })
  await dialog.getByLabel(text(info, 'tokens.name'), { exact: true }).fill('proxy-e2e')
  await dialog.getByLabel(text(info, 'tokens.scopeAll')).check()
  await dialog.getByRole('button', { name: text(info, 'tokens.createSubmit') }).click()
  await expect(dialog.getByText(text(info, 'tokens.once'))).toBeVisible()
  await expect(page.getByRole('dialog', { name: text(info, 'reconfirm.title') })).toHaveCount(0)
  await check()
})

// D-111: with ROSDOCK_AUTH_PROXY_LOGOUT_URL the sign-out button ends the session in rosdock
// and then opens the sign-out address of the login proxy.
test('sign out through the login proxy', async ({ page }, info) => {
  await page.goto('/hosts')
  await page.getByRole('button', { name: text(info, 'header.logout') }).click()
  await expect(page).toHaveURL(/\/proxy-sign-out$/)
  await expect(page.getByText('signed out at the login proxy')).toBeVisible()
  // The next visit starts a new session; the audit log shows the sign-out.
  await page.goto('/audit')
  await expect(page.locator('tbody')).toContainText(text(info, 'events.auth.logout', { ip: '' }).trim())
})

// Addresses of this machine that rosdock does not trust as proxy (it trusts only 127.0.0.1):
// the first outward IPv4 address, and ::1 where the machine has IPv6.
function untrusted(): string[] {
  const all = Object.values(networkInterfaces()).flatMap((list) => list ?? [])
  const out: string[] = []
  const v4 = all.find((a) => !a.internal && a.family === 'IPv4')
  if (v4) {
    out.push(v4.address)
  }
  if (all.some((a) => a.address === '::1')) {
    out.push('[::1]')
  }
  return out
}

// Straight to rosdock, past the proxy (M-AUTH-08): from the address of the proxy but without
// the user header, and from addresses outside the trusted ranges, even with the header and
// a forged X-Forwarded-For.
test('past the proxy nothing is served', async ({ request }) => {
  const host = { Host: 'localhost:8081' }
  const others = untrusted()
  expect(others.length).toBeGreaterThan(0)
  const cases = [['127.0.0.1', 'auth.proxy.header_missing'], ...others.map((a) => [a, 'auth.proxy.untrusted'])]
  for (const [addr, code] of cases) {
    for (const path of ['/api/auth/session', '/', '/sw.js']) {
      const resp = await request.get(`http://${addr}:8082${path}`, { headers: host })
      expect(resp.status(), addr + path).toBe(403)
      expect(await resp.json()).toEqual({ error: { code } })
    }
  }
  for (const addr of others) {
    const forged = await request.get(`http://${addr}:8082/api/auth/session`, {
      headers: { ...host, 'Remote-User': 'alice', 'X-Forwarded-For': '127.0.0.1' },
    })
    expect(forged.status(), addr).toBe(403)
    expect(await forged.json()).toEqual({ error: { code: 'auth.proxy.untrusted' } })
    expect((await request.get(`http://${addr}:8082/healthz`)).status(), addr).toBe(200)
  }
})
