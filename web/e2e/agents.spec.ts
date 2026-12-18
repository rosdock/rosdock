import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { pretend, noOverflow, targetsBigEnough, text, watch } from './helpers'

// Stage A3 in the browser: create an agent with its invite, mute and revoke it (with the
// reconfirmation), create and revoke a machine token, and look at the repository; in every
// size and both languages (prompt 9, 10). The projects share one server: names carry the
// name of the project.

const password = process.env.E2E_PASSWORD ?? ''

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

// reconfirm answers the reconfirmation (prompt 5.2); each test signs in afresh, so its first
// action under /api/confirm/ always asks for it.
async function reconfirm(page: Page, info: TestInfo) {
  const dialog = page.getByRole('dialog', { name: text(info, 'reconfirm.title') })
  await expect(dialog).toBeVisible()
  await dialog.getByLabel(text(info, 'reconfirm.password')).fill(password)
  await dialog.getByRole('button', { name: text(info, 'reconfirm.submit') }).click()
  await expect(dialog).toBeHidden()
}

test('agents: create with an invite, mute, revoke', async ({ page }, info) => {
  const check = await watch(page)
  const name = `${info.project.name}.e2e.example.org`
  await signIn(page, info, '/agents')
  await expect(page).toHaveURL(/\/agents$/)
  await expect(page.getByRole('heading', { name: text(info, 'agents.title'), level: 1 })).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  await page.getByRole('button', { name: text(info, 'agents.create') }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel(text(info, 'agents.name')).fill(name)
  await dialog.getByRole('button', { name: text(info, 'agents.createSubmit') }).click()
  await expect(dialog.getByText(text(info, 'invite.once'))).toBeVisible()
  const commands = await dialog.locator('pre').textContent()
  expect(commands).toMatch(/rdi1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/)
  expect(commands).toContain('docker compose up -d')
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'common.close') }).last().click()

  // The token is in no other answer: the list does not show it.
  const token = commands!.match(/rdi1\.[A-Za-z0-9_.-]+/)![0]
  const row = page.getByRole('row').filter({ hasText: name })
  await expect(row).toContainText(text(info, 'agents.state.never'))
  expect(await page.content()).not.toContain(token)

  // The agent's page: mute and unmute (one commit each).
  await row.getByRole('link', { name }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'agent.mute') }).click()
  const mute = page.getByRole('dialog', { name: text(info, 'agent.mute') })
  await mute.getByLabel(text(info, 'agent.muteReason')).fill('e2e')
  await mute.getByRole('button', { name: text(info, 'agent.mute') }).click()
  await expect(page.getByText(text(info, 'agent.muted'))).toBeVisible()
  await page.getByRole('button', { name: text(info, 'agent.unmute') }).click()
  await expect(page.getByRole('button', { name: text(info, 'agent.mute') })).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  // A new invite while the agent never connected, with the token and the commands copied.
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
  await page.getByRole('button', { name: text(info, 'agent.newInvite') }).click()
  const invite = page.getByRole('dialog').filter({ hasText: text(info, 'invite.once') })
  await expect(invite).toBeVisible()
  await invite.getByRole('button', { name: text(info, 'invite.copyToken') }).click()
  await expect(invite.getByRole('button', { name: text(info, 'invite.copied') }).first()).toBeVisible()
  await invite.getByRole('button', { name: text(info, 'invite.copyCommands') }).click()
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain('docker compose up -d')
  await invite.getByRole('button', { name: text(info, 'common.close') }).last().click()
  await expect(invite).toBeHidden()

  // A warning about the agent, acknowledged. Only a connected agent can earn one, so the answer
  // of the server gets it here until the acknowledgement.
  let warned = true
  const path = `**/api/agents/${encodeURIComponent(name)}`
  await pretend<object>(page, path, (a) => (warned ? { ...a, security_warning: { code: 'protocol.sender_mismatch', time: new Date().toISOString() } } : a))
  await page.route(`${path}/security-warning/acknowledge`, async (route) => {
    warned = false
    await route.fulfill({ status: 204 })
  })
  await page.reload()
  const warning = page.getByText(text(info, 'agent.warnings.protocol_sender_mismatch'))
  await expect(warning).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)
  await page.getByRole('button', { name: text(info, 'agent.acknowledge') }).click()
  await expect(warning).toHaveCount(0)
  await page.unrouteAll({ behavior: 'wait' })

  // Revoke: asked once more, then the reconfirmation (prompt 5.2); cancelled at first, so the
  // agent stays as it is.
  await page.getByRole('button', { name: text(info, 'agent.revoke') }).click()
  await page.getByRole('dialog', { name: text(info, 'agent.revokeTitle') }).getByRole('button', { name: text(info, 'agent.revoke') }).click()
  const ask = page.getByRole('dialog', { name: text(info, 'reconfirm.title') })
  await ask.getByRole('button', { name: text(info, 'reconfirm.cancel') }).click()
  await expect(ask).toBeHidden()
  await expect(page.getByText(text(info, 'agent.revokedHint'))).toHaveCount(0)
  await page.getByRole('button', { name: text(info, 'agent.revoke') }).click()
  await page.getByRole('dialog', { name: text(info, 'agent.revokeTitle') }).getByRole('button', { name: text(info, 'agent.revoke') }).click()
  await reconfirm(page, info)
  await expect(page.getByText(text(info, 'agent.revokedHint'))).toBeVisible()
  // Replace asks once more as well; cancelled here, the agent stays revoked.
  await page.getByRole('button', { name: text(info, 'agent.replace') }).click()
  const replace = page.getByRole('dialog', { name: text(info, 'agent.replaceTitle') })
  await expect(replace.getByText(text(info, 'agent.replaceText', { agent: name }))).toBeVisible()
  await replace.getByRole('button', { name: text(info, 'common.cancel') }).click()
  await expect(replace).toBeHidden()
  await expect(page.getByText(text(info, 'agent.revokedHint'))).toBeVisible()
  await check()
})

