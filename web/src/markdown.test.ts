import { describe, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import TaskMarkdown from './components/TaskMarkdown'
import { i18n } from './i18n'
import { boxCount, boxLines, parse, safeHref } from './markdown'

// The text of a task (6.26, D-160): known attacks never arrive as elements.

function mount(source: string, interactive = false, onToggle?: (...a: unknown[]) => void) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(TaskMarkdown, { source, interactive, onToggle }) })
  app.use(i18n)
  app.mount(el)
  return { el, unmount: () => app.unmount() }
}

describe('markdown of a task', () => {
  it('shows HTML, scripts, attributes and images as text only', async () => {
    const attacks = [
      '<script>alert(1)</script>',
      '<img src=x onerror=alert(1)>',
      '<a href="javascript:alert(1)">x</a>',
      '[klick](javascript:alert(1))',
      '[klick](JaVaScRiPt:alert(1))',
      '[data](data:text/html;base64,PHNjcmlwdD4=)',
      '![bild](https://example.org/x.png)',
      '<iframe src="https://example.org"></iframe>',
      '<div onclick="alert(1)">x</div>',
      '<svg><script>alert(1)</script></svg>',
      '[a](https://example.org "x\" onmouseover=\"alert(1)")',
    ].join('\n\n')
    const m = mount(attacks)
    await nextTick()
    const root = m.el
    expect(root.querySelector('script, img, iframe, svg, .task-md div, [onclick], [onerror], [onmouseover]')).toBeNull()
    for (const a of root.querySelectorAll('a')) {
      expect(a.getAttribute('href')).toMatch(/^https:\/\/example\.org/)
      expect(a.getAttribute('rel')).toBe('noopener noreferrer')
      expect(a.getAttribute('target')).toBe('_blank')
    }
    expect(root.textContent).toContain('<script>alert(1)</script>')
    expect(root.textContent).toContain('klick')
    expect(root.textContent).toContain('bild')
    m.unmount()
  })

  it('allows http, https and mailto links only', () => {
    expect(safeHref('https://example.org/a?b=1')).toBe('https://example.org/a?b=1')
    expect(safeHref('mailto:admin@example.org')).toBe('mailto:admin@example.org')
    for (const bad of ['javascript:alert(1)', ' javascript:x', 'data:text/html,x', 'vbscript:x', '/relative', '//example.org', 'file:///etc/passwd']) {
      expect(safeHref(bad)).toBeUndefined()
    }
  })

  it('builds headings, lists, tables, code and quotes', async () => {
    const m = mount('# Titel\n\n**fett** _schräg_ ~~weg~~ `code`\n\n1. eins\n2. zwei\n\n> Zitat\n\n```\n<b>x</b>\n```\n\n| a | b |\n|:-|-:|\n| 1 | 2 |')
    await nextTick()
    const r = m.el
    expect(r.querySelector('h3.md-h1')?.textContent).toBe('Titel')
    expect(r.querySelector('strong')?.textContent).toBe('fett')
    expect(r.querySelector('em')?.textContent).toBe('schräg')
    expect(r.querySelector('del')?.textContent).toBe('weg')
    expect(r.querySelectorAll('ol li')).toHaveLength(2)
    expect(r.querySelector('blockquote')?.textContent).toContain('Zitat')
    expect(r.querySelector('pre code')?.textContent).toBe('<b>x</b>')
    expect(r.querySelector('pre b')).toBeNull()
    expect(r.querySelector('td.md-right')?.textContent).toBe('2')
    m.unmount()
  })

  it('finds the line of every check box, also nested and quoted', () => {
    const src = 'Text\n\n- [ ] eins\n  - [x] zwei\n\n> - [ ] drei\n\n```\n- [ ] kein\n```\n'
    expect(boxLines(src)).toEqual([2, 3, 5])
    expect(parse(src).lines).toEqual([2, 3, 5])
    expect(boxCount(src)).toEqual({ done: 1, total: 3 })
    // A box marked only in an indented code block: the lines are not trusted, the boxes stay off.
    expect(parse('Absatz\n\n    - [ ] im Code\n\n- [ ] eins').lines).toBeNull()
  })

  it('sends the line, the shown state and the new state of a box', async () => {
    const calls: unknown[][] = []
    const m = mount('- [ ] eins\n- [x] **zwei**\n  - [ ] drei', true, (...a) => calls.push(a))
    await nextTick()
    const boxes = m.el.querySelectorAll<HTMLInputElement>('input[type=checkbox]')
    expect(boxes).toHaveLength(3)
    // Every box is named after its own step, without the steps inside it.
    expect([...boxes].map((b) => b.getAttribute('aria-label'))).toEqual(['Check the step: eins', 'Uncheck the step: zwei', 'Check the step: drei'])
    boxes[1]!.click()
    expect(calls).toEqual([[1, true, false]])
    // The box keeps its state until the server has the change.
    expect(boxes[1]!.checked).toBe(true)
    m.unmount()
  })
})
