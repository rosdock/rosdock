// The text of a task in Markdown (6.26, D-160): marked only cuts it into blocks, and the page
// builds Vue elements from them, never an HTML string and never v-html (5.10). HTML in the
// text stays text, links go only to http, https and mailto, images are left out: they would
// ask a foreign server when the page is shown.
import { Lexer, type Token, type Tokens } from 'marked'

/** One node of the tree the page shows. */
export type MdNode =
  | { t: 'text'; text: string }
  | { t: 'el'; tag: MdTag; children: MdNode[]; start?: number; align?: 'left' | 'right' | 'center'; level?: number }
  | { t: 'link'; href: string; children: MdNode[] }
  | { t: 'box'; checked: boolean; index: number }

export type MdTag =
  | 'p'
  | 'h3'
  | 'strong'
  | 'em'
  | 'del'
  | 'code'
  | 'pre'
  | 'blockquote'
  | 'ul'
  | 'ol'
  | 'li'
  | 'table'
  | 'thead'
  | 'tbody'
  | 'tr'
  | 'th'
  | 'td'
  | 'hr'
  | 'br'

export interface Markdown {
  nodes: MdNode[]
  /** The line in the text of each check box, in order; null if they cannot be told apart. */
  lines: number[] | null
}

const allowed = /^(https?:|mailto:)/i

/** safeHref returns the link if it goes to http, https or mailto, else undefined. */
export function safeHref(href: string): string | undefined {
  const h = href.trim()
  if (!allowed.test(h)) {
    return undefined
  }
  try {
    const u = new URL(h)
    return ['http:', 'https:', 'mailto:'].includes(u.protocol) ? u.href : undefined
  } catch {
    return undefined
  }
}

const text = (s: string): MdNode => ({ t: 'text', text: s })
const el = (tag: MdTag, children: MdNode[] = [], extra: Partial<Extract<MdNode, { t: 'el' }>> = {}): MdNode => ({ t: 'el', tag, children, ...extra })

/** parse reads the text of a task. */
export function parse(src: string): Markdown {
  const boxes = { n: 0 }
  const tokens = new Lexer({ gfm: true, breaks: false }).lex(src)
  const nodes = blocks(tokens, boxes)
  const lines = taskLines(tokens, src)
  return { nodes, lines: lines?.length === boxes.n ? lines : null }
}

function blocks(tokens: Token[], boxes: { n: number }): MdNode[] {
  return tokens.flatMap((tok) => block(tok, boxes))
}

function block(tok: Token, boxes: { n: number }): MdNode[] {
  switch (tok.type) {
    case 'space':
    case 'def':
      return []
    case 'heading': {
      const h = tok as Tokens.Heading
      return [el('h3', inline(h.tokens), { level: h.depth })]
    }
    case 'paragraph':
      return [el('p', inline((tok as Tokens.Paragraph).tokens))]
    case 'text': {
      const tt = tok as Tokens.Text
      return tt.tokens ? inline(tt.tokens) : [text(tt.text)]
    }
    case 'code':
      return [el('pre', [el('code', [text((tok as Tokens.Code).text)])])]
    case 'blockquote':
      return [el('blockquote', blocks((tok as Tokens.Blockquote).tokens, boxes))]
    case 'hr':
      return [el('hr')]
    case 'list': {
      const l = tok as Tokens.List
      const items = l.items.map((it) => {
        const children: MdNode[] = []
        if (it.task) {
          children.push({ t: 'box', checked: !!it.checked, index: boxes.n++ })
        }
        children.push(...blocks(it.tokens.filter((x) => x.type !== 'checkbox'), boxes))
        return el('li', children)
      })
      const start = typeof l.start === 'number' && l.start !== 1 ? l.start : undefined
      return [el(l.ordered ? 'ol' : 'ul', items, start ? { start } : {})]
    }
    case 'table': {
      const tb = tok as Tokens.Table
      const align = (i: number) => tb.align[i] ?? undefined
      const head = el('thead', [el('tr', tb.header.map((c, i) => el('th', inline(c.tokens), cellAlign(align(i)))))])
      const body = el(
        'tbody',
        tb.rows.map((r) => el('tr', r.map((c, i) => el('td', inline(c.tokens), cellAlign(align(i)))))),
      )
      return [el('table', [head, body])]
    }
    case 'html':
      return [el('p', [text((tok as Tokens.HTML).text.trimEnd())])]
  }
  // Anything unknown stays its text.
  return 'raw' in tok && typeof tok.raw === 'string' ? [el('p', [text(tok.raw)])] : []
}