test('machine tokens and repository', async ({ page }, info) => {
  const check = await watch(page)
  const name = `e2e-${info.project.name}`
  await signIn(page, info, '/tokens')
  await expect(page.getByRole('heading', { name: text(info, 'tokens.title'), level: 1 })).toBeVisible()
  await page.getByRole('button', { name: text(info, 'tokens.create') }).click()
  const dialog = page.getByRole('dialog', { name: text(info, 'tokens.create') })
  await dialog.getByLabel(text(info, 'tokens.name'), { exact: true }).fill(name)
  await dialog.getByLabel(text(info, 'tokens.scopeAll')).check()
  // The days show the day of the expiry; no expiry is a choice of its own, with a warning (D-113).
  const on = text(info, 'tokens.expiresOn', { date: '#' }).split('#')[0] ?? ''
  const quoted = on.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  await expect(dialog.getByText(new RegExp(`^${quoted}.+`))).toBeVisible()
  await dialog.getByLabel(text(info, 'tokens.never'), { exact: true }).check()
  await expect(dialog.getByText(text(info, 'tokens.neverWarning'))).toBeVisible()
  await dialog.getByRole('button', { name: text(info, 'tokens.createSubmit') }).click()
  await reconfirm(page, info)
  await expect(dialog.getByText(text(info, 'tokens.once'))).toBeVisible()
  const secret = await dialog.locator('pre').textContent()
  expect(secret).toMatch(/^rdt1\./)
  await noOverflow(page)
  await targetsBigEnough(page)
  await dialog.getByRole('button', { name: text(info, 'common.close') }).last().click()
  const row = page.getByRole('row').filter({ hasText: `api:${name}` })
  await expect(row).toBeVisible()
  await expect(row).toContainText(text(info, 'tokens.never'))
  expect(await page.content()).not.toContain(secret!)
  await noOverflow(page)
  await targetsBigEnough(page)
  await row.getByRole('button', { name: text(info, 'tokens.revoke') }).click()
  await expect(page.getByRole('row').filter({ hasText: `api:${name}` })).toHaveCount(0)

  await page.goto('/repo')
  await expect(page.getByRole('heading', { name: text(info, 'repo.title'), level: 1 })).toBeVisible()
  await expect(page.getByText(text(info, 'errors.repo.remote.none'))).toBeVisible()
  await expect(page.getByText(text(info, 'repo.noPending'))).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)

  // With a Git remote, keys taken over from it and two changes of keys in it. The test server
  // has no remote, so its answers get them here, and the actions are answered here as well.
  const now = new Date().toISOString()
  let status: object = {}
  let trust = {
    imported: now as string | undefined,
    pending: [
      { id: 'e2e-old', kind: 'agent_key', agent: 'a.e2e.example.org', old_key_id: 'k-old', new_key_id: 'k-new', commit: '0123456789abcdef', detected: now },
      { id: 'e2e-new', kind: 'agent_key', agent: 'b.e2e.example.org', new_key_id: 'k-b', commit: 'fedcba9876543210', detected: now },
    ],
  }
  await pretend<object>(page, '**/api/repo/status', (st) => (status = { ...st, remote: true, remote_host: 'git.e2e.example.org', remote_head: '0123456789abcdef', last_fetch: now }))
  await pretend<object>(page, '**/api/trust/pending', () => trust)
  await page.route('**/api/repo/fetch', (route) => route.fulfill({ json: status }))
  await page.route('**/api/trust/imported/acknowledge', async (route) => {
    trust = { ...trust, imported: undefined }
    await route.fulfill({ status: 204 })
  })
  await page.route(/\/api\/confirm\/trust\/([^/]+)\/(accept|reject)$/, async (route) => {
    const id = decodeURIComponent(route.request().url().split('/').at(-2) ?? '')
    trust = { ...trust, pending: trust.pending.filter((c) => c.id !== id) }
    await route.fulfill({ status: 204 })
  })
  await page.reload()
  await expect(page.getByText(text(info, 'repo.imported'), { exact: false })).toBeVisible()
  await noOverflow(page)
  await targetsBigEnough(page)
  await page.getByRole('button', { name: text(info, 'repo.fetch') }).click()
  await page.getByRole('button', { name: text(info, 'agent.acknowledge') }).click()
  await expect(page.getByText(text(info, 'repo.imported'), { exact: false })).toHaveCount(0)
  await page.getByRole('button', { name: text(info, 'repo.accept') }).first().click()
  await expect(page.getByRole('button', { name: text(info, 'repo.accept') })).toHaveCount(1)
  await page.getByRole('button', { name: text(info, 'repo.reject') }).click()
  await expect(page.getByText(text(info, 'repo.noPending'))).toBeVisible()
  await page.unrouteAll({ behavior: 'wait' })
  await check()
})
