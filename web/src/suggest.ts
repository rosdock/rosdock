// What a field with suggestions shows while typing (D-167): the suggestions that hold the
// typed text anywhere, whatever the case, those that start with it first; all of them while
// the field is empty. "war" finds "Wartung" and "Hardware".

/** The most suggestions a list shows at once. */
export const maxShown = 50

/** suggest returns the suggestions that match typed, the best first. */
export function suggest(list: readonly string[], typed: string): string[] {
  const q = typed.trim().toLowerCase()
  if (!q) {
    return list.slice(0, maxShown)
  }
  const start: string[] = []
  const inside: string[] = []
  for (const s of list) {
    const i = s.toLowerCase().indexOf(q)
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
  const q = typed.trim().toLowerCase()
  const i = q ? s.toLowerCase().indexOf(q) : -1
  if (i < 0) {
    return { before: s, match: '', after: '' }
  }
  return { before: s.slice(0, i), match: s.slice(i, i + q.length), after: s.slice(i + q.length) }
}
