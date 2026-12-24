// Live updates from the server (architecture 7.5): one stream per tab, only the topics of
// the visible page, paused while the tab is hidden (prompt 9).
import { reactive } from 'vue'

type Handler = (data: unknown) => void

const handlers = new Map<string, Set<Handler>>()

export const live = reactive({
  /** Errors of the last 24 hours, for the navigation (6.14). */
  errors: 0,
  /** Agents that are not reachable and not muted (6.23). */
  unreachable: 0,
  /** Trust changes from the Git remote that wait for a person (architecture 6.3). */
  pending: 0,
  /** Findings with level error that are not hidden (D-122). */
  findings: 0,
  /** Containers with a new image under their tag or a pulled one (D-129). */
  updates: 0,
  /** Version of the server, from the first event of every stream. */
  version: '',
  /** The server reports another version than the one this page was loaded from. */
  updated: false,
  connected: false,
})

let source: EventSource | null = null
let topics: string[] = []
let wanted = false
let retry: ReturnType<typeof setTimeout> | undefined
let onClosed: () => Promise<boolean> = () => Promise.resolve(true)

/** on registers a handler for an event; it returns the function that removes it. */
export function on(event: string, fn: Handler): () => void {
  let set = handlers.get(event)
  if (!set) {
    set = new Set()
    handlers.set(event, set)
  }
  set.add(fn)
  return () => set.delete(fn)
}

function emit(event: string, raw: string): void {
  let data: unknown
  try {
    data = JSON.parse(raw)
  } catch {
    return
  }
  if (event === 'version' && typeof data === 'object' && data !== null && 'version' in data) {
    const v = String(data.version)
    if (live.version !== '' && v !== live.version) {
      live.updated = true
    }
    live.version = v
  }
  if (event === 'nav' && typeof data === 'object' && data !== null && 'errors' in data) {
    const n = data as { errors?: unknown; unreachable?: unknown; pending?: unknown; findings?: unknown; updates?: unknown }
    live.errors = Number(n.errors) || 0
    live.unreachable = Number(n.unreachable) || 0
    live.pending = Number(n.pending) || 0
    live.findings = Number(n.findings) || 0
    live.updates = Number(n.updates) || 0
  }
  handlers.get(event)?.forEach((fn) => fn(data))
}

function close(): void {
  clearTimeout(retry)
  source?.close()
  source = null
  live.connected = false
}

function open(): void {
  close()
  if (!wanted || document.hidden) {
    return
  }
  const es = new EventSource(`/api/events?topics=${encodeURIComponent(['nav', ...topics].join(','))}`)
  source = es
  for (const name of ['version', 'nav', 'audit', 'agent', 'repo', 'host', 'fresh', 'findings', 'updates', 'job']) {
    es.addEventListener(name, (ev) => emit(name, (ev as MessageEvent<string>).data))
  }
  es.onopen = () => {
    live.connected = true
  }
  es.onerror = () => {
    live.connected = false
    if (es.readyState !== EventSource.CLOSED) {
      return // the browser reconnects by itself
    }
    // A refused stream (session ended, too many tabs) is not retried by the browser.
    void onClosed().then((again) => {
      if (again && source === es) {
        retry = setTimeout(open, 5000)
      }
    })
  }
}

/**
 * connect opens the stream with the topics of the page. closed is asked when the server
 * refused the stream; it returns whether to try again.
 */
export function connect(pageTopics: string[], closed: () => Promise<boolean>): void {
  onClosed = closed
  const same = wanted && pageTopics.join(',') === topics.join(',') && source !== null
  wanted = true
  topics = pageTopics
  if (!same) {
    open()
  }
}

export function disconnect(): void {
  wanted = false
  close()
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    close()
  } else if (wanted) {
    open()
  }
})
