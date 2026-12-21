import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { messageCompiler } from './i18n'
import de from './locales/de.json'
import en from './locales/en.json'
import {
  CHECK_ERRORS,
  checkedOf,
  checkErrorText,
  filterStacks,
  refsOf,
  shown,
  needsAction,
  rank,
  sameList,
  shortRef,
  stackParts,
  stateLabel,
  stateLook,
  STATES,
  stateText,
  targetOf,
  validCommand,
  validHost,
  validLink,
  validTarget,
  validPattern,
  validRegistry,
  type UpdateContainer,
  type UpdateStack,
} from './updates'

// D-129: the states and codes of the server have words in every language; the order of the
// states is that of the server (api.stateOrder) and of the old version.

const i18n = createI18n({ legacy: false, locale: 'en', messageCompiler, messages: { en, de } })
const t = (k: string, v?: Record<string, unknown>) => i18n.global.t(k, v ?? {})
const te = (k: string) => i18n.global.te(k)

describe('update states', () => {
  it('orders the states by how much they need an action', () => {
    expect(STATES.slice(0, 4)).toEqual(['update', 'moved', 'newer', 'error'])
    expect(rank('update')).toBeLessThan(rank('ok'))
    expect(rank('something-new')).toBe(STATES.length)
  })

  it('counts update, moved (pulled) and newer (upgrade) as needing an action', () => {
    expect(['update', 'moved', 'newer'].every(needsAction)).toBe(true)
    expect(needsAction('ok')).toBe(false)
    expect(needsAction(undefined)).toBe(false)
  })

  it.each(['en', 'de'] as const)('has a label and an explanation for every state in %s', (lang) => {
    i18n.global.locale.value = lang
    for (const s of STATES) {
      expect(te(`updates.states.${s}.label`), s).toBe(true)
      expect(stateText({ state: s }, t, te), s).not.toBe('')
    }
    for (const c of CHECK_ERRORS) {
      expect(te(`updates.checkErrors.${c}`), c).toBe(true)
    }
    i18n.global.locale.value = 'en'
  })

  // D-130: the reasons of the server (package buildbase) why a Dockerfile names no base.
  it.each(['en', 'de'] as const)('says in %s why the base of a self-built image is not known', (lang) => {
    i18n.global.locale.value = lang
    for (const why of ['variable', 'outside', 'missing', 'dockerfile', 'compose', 'scratch', 'fixed', 'image', 'nocompose']) {
      expect(stateText({ state: 'local', base_why: why }, t, te), why).toBe(t(`updates.baseWhy.${why}`))
      expect(te(`updates.baseWhy.${why}`), why).toBe(true)
    }
    expect(stateText({ state: 'local', base_why: 'something-new' }, t, te)).toBe(t('updates.states.local.text'))
    i18n.global.locale.value = 'en'
  })

  it('names the higher tag and a base to rebuild', () => {
    expect(stateLabel({ state: 'newer', newer: '1.27' }, t, te)).toBe('Upgrade to 1.27')
    expect(stateLabel({ state: 'newer' }, t, te)).toBe('Upgrade available')
    expect(stateLabel({ state: 'update', base: 'python:3.13' }, t, te)).toBe('Base image newer')
    expect(stateLabel({ state: 'update' }, t, te)).toBe('Update available')
    expect(stateLabel({ state: 'future' }, t, te)).toBe('future')
  })

  it('shows an unknown error code', () => {
    expect(checkErrorText('not_found', t, te)).toContain('does not know')
    expect(checkErrorText('new_code', t, te)).toBe('Unknown error (new_code).')
  })

  it('never gives a state colour alone', () => {
    for (const s of [...STATES, 'future']) {
      expect(stateLook(s).icon).toBeTruthy()
    }
    expect(stateLook('update').tone).toBe('warn')
    expect(stateLook('future').tone).toBe('quiet')
  })
})

describe('registries', () => {
  it.each([
    ['ghcr.io', true],
    ['registry.example.com:5000', true],
    ['localhost', false],
    ['localhost:5000', false],
    ['Registry.example.com', false],
    ['registry.example.com:0', false],
    ['registry.example.com:70000', false],
    ['https://ghcr.io', false],
    ['-x.example.com', false],
    ['', false],
  ])('%s is valid: %s', (name, want) => {
    expect(validRegistry(name)).toBe(want)
  })

  it('compares lists in any order', () => {
    expect(sameList(['a.io', 'b.io'], ['b.io', 'a.io'])).toBe(true)
    expect(sameList(['a.io'], ['a.io', 'b.io'])).toBe(false)
  })

  it('leaves out docker.io and library', () => {
    expect(shortRef('docker.io/library/nginx:1')).toBe('nginx:1')
    expect(shortRef('docker.io/linuxserver/sonarr:4')).toBe('linuxserver/sonarr:4')
    expect(shortRef('ghcr.io/x/y:1')).toBe('ghcr.io/x/y:1')
  })
})

