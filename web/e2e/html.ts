import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname } from 'node:path'
import type { Page, TestInfo } from '@playwright/test'
import { HtmlValidate, type Message, type Result } from 'html-validate'

// The HTML the browser renders, checked with html-validate (issue #65): what the check of the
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
 * E2E_HTML_REPORT (the JSON format of html-validate, which "npm run check:html" writes first);
 * without it, it does nothing. A finding is reported once, on the first page that shows it.
 * It never fails the test: the findings are warnings for now (issue #65) and end up in the
 * comment "CI-Befunde" of the pull request.
 */
export async function checkHtml(page: Page, info: TestInfo, name: string): Promise<void> {
  const file = process.env.E2E_HTML_REPORT
  if (!file) {
    return
  }
  const report = await validator.validateString(await page.content(), `${name} (${info.project.name}, ${page.url()})`)
  const results = readReport(file)
  const key = (m: Message) => `${m.ruleId}|${m.selector ?? ''}|${m.message}`
  const seen = new Set(results.flatMap((r) => r.messages.map(key)))
  for (const r of report.results) {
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
 *  starts a new report: the check never fails a test. */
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
