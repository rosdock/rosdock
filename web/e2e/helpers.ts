import { appendFileSync, mkdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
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
 * refused names the one request that the test sends wrong on purpose, or that is refused on
 * purpose (400 or 409, which Chromium logs as an error). Warnings in the console
 * do not fail the test; with MESSAGES_DIR they go into the report of scripts/messages-report.mjs.
 * The check it returns takes gone: requests for what the test deleted, which may still answer
 * 404 for a moment while the server reloads its settings; only messages after check.mark(),
 * called when the test deletes it, are let through so. check.state() checks the HTML of the page
 * as it is now: for a state the test leaves at once, which a fast machine would otherwise skip.
 */
export type Check = ((gone?: RegExp) => Promise<void>) & { mark: () => void; state: () => Promise<void> }

export async function watch(page: Page, refused?: RegExp): Promise<Check> {
  const problems: string[] = []
  page.on('request', (r) => {
    const url = new URL(r.url())
    if (['http:', 'https:', 'ws:', 'wss:'].includes(url.protocol) && url.hostname !== 'localhost') {
      problems.push(`request to another server: ${r.url()}`)
    }
  })
  page.on('console', (m) => {
    if (m.type() === 'warning') {
      message(m.text())
    }
    if (m.type() === 'error' && !(refused?.test(m.location().url) && /a status of (400|409)/.test(m.text()))) {
      problems.push(`console: ${m.text()} (${m.location().url})`)
    }
  })
  page.on('pageerror', (e) => problems.push(`page error: ${e.message}`))
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => {
      console.error(`CSP violation: ${e.violatedDirective} ${e.blockedURI}`)
    })
  })
  const html = await watchHtml(page, test.info())
  let from = Infinity
  const check = async (gone?: RegExp) => {
    // A refused request answers with an error status, which Chromium also logs.
    const real = problems.filter(
      (p, i) =>
        !/Failed to load resource: the server responded with a status of (401|403|429)/.test(p) &&
        !(gone && i >= from && /Failed to load resource: the server responded with a status of 404/.test(p) && gone.test(p)),
    )
    expect(real, real.join('\n')).toEqual([])
    const found = await html()
    expect(found, found.join('\n')).toEqual([])
  }
  return Object.assign(check, {
    mark: () => {
      from = problems.length
    },
    state: html.snap,
  })
}

/** message notes a warning of the browser in <MESSAGES_DIR>/browser.jsonl. */
function message(text: string): void {
  const dir = process.env.MESSAGES_DIR
  if (!dir) {
    return
  }
  const info = test.info()
  mkdirSync(dir, { recursive: true })
  const where = `${info.project.name}: ${info.titlePath.join(' › ')}`
  appendFileSync(join(dir, 'browser.jsonl'), JSON.stringify({ source: 'browser', where, level: 'warn', text }) + '\n')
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

/**
 * navTo follows the main navigation to an area; on phones some are under "More" (D-108). The
 * menu closes when the page changes its route, as right after signing in, so it tries again.
 */
export async function navTo(page: Page, info: TestInfo, area: string): Promise<void> {
  const nav = page.getByRole('navigation', { name: text(info, 'nav.label') })
  const link = nav.getByRole('link', { name: text(info, `nav.${area}`) })
  await expect(async () => {
    if (!(await link.isVisible())) {
      await nav.getByRole('button', { name: text(info, 'nav.more') }).click()
    }
    await link.click({ timeout: 3_000 })
  }).toPass({ timeout: 30_000 })
}

/**
 * at matches a URL by its path and query, exactly, for page.route, pretend and toHaveURL. A host name
 * stays out of regular expressions so: written into one, it is a pattern for any host to the code
 * scanning, with or without its dots escaped.
 */
export function at(path: string): (url: URL) => boolean {
  return (url) => url.pathname + url.search === path
}

/**
 * pretend changes what the real server answers to GET url (a glob, an expression or at()), for a state the test
 * server cannot reach by itself: a Git remote, an update at a registry, a warning about an
 * agent. The answer is still the server's, only changed. Other methods go on to the server.
 */
export async function pretend<T>(page: Page, url: string | RegExp | ((url: URL) => boolean), change: (body: T) => T): Promise<void> {
  await page.route(url, async (route) => {
    if (route.request().method() !== 'GET') {
      await route.fallback()
      return
    }
    try {
      const res = await route.fetch()
      await route.fulfill({ response: res, json: change((await res.json()) as T) })
    } catch (e) {
      // The test ended while the answer was on its way: Playwright closes the page and drops
      // the answer ("Response has been disposed"), and nobody waits for it any more. Any
      // other error, such as an answer that is no JSON, still fails the test. If the page is
      // still open, the request is aborted, so it does not wait for an answer forever.
      if (page.isClosed() || /has been (disposed|closed)/.test(String(e))) {
        if (!page.isClosed()) {
          await route.abort().catch(() => {})
        }
        return
      }
      throw e
    }
  })
}

/**
 * answer answers POST url (a glob) itself, with 204 (or status) or with json: for an action that the test
 * server cannot carry out, or should not, such as asking a registry on the internet.
 */
export async function answer(page: Page, url: string, json?: unknown, status?: number): Promise<void> {
  await page.route(url, async (route) => {
    if (route.request().method() !== 'POST') {
      await route.fallback()
      return
    }
    await route.fulfill(json === undefined ? { status: status ?? 204 } : { json, status })
  })
}

/**
 * pageSize asks the lists at url (a regular expression) for n entries a page, so that the
 * short lists of the test server have more than one page.
 */
export async function pageSize(page: Page, url: RegExp, n: number): Promise<void> {
  await page.route(url, async (route) => {
    const u = new URL(route.request().url())
    u.searchParams.set('limit', String(n))
    await route.continue({ url: u.toString() })
  })
}