// D-139: the stacks of the filter, and the checks of the rules for changelogs as the server
// makes them.
describe('stacks and changelog rules', () => {
  const c = (name: string, state: string, host = 'h1'): UpdateContainer => ({ host, id: name, name, image: `${name}:1`, state: 'running', update: { state } })
  const stacks: UpdateStack[] = [
    { host: 'h1', project: 'immich', state: 'update', command: 'cd …', containers: [c('server', 'update'), c('redis', 'ok'), c('db', 'ok')] },
    { host: 'h2', project: 'web', state: 'newer', containers: [c('nginx', 'newer', 'h2')] },
    { host: 'h1', project: 'quiet', state: 'ok', containers: [c('x', 'ok')] },
  ]

  it('shows only what needs an action and counts what it leaves out', () => {
    const got = filterStacks(stacks, '', '')
    expect(got.map((s) => s.stack.project)).toEqual(['immich', 'web'])
    expect(got[0]?.stack.containers.map((x) => x.name)).toEqual(['server'])
    expect(got[0]?.hidden).toBe(2)
    expect(stacks[0]?.containers).toHaveLength(3)
  })

  it('shows everything with all, and only one host with host', () => {
    expect(filterStacks(stacks, '', 'all').map((s) => s.hidden)).toEqual([0, 0, 0])
    expect(filterStacks(stacks, 'h2', '').map((s) => s.stack.project)).toEqual(['web'])
    expect(filterStacks(stacks, 'h3', 'all')).toEqual([])
  })

  it('filters by kind: updates, upgrades, a long time without an update', () => {
    const more: UpdateStack[] = [
      { host: 'h1', project: 'mix', state: 'update', containers: [c('a', 'update'), c('b', 'moved'), c('n', 'newer'), { ...c('s', 'ok'), stale: true }] },
    ]
    expect(filterStacks(more, '', 'update')[0]?.stack.containers.map((x) => x.name)).toEqual(['a', 'b'])
    expect(filterStacks(more, '', 'newer')[0]?.stack.containers.map((x) => x.name)).toEqual(['n'])
    expect(filterStacks(more, '', 'stale')[0]?.stack.containers.map((x) => x.name)).toEqual(['s'])
    expect(filterStacks(more, '', 'stale')[0]?.hidden).toBe(3)
    expect(shown({ update: { state: 'ok' } }, 'stale')).toBe(false)
  })

  it('names each reference once, the base of a self-built image instead of the image', () => {
    expect(
      refsOf([{ update: { state: 'ok', ref: 'docker.io/library/nginx:1' } }, { update: { state: 'update', ref: 'docker.io/library/nginx:1' } }, { update: { state: 'update', ref: 'x', base: 'python:3' } }, { update: { state: 'none' } }]),
    ).toEqual(['docker.io/library/nginx:1', 'python:3'])
  })

  it('cuts an image into its stacks, each with the commands of the containers shown', () => {
    const at = (name: string, host: string, project?: string): UpdateContainer => ({ ...c(name, 'update', host), project })
    const cmd = (host: string, project: string | undefined, containers: string[]) => ({ host, project, containers, command: `${host} ${containers.join(' ')}` })
    const parts = stackParts({
      containers: [at('n8n', 'h1', 'n8n'), at('n8n', 'h2', 'n8n'), at('worker', 'h1', 'n8n'), at('loose', 'h1')],
      commands: [cmd('h1', 'n8n', ['n8n', 'worker']), cmd('h2', 'n8n', ['other']), cmd('h1', undefined, ['loose'])],
    })
    expect(parts.map((p) => [p.host, p.project, p.containers.map((x) => x.name), p.commands.map((x) => x.command)])).toEqual([
      ['h1', 'n8n', ['n8n', 'worker'], ['h1 n8n worker']],
      ['h2', 'n8n', ['n8n'], []],
      ['h1', undefined, ['loose'], ['h1 loose']],
    ])
  })

  it('takes the oldest check of several containers', () => {
    expect(checkedOf([{ update: { state: 'ok', checked: '2026-12-19T10:00:00Z' } }, { update: { state: 'ok', checked: '2026-12-18T10:00:00.5Z' } }, { update: { state: 'none' } }])).toBe('2026-12-18T10:00:00.5Z')
    expect(checkedOf([{ update: { state: 'none' } }])).toBeUndefined()
  })

  it('checks patterns and links as the server does', () => {
    expect(validPattern('ghcr.io/immich-app/*')).toBe(true)
    expect(validPattern('nginx')).toBe(true)
    expect(validPattern('Nginx')).toBe(false)
    expect(validPattern('a b')).toBe(false)
    expect(validPattern('')).toBe(false)
    expect(validLink('https://github.com/a/b/releases')).toBe(true)
    expect(validLink('http://wiki.example/changes')).toBe(true)
    expect(validLink('javascript:alert(1)')).toBe(false)
    expect(validLink('https://user:pw@example.org/')).toBe(false)
    expect(validLink('https://example.org/a b')).toBe(false)
  })
})

// D-141: the checks of the update commands of one's own as the server makes them.
describe('update command rules', () => {
  it('accepts one line without hidden parts', () => {
    expect(validCommand('ssh admin@192.168.1.5 "cd /opt/ansible && ansible-playbook site.yml"')).toBe(true)
    expect(validCommand('a'.repeat(1024))).toBe(true)
    for (const bad of ['', '   ', 'a\nb', 'a\tb', 'curl https://***@example.org', 'a'.repeat(1025)]) {
      expect(validCommand(bad), bad).toBe(false)
    }
  })

  it('checks the name of each kind of target and of the host', () => {
    expect(validTarget('stack', 'immich')).toBe(true)
    expect(validTarget('stack', 'My Stack')).toBe(false)
    expect(validTarget('container', 'Gitea_Runner.1')).toBe(true)
    expect(validTarget('container', '-x')).toBe(false)
    expect(validTarget('image', 'ghcr.io/immich-app/*')).toBe(true)
    expect(validTarget('image', 'Nginx')).toBe(false)
    expect(validHost('henry.example.org')).toBe(true)
    expect(validHost('Henry!')).toBe(false)
  })

  it('names the target of a rule', () => {
    expect(targetOf({ container: 'web', command: 'x' })).toEqual({ kind: 'container', name: 'web' })
    expect(targetOf({ host: 'h1', image: 'nginx', command: 'x' })).toEqual({ kind: 'image', name: 'nginx' })
  })
})
