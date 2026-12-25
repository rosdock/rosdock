import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { noOverflow, targetsBigEnough, text, watch } from './helpers'

// B2.2, D-187 in the browser: how long the hosts watch after a deploy and patterns of their own,
// saved by a commit and read back; a fault shows at its field before saving, one of the server
// after it; off and back to the usual time. The key is gone again at the end.

const password = process.env.E2E_PASSWORD ?? ''

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
}

/** cleanUp removes the key over the API: after a failure, so that the tests that follow start as before. */
async function cleanUp(page: Page) {
  await page.evaluate(async () => {
    const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
    const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
    await fetch('/api/settings/watch', { method: 'PUT', headers, body: '{"seconds":null,"warn":[],"error":[]}' })
  })
}

test('watch settings: the time, patterns of their own, off and back', async ({ page }, info) => {
  const check = await watch(page, /\/api\/settings\/watch$/)
  await signIn(page, info, '/settings')
  try {
    await page.getByRole('link', { name: new RegExp(`^${text(info, 'watchSettings.title')}`) }).click()
    await expect(page).toHaveURL(/\/settings\/watch$/)
    await expect(page.getByRole('heading', { name: text(info, 'watchSettings.title'), level: 1 })).toBeVisible()
    const on = page.getByRole('switch', { name: text(info, 'watchSettings.on') })
    const seconds = page.getByLabel(text(info, 'watchSettings.seconds'), { exact: true })
    const warn = page.getByLabel(text(info, 'watchSettings.warn'), { exact: true })
    const error = page.getByLabel(text(info, 'watchSettings.error'), { exact: true })
    const save = page.getByRole('button', { name: text(info, 'watchSettings.save') })
    // Nothing set: on, the usual time, no patterns; nothing to save.
    await expect(on).toBeChecked()
    await expect(seconds).toHaveValue('')
    await expect(seconds).toHaveAttribute('placeholder', '120')
    await expect(save).toBeDisabled()
    await noOverflow(page)
    await targetsBigEnough(page)

    // A time out of range shows at its field, nothing is saved.
    await seconds.fill('2000')
    await save.click()
    await expect(page.getByText(text(info, 'watchSettings.secondsForm', { max: 1800 }))).toBeVisible()
    // A pattern RE2 does not take: the server says so.
    await seconds.fill('300')
    await warn.fill('slow query\n(unclosed')
    await save.click()
    await expect(page.getByRole('alert')).toBeVisible()
    await warn.fill(' slow query \n\n')
    await error.fill('"status":\\s*5\\d\\d')
    await save.click()
    await expect(page.getByText(text(info, 'watchSettings.saved'))).toBeVisible()
    await page.reload()
    await expect(seconds).toHaveValue('300')
    await expect(warn).toHaveValue('slow query')
    await expect(error).toHaveValue('"status":\\s*5\\d\\d')
    await noOverflow(page)
    await targetsBigEnough(page)

    // Off: no time; the patterns stay in sight, saved for later, so no fault in them is hidden.
    await on.click()
    await expect(seconds).toHaveCount(0)
    await expect(page.getByText(text(info, 'watchSettings.keptOff'))).toBeVisible()
    await warn.fill('(unclosed')
    await save.click()
    await expect(page.getByRole('alert')).toBeVisible()
    await warn.fill('slow query')
    await save.click()
    await expect(page.getByText(text(info, 'watchSettings.saved'))).toBeVisible()
    await page.reload()
    await expect(on).not.toBeChecked()
    await expect(warn).toHaveValue('slow query')
    await on.click()
    await seconds.fill('')
    await page.getByLabel(text(info, 'watchSettings.warn'), { exact: true }).fill('')
    await page.getByLabel(text(info, 'watchSettings.error'), { exact: true }).fill('')
    await save.click()
    await expect(page.getByText(text(info, 'watchSettings.saved'))).toBeVisible()
    // Each change is in the log.
    await page.goto('/audit')
    await expect(page.getByText(text(info, 'events.settings.watch.changed', { seconds: 'usual', warn: 0, error: 0 })).first()).toBeVisible()
    await check()
  } finally {
    await cleanUp(page)
  }
})
