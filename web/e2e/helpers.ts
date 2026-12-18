import { readFileSync } from 'node:fs'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import IntlMessageFormat from 'intl-messageformat'
import { watchHtml } from './html'

const load = (lang: string): unknown => JSON.parse(readFileSync(new URL(`../src/locales/${lang}.json`, import.meta.url), 'utf8'))
const all = { en: load('en'), de: load('de') }

/** text returns the message of the test's language, formatted as the UI does (ICU). */
export function text(info: TestInfo, key: string, params: Record<string, string | number> = {}): string {
  const lang = info.project.use.locale?.startsWith('de') ? 'de' : 'en'
  let cur: unknown = all[lang]
  for (const part of key.split('.')) {
    cur = (cur as Record<string, unknown>)[part]
  }
  if (typeof cur !== 'string') {
    throw new Error(`no message ${key}`)
  }
  return new IntlMessageFormat(cur, lang, undefined, { ignoreTag: true }).format(params) as string
}

/**
 * watch fails the test on any CSP or Trusted Types violation, on errors in the console and on
 * any request to another server (prompt 5.10): the strict policy must hold for the whole UI,
 * and nothing comes from the internet (D-112), not even what the CSP would allow. It also fails
 * the test on any finding of html-validate in any state the page reaches (watchHtml, prompt 10).
 */
export async function watch(page: Page): Promise<() => Promise<void>> {
  const problems: string[] = []
  page.on('request', (r) => {
    const url = new URL(r.url())
    if (['http:', 'https:', 'ws:', 'wss:'].includes(url.protocol) && url.hostname !== 'localhost') {
      problems.push(`request to another server: ${r.url()}`)
    }
  })
  page.on('console', (m) => {
    if (m.type() === 'error') {
      problems.push(`console: ${m.text()}`)
    }
  })
  page.on('pageerror', (e) => problems.push(`page error: ${e.message}`))
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => {
      console.error(`CSP violation: ${e.violatedDirective} ${e.blockedURI}`)
    })
  })
  const html = await watchHtml(page, test.info())
  return async () => {
    // A refused request answers with an error status, which Chromium also logs.
    const real = problems.filter((p) => !/Failed to load resource: the server responded with a status of (401|403|429)/.test(p))
    expect(real, real.join('\n')).toEqual([])
    const found = await html()
    expect(found, found.join('\n')).toEqual([])
  }
}

/** noOverflow checks that the page does not scroll sideways. */
export async function noOverflow(page: Page): Promise<void> {
  const [scroll, width] = await page.evaluate(() => [document.documentElement.scrollWidth, window.innerWidth])
  expect(scroll, 'page scrolls sideways').toBeLessThanOrEqual(width)
}

/**
 * targetsBigEnough checks every visible control: at least 44 × 44 px with touch, at least
 * 24 × 24 px with a mouse (D-106, WCAG 2.5.8).
 */
export async function targetsBigEnough(page: Page): Promise<void> {
  const small = await page.evaluate(() => {
    const min = matchMedia('(pointer: coarse)').matches ? 43.5 : 23.5
    const out: string[] = []
    for (const el of document.querySelectorAll<HTMLElement>('button, select, input, .nav-item, .brand')) {
      const r = el.getBoundingClientRect()
      const style = getComputedStyle(el)
      if (r.width === 0 || style.visibility === 'hidden' || el.closest('dialog:not([open])')) {
        continue
      }
      if (r.width < min || r.height < min) {
        out.push(`${el.tagName.toLowerCase()}.${el.className} ${Math.round(r.width)}×${Math.round(r.height)}`)
      }
    }
    return out
  })
  expect(small, small.join('\n')).toEqual([])
}

/**
 * prefs opens the panel for time zone and language in the top bar (D-108). The panel is found
 * by the id the button names: its own name changes with the language.
 */
async function prefs(page: Page, info: TestInfo) {
  const button = page.getByRole('button', { name: text(info, 'header.prefs') })
  if ((await button.getAttribute('aria-expanded')) !== 'true') {
    await button.click()
  }
  return page.locator(`[id="${await button.getAttribute('aria-controls')}"]`)
}

/** chooseZone shows the times in another zone (prompt 8.1) and closes the panel. */
export async function chooseZone(page: Page, info: TestInfo, mode: 'browser' | 'server' | 'host'): Promise<void> {
  const panel = await prefs(page, info)
  await panel.getByRole('radio', { name: text(info, `timezone.${mode}`), exact: true }).check()
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
}

/** chooseLanguage switches the language of the UI and closes the panel. */
export async function chooseLanguage(page: Page, info: TestInfo, lang: string): Promise<void> {
  const panel = await prefs(page, info)
  await panel.locator(`input[type="radio"][value="${lang}"]`).check()
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
}

/** navTo follows the main navigation to an area; on phones some are under "More" (D-108). */
export async function navTo(page: Page, info: TestInfo, area: string): Promise<void> {
  const nav = page.getByRole('navigation', { name: text(info, 'nav.label') })
  const link = nav.getByRole('link', { name: text(info, `nav.${area}`) })
  if (!(await link.isVisible())) {
    await nav.getByRole('button', { name: text(info, 'nav.more') }).click()
  }
  await link.click()
}