function cellAlign(a: 'left' | 'right' | 'center' | null | undefined): Partial<Extract<MdNode, { t: 'el' }>> {
  return a ? { align: a } : {}
}

function inline(tokens: Token[] | undefined): MdNode[] {
  return (tokens ?? []).flatMap((tok): MdNode[] => {
    switch (tok.type) {
      case 'text': {
        const tt = tok as Tokens.Text
        return tt.tokens ? inline(tt.tokens) : [text(tt.text)]
      }
      case 'escape':
        return [text((tok as Tokens.Escape).text)]
      case 'strong':
        return [el('strong', inline((tok as Tokens.Strong).tokens))]
      case 'em':
        return [el('em', inline((tok as Tokens.Em).tokens))]
      case 'del':
        return [el('del', inline((tok as Tokens.Del).tokens))]
      case 'codespan':
        return [el('code', [text((tok as Tokens.Codespan).text)])]
      case 'br':
        return [el('br')]
      case 'link': {
        const l = tok as Tokens.Link
        const href = safeHref(l.href)
        const children = inline(l.tokens)
        return href ? [{ t: 'link', href, children }] : children
      }
      case 'image':
        // No pictures: only their text.
        return (tok as Tokens.Image).text ? [text((tok as Tokens.Image).text)] : []
      case 'html':
        return [text((tok as Tokens.Tag).text)]
    }
    return 'raw' in tok && typeof tok.raw === 'string' ? [text(tok.raw)] : []
  })
}

// The same rule as the server's: a list item that starts with a check box.
const boxLine = /^((?:[ \t]*>)*[ \t]*(?:[-*+]|[0-9]{1,9}[.)])[ \t]+\[)([ xX])(\][ \t])/

/**
 * taskLines finds the line of every check box from marked's own tokens, so that the line the
 * server changes is the box the page shows: the raw text of the tokens covers the text, and a
 * list item or a quote keeps the lines of its own text. Every line found must also hold a box
 * in the same state by the server's rule; any doubt gives null, and the boxes cannot be clicked.
 * A quote with a line without ">" (a lazy line) does not keep the lines of its text, so a box
 * in it gives null too.
 */
function taskLines(tokens: Token[], src: string): number[] | null {
  const rows = src.replace(/\r\n|\r/g, '\n').split('\n')
  const found: { line: number; checked: boolean }[] = []
  let unsure = false
  const breaks = (s: string) => s.split('\n').length - 1
  const walk = (toks: Token[], start: number, lazy: boolean) => {
    let line = start
    for (const tok of toks) {
      if (tok.type === 'list') {
        let at = line
        for (const it of (tok as Tokens.List).items) {
          if (it.task) {
            found.push({ line: at, checked: !!it.checked })
            unsure ||= lazy
          }
          walk(it.tokens, at, lazy)
          at += breaks(it.raw)
        }
      } else if (tok.type === 'blockquote') {
        const quote = tok.raw.split('\n').some((l) => l.trim() !== '' && !/^[ \t]*>/.test(l))
        walk((tok as Tokens.Blockquote).tokens, line, lazy || quote)
      }
      line += breaks(tok.raw)
    }
  }
  walk(tokens, 0, false)
  if (unsure) {
    return null
  }
  for (const b of found) {
    const m = boxLine.exec(rows[b.line] ?? '')
    if (!m || (m[2] !== ' ') !== b.checked) {
      return null
    }
  }
  return found.map((b) => b.line)
}
