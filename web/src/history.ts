// The history of a container (D-78): when it ran, when it was unhealthy (D-174), when it was
// stopped, and when nothing is known because rosdock had no connection to its host, as
// segments of a time bar over the kept window.
import { get } from './api'

export interface HistoryEntry {
  kind: 'start' | 'stop' | 'gone' | 'unhealthy' | 'healthy'
  time: string
  exit_code?: number
  container_id: string
}

export interface History {
  from: string
  to: string
  entries: HistoryEntry[]
  unknown: { from: string; to?: string }[]
  /** More entries than one answer holds: from is the oldest entry given. */
  truncated?: boolean
}

export const getHistory = (host: string, container: string) =>
  get<History>(`/api/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(container)}/history`)

export type SegmentKind = 'running' | 'unhealthy' | 'stopped' | 'unknown'

export interface Segment {
  kind: SegmentKind
  from: number // milliseconds since 1970
  to: number
}

/**
 * segments cuts the window of h into running, unhealthy, stopped and unknown. Before the
 * first entry the container was in the state that entry ends: running before a stop or a
 * change to unhealthy, unhealthy before healthy again, stopped before a start; without
 * entries it was all the time as it is now (running says the current state). A start
 * begins healthy, a stop ends the health. The times the host was not reachable are unknown,
 * whatever the entries say.
 */
/** next is the state after an entry; a change of health counts only while it runs. */
function next(state: SegmentKind, kind: HistoryEntry['kind']): SegmentKind {
  switch (kind) {
    case 'start':
      return 'running'
    case 'unhealthy':
      return state === 'stopped' ? state : 'unhealthy'
    case 'healthy':
      return state === 'stopped' ? state : 'running'
    default:
      return 'stopped'
  }
}

export function segments(h: History, running: boolean): Segment[] {
  const from = Date.parse(h.from)
  const to = Date.parse(h.to)
  if (!(to > from)) {
    return []
  }
  const entries = h.entries
    .map((e) => ({ kind: e.kind, at: Date.parse(e.time) }))
    .filter((e) => e.at >= from && e.at <= to)
    .sort((a, b) => a.at - b.at)
  let state: SegmentKind
  const first = entries[0]
  if (!first) {
    state = running ? 'running' : 'stopped'
  } else if (first.kind === 'stop' || first.kind === 'unhealthy') {
    state = 'running'
  } else if (first.kind === 'healthy') {
    state = 'unhealthy'
  } else if (first.kind === 'start') {
    state = 'stopped'
  } else {
    state = 'unknown'
  }
  const base: Segment[] = []
  let at = from
  for (const e of entries) {
    if (e.at > at) {
      base.push({ kind: state, from: at, to: e.at })
    }
    at = Math.max(at, e.at)
    state = next(state, e.kind)
  }
  base.push({ kind: state, from: at, to })

  // Cut out the gaps.
  const gaps = h.unknown
    .map((g) => ({ from: Math.max(from, Date.parse(g.from)), to: Math.min(to, g.to ? Date.parse(g.to) : to) }))
    .filter((g) => g.to > g.from)
    .sort((a, b) => a.from - b.from)
  let out = base
  for (const g of gaps) {
    const next: Segment[] = []
    for (const s of out) {
      if (s.kind === 'unknown' || s.to <= g.from || s.from >= g.to) {
        next.push(s)
        continue
      }
      if (s.from < g.from) next.push({ kind: s.kind, from: s.from, to: g.from })
      next.push({ kind: 'unknown', from: Math.max(s.from, g.from), to: Math.min(s.to, g.to) })
      if (s.to > g.to) next.push({ kind: s.kind, from: g.to, to: s.to })
    }
    out = next
  }
  // Join neighbours of the same kind.
  const joined: Segment[] = []
  for (const s of out) {
    const last = joined[joined.length - 1]
    if (last && last.kind === s.kind && last.to === s.from) {
      last.to = s.to
    } else {
      joined.push({ ...s })
    }
  }
  return joined
}
