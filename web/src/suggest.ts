// What a field with suggestions shows while typing (D-167): the suggestions that hold the
// typed text anywhere, whatever the case, those that start with it first; all of them while
// the field is empty. "war" finds "Wartung" and "Hardware".

/** The most suggestions a list shows at once. */
export const maxShown = 50

/**
 * fold is s in lower case, as long as s: a character whose lower case is longer or shorter (such
 * as İ) stays as it is, so that a place found in fold(s) is the same place in s.
 */
export function fold(s: string): string {
  return Array.from(s, (c) => {
    const l = c.toLowerCase()
    return l.length === c.length ? l : c
  }).join('')
}

/** suggest returns the suggestions that match typed, the best first, each once. */
export function suggest(list: readonly string[], typed: string): string[] {
  const q = fold(typed.trim())
  const unique = [...new Set(list)]
  if (!q) {
    return unique.slice(0, maxShown)
  }
  const start: string[] = []
  const inside: string[] = []
  for (const s of unique) {
    const i = fold(s).indexOf(q)
    if (i === 0) {
      start.push(s)
    } else if (i > 0) {
      inside.push(s)
    }
  }
  return [...start, ...inside].slice(0, maxShown)
}

/** parts cuts s around the first place that holds typed, so that it can be marked. */
export function parts(s: string, typed: string): { before: string; match: string; after: string } {
  const q = fold(typed.trim())
  const i = q ? fold(s).indexOf(q) : -1
  if (i < 0) {
    return { before: s, match: '', after: '' }
  }
  return { before: s.slice(0, i), match: s.slice(i, i + q.length), after: s.slice(i + q.length) }
}
