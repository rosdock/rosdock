// Small edits of a Markdown text for the buttons above the text of a task (D-167): bold, a
// list, a step to check off and a link, at the selection of the field.

export type Format = 'bold' | 'list' | 'step' | 'link'

/** The text after an edit, with the part to select: the cursor alone where start equals end. */
export interface Edited {
  text: string
  start: number
  end: number
}

const prefixes: Record<'list' | 'step', string> = { list: '- ', step: '- [ ] ' }

/**
 * format applies f to text with the selection start..end. Bold and link wrap the selection
 * (or leave the cursor where the words go); list and step put their sign before each line of
 * the selection, once.
 */
export function format(f: Format, text: string, start: number, end: number): Edited {
  const a = Math.max(0, Math.min(start, end, text.length))
  const b = Math.min(text.length, Math.max(start, end))
  const sel = text.slice(a, b)
  switch (f) {
    case 'bold': {
      const out = `${text.slice(0, a)}**${sel}**${text.slice(b)}`
      return { text: out, start: a + 2, end: b + 2 }
    }
    case 'link': {
      const url = 'https://'
      const out = `${text.slice(0, a)}[${sel}](${url})${text.slice(b)}`
      // With words selected the address comes next, else the words.
      return sel ? { text: out, start: a + sel.length + 3, end: a + sel.length + 3 + url.length } : { text: out, start: a + 1, end: a + 1 }
    }
    default: {
      const sign = prefixes[f]
      const from = a === 0 ? 0 : text.lastIndexOf('\n', a - 1) + 1
      const lines = text.slice(from, b).split('\n')
      const deltas: number[] = []
      const changed = lines.map((l, i) => {
        let out = l
        if (l.startsWith(sign) || (f === 'step' && /^- \[[xX]\] /.test(l)) || (i > 0 && i === lines.length - 1 && l === '')) {
          out = l
        } else if (f === 'step' && l.startsWith('- ')) {
          out = sign + l.slice(2) // a list item becomes a step
        } else {
          out = sign + l
        }
        deltas.push(out.length - l.length)
        return out
      })
      const added = deltas.reduce((x, y) => x + y, 0)
      return { text: text.slice(0, from) + changed.join('\n') + text.slice(b), start: a + deltas[0]!, end: b + added }
    }
  }
}
