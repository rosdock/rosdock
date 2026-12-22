import { expect, test, type Page, type Request, type TestInfo } from '@playwright/test'
import { answer, navTo, noOverflow, pretend, targetsBigEnough, text, watch } from './helpers'

// Stage A6 in the browser (D-160): a task added at a finding, with steps to check off, a
// weekly repeat and links; edited, done with its next task, opened again, found in the list,
// the search, at the host and on the host list, and deleted; in every size and both languages.
// Every project uses tasks of its own title and deletes them at the end, so that the tests
// that follow start without tasks.

const password = process.env.E2E_PASSWORD ?? ''
const host = 'rosdock.example.org'
const object = 'status.example.org'

async function signIn(page: Page, info: TestInfo, path: string) {
  await page.context().clearCookies()
  await page.goto(path)
  await page.getByLabel(text(info, 'login.password')).fill(password)
  await page.getByRole('button', { name: text(info, 'login.submit') }).click()
  await expect(page.getByRole('navigation', { name: text(info, 'nav.label') })).toBeVisible()
}

async function looksRight(page: Page) {
  await noOverflow(page)
  await targetsBigEnough(page)
}

/** cleanUp deletes the tasks of the test over the API: after a failure, so that the tests
 *  that follow start as before. */
async function cleanUp(page: Page, title: string) {
  await page.unrouteAll({ behavior: 'ignoreErrors' })
  await page.evaluate(async (prefix) => {
    const info = (await (await fetch('/api/auth/session')).json()) as { csrf: string }
    const headers = { 'X-CSRF-Token': info.csrf, Accept: 'application/json', 'Content-Type': 'application/json' }
    const list = (await (await fetch('/api/tasks')).json()) as { tasks: { id: string; title: string; version: string }[] }
    for (const t of list.tasks.filter((x) => x.title.startsWith(prefix))) {
      await fetch(`/api/tasks/${t.id}/delete`, { method: 'POST', headers, body: JSON.stringify({ version: t.version }) })
    }
  }, title)
}

/** The day after today in UTC, the zone of the test server, as YYYY-MM-DD. */
function tomorrow(): string {
  const d = new Date()
  d.setUTCDate(d.getUTCDate() + 1)
  return d.toISOString().slice(0, 10)
}

