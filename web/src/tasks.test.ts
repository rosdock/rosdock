import { describe, expect, it } from 'vitest'
import {
  addDays,
  dueState,
  filterTasks,
  hostsOf,
  linkKind,
  linkName,
  linksFromQuery,
  linkTarget,
  newTaskQuery,
  openBox,
  openFor,
  sortTasks,
  splitTags,
  type Filter,
  type Task,
} from './tasks'

const today = '2026-12-20'

function task(id: string, over: Partial<Task> = {}): Task {
  return {
    id,
    title: id,
    priority: 'normal',
    tags: [],
    links: [],
    status: 'open',
    created: { at: '2026-12-01T10:00:00Z', by: 'admin' },
    body: '',
    version: 'v1',
    gone: [],
    ...over,
  }
}

const all: Filter = { status: 'all', priority: '', tag: '', site: '', host: '', due: '' }

describe('dueState', () => {
  it('tells overdue, today, later and none', () => {
    expect(dueState({ due: '2026-12-19', status: 'open' }, today)).toBe('overdue')
    expect(dueState({ due: today, status: 'open' }, today)).toBe('today')
    expect(dueState({ due: '2026-12-21', status: 'open' }, today)).toBe('later')
    expect(dueState({ status: 'open' }, today)).toBe('none')
    expect(dueState({ due: '2026-12-01', status: 'done' }, today)).toBe('none')
  })
})

describe('sortTasks', () => {
  const list = [
    task('low', { priority: 'low' }),
    task('done', { priority: 'high', status: 'done' }),
    task('high', { priority: 'high', due: '2026-12-30', created: { at: '2026-12-03T00:00:00Z', by: 'a' } }),
    task('late', { priority: 'low', due: '2026-12-10', created: { at: '2026-12-05T00:00:00Z', by: 'a' } }),
  ]
  it('puts overdue first by priority, done last', () => {
    expect(sortTasks(list, 'priority', today).map((t) => t.id)).toEqual(['late', 'high', 'low', 'done'])
  })
  it('sorts by due date, no date last', () => {
    expect(sortTasks(list, 'due', today).map((t) => t.id)).toEqual(['late', 'high', 'low', 'done'])
  })
  it('sorts newest first', () => {
    expect(sortTasks(list, 'created', today).map((t) => t.id)).toEqual(['late', 'high', 'low', 'done'])
    expect(sortTasks([task('old', { due: '2026-12-01' }), task('new', { created: { at: '2026-12-09T00:00:00Z', by: 'a' } })], 'created', today)[0]?.id).toBe('new')
  })
  it('does not change the list it gets', () => {
    const ids = list.map((t) => t.id)
    sortTasks(list, 'priority', today)
    expect(list.map((t) => t.id)).toEqual(ids)
  })
})

describe('openBox', () => {
  it('shows at most five open tasks', () => {
    const list = Array.from({ length: 7 }, (_, i) => task(`t${i}`)).concat(task('done', { status: 'done', priority: 'high' }))
    const box = openBox(list, today)
    expect(box).toHaveLength(5)
    expect(box.every((t) => t.status === 'open')).toBe(true)
  })
})

describe('hostsOf and filterTasks', () => {
  const onHost = task('a', { links: [{ host: 'nas', container: 'db' }], tags: ['Wartung'], priority: 'high', due: '2026-12-24' })
  const onFinding = task('b', { links: [{ finding: { host: 'pi', code: 'c.x', kind: 'container', object: 'web' } }], due: '2026-12-01' })
  const onSite = task('c', { links: [{ site: 'home' }], status: 'done' })
  const list = [onHost, onFinding, onSite]
  const siteOf = (h: string) => (h === 'nas' ? 'home' : 'office')

  it('finds the hosts, also through a finding', () => {
    expect(hostsOf(onFinding)).toEqual(['pi'])
    expect(hostsOf({ links: [{ host: 'nas' }, { host: 'nas', stack: 's' }] })).toEqual(['nas'])
  })
  it('filters by status, priority and tag (case does not matter)', () => {
    expect(filterTasks(list, { ...all, status: 'open' }, today, siteOf).map((t) => t.id)).toEqual(['a', 'b'])
    expect(filterTasks(list, { ...all, priority: 'high' }, today, siteOf).map((t) => t.id)).toEqual(['a'])
    expect(filterTasks(list, { ...all, tag: 'wartung' }, today, siteOf).map((t) => t.id)).toEqual(['a'])
  })
  it('filters by host and by site, also through the host of a link', () => {
    expect(filterTasks(list, { ...all, host: 'pi' }, today, siteOf).map((t) => t.id)).toEqual(['b'])
    expect(filterTasks(list, { ...all, site: 'home' }, today, siteOf).map((t) => t.id)).toEqual(['a', 'c'])
  })
  it('filters by due date', () => {
    expect(filterTasks(list, { ...all, due: 'overdue' }, today, siteOf).map((t) => t.id)).toEqual(['b'])
    expect(filterTasks(list, { ...all, due: 'week' }, today, siteOf).map((t) => t.id)).toEqual(['a', 'b'])
    expect(filterTasks(list, { ...all, due: 'none' }, today, siteOf).map((t) => t.id)).toEqual(['c'])
  })
})

