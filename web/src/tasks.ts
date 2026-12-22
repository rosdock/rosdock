// Tasks (6.26, D-105, D-160): one file per task in the repository, read and written by the
// server. The list has no texts; a task has its text on its own page.
import type { RouteLocationRaw } from 'vue-router'
import { get, post, put } from './api'

export type Priority = 'low' | 'normal' | 'high'
export type Repeat = '' | 'weekly' | 'monthly' | 'yearly'

export interface FindingRef {
  host?: string
  code: string
  kind: string
  object: string
}

/** A link to an object: a site, a machine, a finding, or a host alone or with one object of it. */
export interface Link {
  site?: string
  machine?: string
  host?: string
  stack?: string
  container?: string
  network?: string
  volume?: string
  finding?: FindingRef
}

export interface Stamp {
  at: string
  by: string
}

export interface Fields {
  title: string
  priority: Priority
  tags: string[]
  due?: string
  repeat?: Repeat
  links: Link[]
}

export interface Task extends Fields {
  id: string
  status: 'open' | 'done'
  created: Stamp
  done?: Stamp
  body: string
  version: string
  /** The links whose object is no longer there, by index. */
  gone: number[]
  /** The check boxes of the text, in the list only, where the text is left out (D-167). */
  steps?: { done: number; total: number }
}

export interface Problem {
  path: string
  message: string
}

export interface TasksPage {
  tasks: Task[]
  problems: Problem[]
  /** The day in the server's time zone, YYYY-MM-DD. */
  today: string
  max: number
}

export const MAX_TITLE = 200
export const MAX_BODY = 10 * 1024
export const MAX_TAGS = 8
export const MAX_LINKS = 20
export const SUGGESTED_TAGS = ['Wartung', 'Bug', 'Update', 'Idee']

const enc = encodeURIComponent

export const listTasks = () => get<TasksPage>('/api/tasks')
export const getTask = (id: string) => get<Task>(`/api/tasks/${enc(id)}`)
export const createTask = (f: Fields, body: string, from?: 'finding') => post<{ id: string }>('/api/tasks', { ...f, body, from })
export const updateTask = (t: Task, f: Fields, body: string) => put<void>(`/api/tasks/${enc(t.id)}`, { ...f, body, version: t.version })
export const setDone = (t: Pick<Task, 'id' | 'version'>, done: boolean) =>
  post<{ next: string }>(`/api/tasks/${enc(t.id)}/done`, { version: t.version, done })
export const addNext = (t: Task) => post<{ next: string }>(`/api/tasks/${enc(t.id)}/next`, { version: t.version })
export const checkBox = (t: Task, line: number, want: boolean, checked: boolean) =>
  post<void>(`/api/tasks/${enc(t.id)}/check`, { version: t.version, line, want, checked })
export const deleteTask = (t: Task) => post<void>(`/api/tasks/${enc(t.id)}/delete`, { version: t.version })

/** Due state of a task: overdue after its day, due on it, else none. */
export type DueState = 'overdue' | 'today' | 'later' | 'none'

export function dueState(t: Pick<Task, 'due' | 'status'>, today: string): DueState {
  if (!t.due || t.status === 'done') {
    return 'none'
  }
  if (t.due < today) {
    return 'overdue'
  }
  return t.due === today ? 'today' : 'later'
}

const rank: Record<Priority, number> = { high: 0, normal: 1, low: 2 }

export type Sort = 'priority' | 'due' | 'created'

/** sortTasks sorts by priority, due date or newest first; open before done, overdue first. */
export function sortTasks(list: Task[], sort: Sort, today: string): Task[] {
  const due = (t: Task) => t.due ?? '9999-12-31'
  const overdue = (t: Task) => (dueState(t, today) === 'overdue' ? 0 : 1)
  return [...list].sort((a, b) => {
    const open = (a.status === 'done' ? 1 : 0) - (b.status === 'done' ? 1 : 0)
    if (open !== 0) {
      return open
    }
    switch (sort) {
      case 'due':
        return due(a).localeCompare(due(b)) || rank[a.priority] - rank[b.priority]
      case 'created':
        return b.created.at.localeCompare(a.created.at)
      default:
        return overdue(a) - overdue(b) || rank[a.priority] - rank[b.priority] || due(a).localeCompare(due(b))
    }
  })
}

