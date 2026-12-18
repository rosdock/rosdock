import { expect, test } from '@playwright/test'
import { watchHtml } from './html'

// The check of watch() itself (prompt 10): a state that lasts only a moment, here an empty
// heading that comes and goes after the page loaded, must be found. The page at the end no
// longer has it, so only the check of each state can find it.
test('the HTML check finds a state that came and went', async ({ page }, info) => {
  // The finding is made on purpose: it stays out of the report, which would fail the CI.
  const report = process.env.E2E_HTML_REPORT
  delete process.env.E2E_HTML_REPORT
  try {
    const html = await watchHtml(page, info)
    await page.goto('/login')
    await expect(page.locator('.login-form')).toBeVisible()
    await page.evaluate(() => {
      const h = document.createElement('h2')
      h.id = 'e2e-empty-heading'
      document.querySelector('main')?.append(h)
    })
    // The check waits for 150 ms without a change; much more here for the slow runner.
    await page.waitForTimeout(2000)
    await page.evaluate(() => document.getElementById('e2e-empty-heading')?.remove())
    expect((await html()).join('\n')).toContain('empty-heading')
  } finally {
    if (report !== undefined) {
      process.env.E2E_HTML_REPORT = report
    }
  }
})