describe('addDays', () => {
  it('crosses months and years', () => {
    expect(addDays('2026-12-28', 7)).toBe('2027-01-04')
    expect(addDays('2028-02-28', 1)).toBe('2028-02-29')
  })
})

describe('links', () => {
  it('names the kind, the name and the page', () => {
    const l = { host: 'nas', container: 'db' }
    expect(linkKind(l)).toBe('container')
    expect(linkName(l)).toBe('db')
    expect(linkTarget(l)).toBe('/hosts/nas/containers/db')
    expect(linkTarget({ host: 'a b', stack: 's' })).toBe('/hosts/a%20b/stacks/s')
    expect(linkTarget({ site: 'home' })).toBe('/sites/home')
    expect(linkTarget({ finding: { code: 'c.x', kind: 'host', object: 'nas', host: 'nas' } })).toEqual({
      path: '/findings',
      query: { host: 'nas', code: 'c.x' },
    })
    expect(linkTarget({})).toBeUndefined()
  })
})

describe('openFor', () => {
  const list = [
    task('a', { links: [{ host: 'nas', container: 'db' }] }),
    task('b', { links: [{ host: 'nas' }] }),
    task('c', { links: [{ finding: { host: 'nas', code: 'c.x', kind: 'container', object: 'db' } }] }),
    task('d', { links: [{ host: 'nas', container: 'db' }], status: 'done' }),
    task('e', { links: [{ host: 'pi', container: 'db' }] }),
  ]
  it('takes the exact object for a container', () => {
    expect(openFor(list, { host: 'nas', container: 'db' }).map((t) => t.id)).toEqual(['a'])
  })
  it('takes anything on the host for a host', () => {
    expect(openFor(list, { host: 'nas' }).map((t) => t.id)).toEqual(['a', 'b', 'c'])
  })
  it('takes the same finding', () => {
    expect(openFor(list, { finding: { host: 'nas', code: 'c.x', kind: 'container', object: 'db' } }).map((t) => t.id)).toEqual(['c'])
  })
})

describe('newTaskQuery and linksFromQuery', () => {
  it('reads back what it writes', () => {
    const links = [{ finding: { host: 'nas', code: 'c.x', kind: 'container', object: 'db' } }, { host: 'nas', container: 'db' }]
    const q = newTaskQuery(links, 'Titel', 'finding')
    expect(q.title).toBe('Titel')
    expect(q.from).toBe('finding')
    expect(linksFromQuery(q.links)).toEqual(links)
    expect(newTaskQuery([])).toEqual({ links: '[]' })
  })
  it('gives no links for anything else', () => {
    expect(linksFromQuery(undefined)).toEqual([])
    expect(linksFromQuery(['[]'])).toEqual([])
    expect(linksFromQuery('{')).toEqual([])
    expect(linksFromQuery('{"host":"nas"}')).toEqual([])
    expect(linksFromQuery('x'.repeat(4001))).toEqual([])
    expect(linksFromQuery('[null, 1, {"host": 2, "evil": "x"}, {"host": "nas", "__proto__": {"a": 1}}]')).toEqual([{ host: 'nas' }])
    expect(linksFromQuery('[{"finding": {"code": "c", "kind": "k"}}]')).toEqual([])
  })
  it('keeps at most twenty links', () => {
    const many = JSON.stringify(Array.from({ length: 30 }, (_, i) => ({ host: `h${i}` })))
    expect(linksFromQuery(many)).toHaveLength(20)
  })
})

describe('splitTags', () => {
  it('splits on commas and spaces, without doubles', () => {
    expect(splitTags(' Wartung, bug  wartung,,Bug Idee ')).toEqual(['Wartung', 'bug', 'Idee'])
    expect(splitTags('')).toEqual([])
  })
})