/** openBox returns at most five open tasks for the start page: overdue first, then by priority and due date. */
export function openBox(list: Task[], today: string): Task[] {
  return sortTasks(
    list.filter((t) => t.status === 'open'),
    'priority',
    today,
  ).slice(0, 5)
}

export interface Filter {
  status: 'open' | 'done' | 'all'
  priority: '' | Priority
  tag: string
  site: string
  host: string
  due: '' | 'overdue' | 'week' | 'none'
}

/** hostsOf returns the hosts a task is linked to, also through a finding. */
export function hostsOf(t: Pick<Task, 'links'>): string[] {
  const out = new Set<string>()
  for (const l of t.links) {
    const h = l.host ?? l.finding?.host
    if (h) {
      out.add(h)
    }
  }
  return [...out]
}

/** filterTasks keeps the tasks that match f; siteOf gives the site of a host. */
export function filterTasks(list: Task[], f: Filter, today: string, siteOf: (host: string) => string | undefined): Task[] {
  const week = addDays(today, 7)
  return list.filter((t) => {
    if (f.status !== 'all' && t.status !== f.status) {
      return false
    }
    if (f.priority && t.priority !== f.priority) {
      return false
    }
    if (f.tag && !t.tags.some((x) => x.toLowerCase() === f.tag.toLowerCase())) {
      return false
    }
    const hosts = hostsOf(t)
    if (f.host && !hosts.includes(f.host)) {
      return false
    }
    if (f.site && !t.links.some((l) => l.site === f.site) && !hosts.some((h) => siteOf(h) === f.site)) {
      return false
    }
    switch (f.due) {
      case 'overdue':
        return dueState(t, today) === 'overdue'
      case 'week':
        return !!t.due && t.status === 'open' && t.due <= week
      case 'none':
        return !t.due
    }
    return true
  })
}

/** addDays adds n days to a day YYYY-MM-DD. */
export function addDays(day: string, n: number): string {
  const d = new Date(`${day}T00:00:00Z`)
  d.setUTCDate(d.getUTCDate() + n)
  return d.toISOString().slice(0, 10)
}

/** Where a link leads in the UI; undefined for a link without a page. */
export function linkTarget(l: Link): RouteLocationRaw | undefined {
  if (l.site) {
    return `/sites/${enc(l.site)}`
  }
  if (l.machine) {
    return `/machines/${enc(l.machine)}`
  }
  if (l.finding) {
    const f = l.finding
    return { path: '/findings', query: { ...(f.host ? { host: f.host } : {}), code: f.code } }
  }
  if (!l.host) {
    return undefined
  }
  const h = enc(l.host)
  if (l.container) {
    return `/hosts/${h}/containers/${enc(l.container)}`
  }
  if (l.stack) {
    return `/hosts/${h}/stacks/${enc(l.stack)}`
  }
  if (l.network) {
    return `/hosts/${h}/networks`
  }
  if (l.volume) {
    return `/hosts/${h}/volumes`
  }
  return `/hosts/${h}`
}

/** The kind of a link, for its label. */
export type LinkKind = 'site' | 'machine' | 'finding' | 'host' | 'stack' | 'container' | 'network' | 'volume'

export function linkKind(l: Link): LinkKind {
  if (l.site) return 'site'
  if (l.machine) return 'machine'
  if (l.finding) return 'finding'
  if (l.container) return 'container'
  if (l.stack) return 'stack'
  if (l.network) return 'network'
  if (l.volume) return 'volume'
  return 'host'
}

