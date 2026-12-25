import { createHash } from 'node:crypto'
import { appendFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import type { Page, TestInfo } from '@playwright/test'
import { HtmlValidate, type Message, type Result } from 'html-validate'

// The HTML the browser renders, checked with html-validate: what the check of the
// templates (npm run check:html) cannot see, such as bound attributes, the content of slots and
// what building blocks make together. The browser writes the DOM back as HTML in a form of its
// own, so rules about the spelling of HTML do not apply here, nor the rule against inline
// styles: Vue sets bound styles through the CSSOM, which the CSP allows (.htmlvalidate.mjs).
const validator = new HtmlValidate({
  extends: ['html-validate:recommended'],
  rules: {
    'attribute-boolean-style': 'off',
    'attribute-empty-style': 'off',
    'no-inline-style': 'off',
    'no-trailing-whitespace': 'off',
    // The hits of the search (combobox pattern), as in SearchDialog.vue, whose comment with the
    // reason the build removes.
    'prefer-native-element': ['error', { exclude: ['listbox'] }],
  },
})

/**
 * checkHtml validates the HTML of the page and adds what it finds to the report named by
 * E2E_HTML_REPORT; without it, it does nothing. The walk over all pages (screens.spec.ts) uses
 * it; the CI fails when the report holds a finding.
 */
export async function checkHtml(page: Page, info: TestInfo, name: string): Promise<void> {
  if (process.env.E2E_HTML_REPORT) {
    const html = await page.content()
    count(createHash('sha256').update(html).digest('hex'))
    report(await validate(html, `${name} (${info.project.name}, ${page.url()})`))
  }
}

/** count notes a checked state, by the hash of its HTML, in html-states.txt next to the report:
 *  the CI shows how many different ones were checked. A list, as each project of the tests runs
 *  in a process of its own. */
function count(key: string): void {
  const file = process.env.E2E_HTML_REPORT
  if (file) {
    mkdirSync(dirname(file), { recursive: true })
    appendFileSync(join(dirname(file), 'html-states.txt'), `${key}\n`)
  }
}

// The states already checked, by their HTML: the tests of a run share one worker (workers: 1),
// and many states come back in other tests.
const checked = new Set<string>()

/**
 * watchHtml checks the HTML of every state the page of a test reaches (prompt 10): each time the
 * page has stopped changing for a moment, so after a dialog opened, a message showed or a form
 * got an error, and once more at the end. A new dialog is checked as soon as some test opens it,
 * without a list of states to keep. The function it returns waits for the last checks and
 * returns the findings, one line each; they also go into the report of E2E_HTML_REPORT.
 * A fast test may leave a state before the page has settled; its snap checks the page as it is
 * now, so that such a state is checked on every machine.
 */
export async function watchHtml(page: Page, info: TestInfo): Promise<(() => Promise<string[]>) & { snap: () => Promise<void> }> {
  const pending: Promise<void>[] = []
  const found: string[] = []
  const take = (html: string, url: string) => {
    const key = createHash('sha256').update(html).digest('hex')
    if (checked.has(key)) {
      return
    }
    checked.add(key)
    count(key)
    pending.push(
      validate(html, `${info.title} (${info.project.name}, ${url})`).then((results) => {
        for (const m of results.flatMap((r) => r.messages)) {
          found.push(`html-validate ${m.ruleId}: ${m.message} · ${m.selector ?? ''} (${url})`)
        }
        report(results)
      }),
    )
  }
  // The page only says that it changed: the HTML comes from Playwright, as in checkHtml.
  const snap = async () => {
    try {
      take(await page.content(), page.url())
    } catch {
      // The page navigates or closes; its next state or the end is checked.
    }
  }
  await page.exposeFunction('__rosdockHtml', () => {
    pending.push(snap())
  })
  await page.addInitScript(() => {
    const w = window as unknown as { __rosdockHtml?: () => void }
    let timer: number | undefined
    new MutationObserver(() => {
      window.clearTimeout(timer)
      timer = window.setTimeout(() => w.__rosdockHtml?.(), 150)
    }).observe(document, { subtree: true, childList: true, attributes: true, characterData: true })
  })
  const findings = async () => {
    if (!page.isClosed()) {
      await snap()
    }
    // Checks can add checks while they run (a late change of the page): wait until none is new.
    for (let done = 0; done < pending.length; ) {
      const upTo = pending.length
      await Promise.all(pending.slice(done, upTo))
      done = upTo
    }
    return found
  }
  return Object.assign(findings, { snap })
}

async function validate(html: string, name: string): Promise<Result[]> {
  return (await validator.validateString(html, name)).results
}

/** report adds results to the report of E2E_HTML_REPORT (the JSON format of html-validate,
 *  which "npm run check:html" writes first). A finding is reported once, on the first page that
 *  shows it. */
function report(found: Result[]): void {
  const file = process.env.E2E_HTML_REPORT
  if (!file || !found.some((r) => r.messages.length)) {
    return
  }
  const results = readReport(file)
  const key = (m: Message) => `${m.ruleId}|${m.selector ?? ''}|${m.message}`
  const seen = new Set(results.flatMap((r) => r.messages.map(key)))
  for (const r of found) {
    // Lines of the HTML the browser wrote back mean nothing to a reader; the selector names the element.
    const messages = r.messages.filter((m) => !seen.has(key(m))).map((m) => ({ ...m, line: 0, column: 0, offset: 0 }))
    if (messages.length) {
      messages.forEach((m) => seen.add(key(m)))
      const errors = messages.filter((m) => m.severity === 2).length
      results.push({ ...r, source: null, messages, errorCount: errors, warningCount: messages.length - errors })
    }
  }
  mkdirSync(dirname(file), { recursive: true })
  writeFileSync(file, JSON.stringify(results, null, 1))
}

/** readReport reads the report so far. An empty or broken file, say from an aborted run,
 *  starts a new report. */
function readReport(file: string): Result[] {
  if (!existsSync(file)) {
    return []
  }
  try {
    const parsed: unknown = JSON.parse(readFileSync(file, 'utf8'))
    return Array.isArray(parsed) ? (parsed as Result[]) : []
  } catch {
    return []
  }
}