test('tasks: from a finding, steps, edit, done with the next one, list, search, delete', async ({ page }, info) => {
  const check = await watch(page)
  const title = `E2E ${info.project.name}`
  const step = (key: 'check' | 'uncheck', s: string) => page.getByRole('checkbox', { name: text(info, `tasks.step.${key}`, { step: s }), exact: true })
  await signIn(page, info, '/findings')
  try {
    // At the finding: a new task with the finding as its link and its title.
    const route = page.getByRole('listitem').filter({ hasText: text(info, 'findings.kinds.route', { name: object }) })
    await route.getByRole('link', { name: text(info, 'tasks.create') }).click()
    await expect(page.getByRole('heading', { name: text(info, 'tasks.form.newTitle'), level: 1 })).toBeVisible()
    await expect(page.getByText(text(info, 'tasks.form.fromFinding'))).toBeVisible()
    const titleField = page.getByLabel(text(info, 'tasks.form.title'), { exact: true })
    await expect(titleField).toHaveValue(text(info, 'findings.codes.route.open.title'))
    // The repeat needs a due date.
    const repeat = page.getByLabel(text(info, 'tasks.form.repeat'), { exact: true })
    await expect(repeat).toBeDisabled()
    await titleField.fill(title)
    await page.getByLabel(text(info, 'tasks.form.priority'), { exact: true }).selectOption({ label: text(info, 'tasks.priority.high') })
    await page.getByLabel(text(info, 'tasks.form.due'), { exact: true }).fill(tomorrow())
    await repeat.selectOption({ label: text(info, 'tasks.repeat.weekly') })
    // Tags end with a comma, a space or Enter; the same word twice counts once, one is taken away again.
    const tags = page.getByLabel(text(info, 'tasks.form.tags'), { exact: true })
    await tags.fill('Wartung, e2e wartung extra')
    await tags.press('Enter')
    await page.getByRole('button', { name: text(info, 'tasks.form.removeTag', { tag: 'extra' }) }).click()
    await expect(page.getByRole('button', { name: text(info, 'tasks.form.removeTag', { tag: 'extra' }) })).toHaveCount(0)
    await expect(page.getByRole('button', { name: text(info, 'tasks.form.removeTag', { tag: 'e2e' }) })).toBeVisible()
    // The list below the field finds a tag also inside the word; the arrow keys and Enter take it.
    await tags.fill('DAT')
    await expect(page.getByRole('option', { name: 'Update' })).toBeVisible()
    await looksRight(page)
    await tags.press('ArrowDown')
    await tags.press('Enter')
    await expect(page.getByRole('button', { name: text(info, 'tasks.form.removeTag', { tag: 'Update' }) })).toBeVisible()
    await expect(tags).toHaveValue('')
    await page.getByLabel(text(info, 'tasks.form.body'), { exact: true }).fill('Steps:\n\n- [ ] Backups prüfen\n- [ ] Zertifikat\n\n<script>alert(1)</script>')
    // The preview shows the text as it will look, with its boxes; writing goes on after it.
    await page.getByRole('button', { name: text(info, 'tasks.form.md.preview'), exact: true }).click()
    await expect(step('check', 'Zertifikat')).toBeDisabled()
    await expect(page.getByRole('button', { name: text(info, 'tasks.form.md.bold'), exact: true })).toBeDisabled()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'tasks.form.md.write'), exact: true }).click()
    await expect(page.getByLabel(text(info, 'tasks.form.body'), { exact: true })).toBeFocused()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'tasks.form.save') }).click()

    // The task: the text is markdown, HTML in it only text; a step checked off is a commit.
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible()
    await expect(page.getByText('<script>alert(1)</script>')).toBeVisible()
    await expect(page.getByText(text(info, 'tasks.repeat.weekly'))).toBeVisible()
    await expect(page.getByRole('link', { name: object })).toBeVisible()
    await step('check', 'Backups prüfen').click()
    await expect(step('uncheck', 'Backups prüfen')).toBeChecked()
    await expect(step('check', 'Zertifikat')).not.toBeChecked()
    await looksRight(page)
    const first = page.url()

    // Edit: cancelled once, then a link added by typing and Enter, one with the button, the
    // first of them taken away again.
    await page.getByRole('link', { name: text(info, 'tasks.edit') }).click()
    await expect(page.getByRole('heading', { name: text(info, 'tasks.form.editTitle'), level: 1 })).toBeVisible()
    await page.getByRole('link', { name: text(info, 'tasks.form.cancel') }).click()
    await expect(page).toHaveURL(first)
    await page.getByRole('link', { name: text(info, 'tasks.edit') }).click()
    await expect(page.getByLabel(text(info, 'tasks.form.title'), { exact: true })).toHaveValue(title)
    const kind = page.getByLabel(text(info, 'tasks.form.addKind'), { exact: true })
    const name = page.getByLabel(text(info, 'tasks.form.addName'), { exact: true })
    await kind.selectOption({ label: text(info, 'tasks.kind.container') })
    // Other tests add hosts; the links go to the server's own host.
    await page.getByLabel(text(info, 'tasks.form.addHost'), { exact: true }).selectOption(host)
    await name.fill('e2e-gone')
    await name.press('Enter')
    await kind.selectOption({ label: text(info, 'tasks.kind.stack') })
    await name.fill('wiki')
    await page.getByRole('button', { name: text(info, 'tasks.form.add'), exact: true }).click()
    // The buttons above the text write the Markdown signs at the selection: a new line made
    // bold, a link and a step; as a step it is a list item already.
    const bodyField = page.getByLabel(text(info, 'tasks.form.body'), { exact: true })
    await bodyField.press('Control+End')
    await bodyField.pressSequentially('\nNeu')
    await bodyField.press('Shift+Home')
    for (const key of ['tasks.form.md.bold', 'tasks.form.md.link', 'tasks.form.md.step', 'tasks.form.md.list']) {
      await page.getByRole('button', { name: text(info, key), exact: true }).click()
    }
    await expect(bodyField).toHaveValue(/\n- \[ \] \*\*\[Neu\]\(https:\/\/\)\*\*$/)
    await page.getByRole('button', { name: text(info, 'tasks.form.remove', { name: 'e2e-gone' }) }).click()
    await expect(page.getByRole('button', { name: text(info, 'tasks.form.remove', { name: 'e2e-gone' }) })).toHaveCount(0)
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'tasks.form.save') }).click()
    await expect(page).toHaveURL(first)
    await expect(page.getByRole('link', { name: 'wiki' })).toBeVisible()

    // Done: the next task comes in the same commit; then the first one is opened again.
    await page.getByRole('button', { name: text(info, 'tasks.done'), exact: true }).click()
    await expect(page.getByText(text(info, 'tasks.next.created'))).toBeVisible()
    await expect(page.getByRole('button', { name: text(info, 'tasks.reopen') })).toBeVisible()
    await looksRight(page)
    await page.getByRole('link', { name: text(info, 'tasks.next.open') }).click()
    await expect(page).not.toHaveURL(first)
    const second = page.url()
    const secondID = second.split('/').pop() ?? ''
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible()
    // The next one starts with all steps open.
    await expect(step('check', 'Backups prüfen')).not.toBeChecked()
    await page.goto(first)
    await page.getByRole('button', { name: text(info, 'tasks.reopen') }).click()
    await expect(page.getByRole('button', { name: text(info, 'tasks.done'), exact: true })).toBeVisible()

    // A repeating task done in the editor has no next one: the page offers it. The test
    // server cannot reach that state, so the answers are changed.
    const id = first.split('/').pop() ?? ''
    await pretend<Record<string, unknown>>(page, new RegExp(`/api/tasks/${id}$`), (b) => ({ ...b, status: 'done', repeat: 'weekly', done: { at: new Date().toISOString(), by: 'editor' } }))
    await answer(page, `**/api/tasks/${id}/next`, { next: secondID })
    await page.reload()
    await expect(page.getByText(text(info, 'tasks.next.title'))).toBeVisible()
    await looksRight(page)
    await page.getByRole('button', { name: text(info, 'tasks.next.create') }).click()
    await expect(page.getByText(text(info, 'tasks.next.created'))).toBeVisible()
    await page.unrouteAll({ behavior: 'ignoreErrors' })

    // The list: from the navigation, with filters.
    await navTo(page, info, 'tasks')
    await expect(page.getByRole('heading', { name: text(info, 'tasks.title'), level: 1 })).toBeVisible()
    const lines = page.getByRole('link', { name: title, exact: true })
    await expect(lines).toHaveCount(2)
    await page.getByLabel(text(info, 'tasks.filter.priority'), { exact: true }).selectOption({ label: text(info, 'tasks.priority.low') })
    await expect(page.getByText(text(info, 'tasks.noMatch'))).toBeVisible()
    await page.getByLabel(text(info, 'tasks.filter.priority'), { exact: true }).selectOption({ label: text(info, 'tasks.priority.high') })
    await expect(lines).toHaveCount(2)
    // A tab for each tag (D-173): the tag goes into the address.
    await page.getByRole('navigation', { name: text(info, 'tasks.tabs.label') }).getByRole('link', { name: /^e2e\b/ }).click()
    await expect(page).toHaveURL(/[?&]tag=e2e\b/)
    await expect(lines).toHaveCount(2)
    await looksRight(page)

    // The search finds a task by its title.
    await page.getByRole('button', { name: text(info, 'search.open') }).click()
    await page.getByRole('dialog', { name: text(info, 'search.title') }).getByRole('combobox').fill(title)
    await expect(page.getByRole('option').filter({ hasText: title }).first()).toBeVisible()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible()

    // At the host, at the finding and on the host list.
    await page.goto(`/hosts/${host}`)
    await expect(page.getByRole('link', { name: text(info, 'tasks.count', { count: 2 }) })).toBeVisible()
    await expect(page.getByRole('link', { name: text(info, 'tasks.create') })).toBeVisible()
    await looksRight(page)
    await page.goto('/findings')
    await expect(route.getByRole('link', { name: text(info, 'tasks.openTask') })).toBeVisible()
    // The start page shows the most important open tasks, the host list none (D-173).
    await page.goto('/hosts')
    await expect(page.getByRole('heading', { name: text(info, 'hosts.title'), level: 1 })).toBeVisible()
    await expect(page.getByRole('heading', { name: text(info, 'tasks.box.title') })).toHaveCount(0)
    // The start page reads the tasks once, also to decide whether it stays.
    const reads: string[] = []
    const count = (r: Request) => {
      if (r.method() === 'GET' && new URL(r.url()).pathname === '/api/tasks') {
        reads.push(r.url())
      }
    }
    page.on('request', count)
    await page.goto('/')
    await expect(page.getByRole('heading', { name: text(info, 'tasks.box.title') })).toBeVisible()
    // Both reads used to start as the page opened; by now the page has shown what it loaded.
    await expect(page.getByRole('link', { name: text(info, 'overview.allHosts') })).toBeVisible()
    page.off('request', count)
    expect(reads).toHaveLength(1)
    await looksRight(page)

    // The buttons of a card: one task marked done leaves the open ones, the other opens.
    await navTo(page, info, 'tasks')
    const card = (n: number) => page.getByRole('article', { name: title, exact: true }).nth(n)
    await expect(page.getByRole('article', { name: title, exact: true })).toHaveCount(2)
    await card(0).getByRole('button', { name: text(info, 'tasks.card.done'), exact: true }).click()
    await expect(page.getByRole('article', { name: title, exact: true })).toHaveCount(1)
    await card(0).getByRole('link', { name: text(info, 'tasks.card.open'), exact: true }).click()
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible()

    // Delete: cancelled once, then both tasks.
    for (const url of [first, second]) {
      await page.goto(url)
      await page.getByRole('button', { name: text(info, 'tasks.delete') }).click()
      const dialog = page.getByRole('dialog', { name: text(info, 'tasks.deleteTitle') })
      if (url === first) {
        await looksRight(page)
        await dialog.getByRole('button', { name: text(info, 'tasks.cancel') }).click()
        await expect(dialog).toBeHidden()
        await page.getByRole('button', { name: text(info, 'tasks.delete') }).click()
      }
      await dialog.getByRole('button', { name: text(info, 'tasks.delete') }).click()
      await expect(page).toHaveURL(/\/tasks$/)
    }
    await expect(page.getByRole('link', { name: title, exact: true })).toHaveCount(0)
  } catch (e) {
    await cleanUp(page, title).catch(() => undefined)
    throw e
  }
  await check()
})