/** The name a link shows: the object alone; TaskLinks adds its host beside it. */
export function linkName(l: Link): string {
  if (l.site) return l.site
  if (l.machine) return l.machine
  if (l.finding) return l.finding.object
  return l.container ?? l.stack ?? l.network ?? l.volume ?? l.host ?? ''
}

/** sameLink says whether two links name the same object. */
export function sameLink(a: Link, b: Link): boolean {
  const fa = a.finding
  const fb = b.finding
  if (fa || fb) {
    return !!fa && !!fb && fa.host === fb.host && fa.code === fb.code && fa.kind === fb.kind && fa.object === fb.object
  }
  return (
    a.site === b.site &&
    a.machine === b.machine &&
    a.host === b.host &&
    a.stack === b.stack &&
    a.container === b.container &&
    a.network === b.network &&
    a.volume === b.volume
  )
}

/** openFor returns the open tasks linked to exactly this object (or, for a host, to it or anything on it). */
export function openFor(list: Task[], target: Link): Task[] {
  const whole = linkKind(target) === 'host'
  return list.filter(
    (t) => t.status === 'open' && t.links.some((l) => sameLink(l, target) || (whole && !!target.host && hostsOf({ links: [l] }).includes(target.host))),
  )
}

/** The query of the page for a new task: the links and the title it starts with. */
export function newTaskQuery(links: Link[], title = '', from?: 'finding'): Record<string, string> {
  const q: Record<string, string> = { links: JSON.stringify(links) }
  if (title) {
    q.title = title
  }
  if (from) {
    q.from = from
  }
  return q
}

/** linksFromQuery reads the links of newTaskQuery; anything else gives none. */
export function linksFromQuery(v: unknown): Link[] {
  if (typeof v !== 'string' || v.length > 4000) {
    return []
  }
  try {
    const parsed: unknown = JSON.parse(v)
    if (!Array.isArray(parsed)) {
      return []
    }
    const keys = ['site', 'machine', 'host', 'stack', 'container', 'network', 'volume'] as const
    return parsed.slice(0, MAX_LINKS).flatMap((x: unknown) => {
      if (!x || typeof x !== 'object') {
        return []
      }
      const o = x as Record<string, unknown>
      const l: Link = {}
      for (const k of keys) {
        if (typeof o[k] === 'string' && o[k]) {
          l[k] = o[k]
        }
      }
      const f = o.finding as Record<string, unknown> | undefined
      if (f && typeof f.code === 'string' && typeof f.kind === 'string' && typeof f.object === 'string') {
        l.finding = { code: f.code, kind: f.kind, object: f.object, ...(typeof f.host === 'string' && f.host ? { host: f.host } : {}) }
      }
      return Object.keys(l).length ? [l] : []
    })
  } catch {
    return []
  }
}

/** splitTags reads tags typed with commas or spaces, without doubles. */
export function splitTags(s: string): string[] {
  const out: string[] = []
  for (const t of s.split(/[\s,]+/)) {
    if (t && !out.some((x) => x.toLowerCase() === t.toLowerCase())) {
      out.push(t)
    }
  }
  return out
}

/** dueText says when a task is due: overdue since, today or on a day; empty without a date. */
export function dueText(task: Pick<Task, 'due' | 'status'>, today: string, t: (key: string, params?: Record<string, unknown>) => string, locale: string): string {
  if (!task.due) {
    return ''
  }
  switch (dueState(task, today)) {
    case 'overdue':
      return t('tasks.due.overdue', { date: formatDay(task.due, locale) })
    case 'today':
      return t('tasks.due.today')
  }
  return t('tasks.due.on', { date: formatDay(task.due, locale) })
}

/** formatDay writes a day YYYY-MM-DD in the language of the page, without a time. */
export function formatDay(day: string, locale: string): string {
  const d = new Date(`${day}T00:00:00Z`)
  return Number.isNaN(d.getTime()) ? day : new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeZone: 'UTC' }).format(d)
}
