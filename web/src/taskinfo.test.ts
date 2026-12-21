import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { ContainerRow, HostRow } from './hosts'
import { messageCompiler } from './i18n'
import de from './locales/de.json'
import en from './locales/en.json'
import type { Stack } from './stacks'
import { emptyData, linkFacts, type LinkData } from './taskinfo'

const i18n = createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } })
const t = (k: string, v?: Record<string, unknown>) => i18n.global.t(k, v ?? {})
const te = (k: string) => i18n.global.te(k)

const counts = { containers: 3, running: 3, unhealthy: 0, volumes: 0, orphaned_volumes: 0, images: 0, orphaned_images: 0, networks: 0, empty_networks: 0 }
const host = (h: Partial<HostRow>): HostRow => ({ name: 'nas', reach: 'connected', counts, ...h })
const row = (c: Partial<ContainerRow>): ContainerRow => ({ id: c.name ?? 'x', name: 'x', image: 'nginx', state: 'running', ...c })

function data(hosts: HostRow[], containers: ContainerRow[] = [], stacks: Stack[] = []): LinkData {
  const d = emptyData()
  hosts.forEach((h) => d.hosts.set(h.name, h))
  d.containers.set('nas', containers)
  d.stacks.set('nas', stacks)
  return d
}
const labels = (f: { label: string }[]) => f.map((x) => x.label)

// D-167: what a link of a task says about its object now.
describe('linkFacts', () => {
  it('a host: how many containers run, its findings and updates', () => {
    const d = data([host({ counts: { ...counts, running: 2, errors: 1, updates: 2, pulled: 1 } })])
    const f = linkFacts({ host: 'nas' }, d, t, te)
    expect(labels(f)).toEqual(['2 of 3 running', '1 error', '3 updates'])
    expect(f.map((x) => x.tone)).toEqual(['warn', 'error', 'warn'])
  })

  it('a host that is not connected says only that', () => {
    expect(labels(linkFacts({ host: 'nas' }, data([host({ reach: 'unreachable' })]), t, te))).toEqual(['not reachable'])
  })

  it('a stack: its containers and the updates of their images', () => {
    const d = data([host({})], [row({ name: 'wiki', project: 'wiki', update: 'update' }), row({ name: 'db', project: 'wiki', newer: '17' }), row({ name: 'o', project: 'other', update: 'update' })], [
      { name: 'wiki', state: 'in-sync', containers: 2, running: 2 },
    ])
    expect(labels(linkFacts({ host: 'nas', stack: 'wiki' }, d, t, te))).toEqual(['2 of 2 running', '1 update', '1 upgrade'])
  })

  it('a stack with another Compose name counts the containers of that name', () => {
    const d = data([host({})], [row({ name: 'a', project: 'blog-prod', state: 'exited' })], [{ name: 'blog', project: 'blog-prod', state: 'in-sync', containers: 1, running: 0 }])
    expect(linkFacts({ host: 'nas', stack: 'blog' }, d, t, te).map((x) => x.tone)).toEqual(['quiet'])
  })

  it('a container: its state, its health and its update', () => {
    const d = data([host({})], [row({ name: 'db', state: 'running', health: 'unhealthy', update: 'update', newer: '19' })])
    expect(labels(linkFacts({ host: 'nas', container: 'db' }, d, t, te))).toEqual(['running', 'unhealthy', 'Update available'])
    const up = data([host({})], [row({ name: 'redis', update: 'ok', newer: '8-alpine' })])
    expect(labels(linkFacts({ host: 'nas', container: 'redis' }, up, t, te))).toEqual(['running', 'Upgrade to 8-alpine'])
  })

  it('says nothing without data, for an object not found, and for other kinds', () => {
    expect(linkFacts({ host: 'nas' }, emptyData(), t, te)).toEqual([])
    expect(linkFacts({ host: 'nas', container: 'gone' }, data([host({})]), t, te)).toEqual([])
    expect(linkFacts({ site: 'home' }, data([host({})]), t, te)).toEqual([])
    expect(linkFacts({ host: 'nas', volume: 'data' }, data([host({})]), t, te)).toEqual([])
  })
})
