import { describe, expect, it } from 'vitest'
import { formOf, inheritedAuth, inheritedInternet, inheritedVPN, levelOf, linkOf, routeOff, twice, type RouteLevel, type RouteLevels } from './routes'

const level = (over: Partial<RouteLevel> = {}): RouteLevel => ({
  internet: { inbound: '', outbound: '' },
  vpn_cidrs: [],
  proxies: {},
  auth_providers: {},
  ...over,
})

describe('route settings by level (D-117)', () => {
  const levels: RouteLevels = {
    global: level({
      internet: { inbound: '', outbound: 'proxy' },
      vpn_cidrs: ['10.8.0.0/24'],
      auth_providers: { 'my-sso': { kind: 'login', match: { traefik_middlewares: ['sso@file'], forward_auth_urls: null, images: null } } },
    }),
    site: 'home',
    site_level: level({ internet: { inbound: 'forwarded', outbound: '' }, vpn_cidrs: ['10.9.0.0/24', '10.8.0.0/24'] }),
    agent: level(),
  }

  it('names where an unset direction comes from', () => {
    expect(inheritedInternet(levels, 'agent')).toEqual({
      inbound: { value: 'forwarded', from: 'site' },
      outbound: { value: 'proxy', from: 'global' },
    })
    expect(inheritedInternet(levels, 'site')).toEqual({
      inbound: { value: 'public', from: 'default' },
      outbound: { value: 'proxy', from: 'global' },
    })
    // The global level inherits nothing: rosdock assumes public and direct.
    expect(inheritedInternet(levels, 'global')).toEqual({
      inbound: { value: 'public', from: 'default' },
      outbound: { value: 'direct', from: 'default' },
    })
  })

  it('adds the ranges of the levels above, each once', () => {
    expect(inheritedVPN(levels, 'agent')).toEqual(['10.9.0.0/24', '10.8.0.0/24'])
    expect(inheritedVPN(levels, 'site')).toEqual(['10.8.0.0/24'])
    expect(inheritedVPN(levels, 'global')).toEqual([])
  })

  it('names the login services of all hosts only for a host', () => {
    expect(inheritedAuth(levels, 'agent')).toEqual(['my-sso'])
    expect(inheritedAuth(levels, 'site')).toEqual([])
  })
})

describe('the form of a level', () => {
  const l = level({
    internet: { inbound: 'none', outbound: '' },
    vpn_cidrs: ['10.8.0.0/24', 'fd00:8::/64'],
    proxies: {
      traefik: { kind: 'traefik', entrypoints: { websecure: 'internet', wg: 'vpn' } },
      'my-nginx': { kind: 'none', entrypoints: null },
    },
    auth_providers: { office: { kind: 'ip-allowlist', match: { traefik_middlewares: ['office@file'], forward_auth_urls: null, images: ['a/b', 'c/d'] } } },
  })

  it('goes there and back without loss', () => {
    const f = formOf(l)
    expect(f.vpn).toBe('10.8.0.0/24\nfd00:8::/64')
    expect(f.proxies.map((p) => p.container)).toEqual(['my-nginx', 'traefik'])
    expect(f.auth[0]).toEqual({ name: 'office', kind: 'ip-allowlist', middlewares: 'office@file', urls: '', images: 'a/b\nc/d' })
    const back = levelOf(f)
    expect(back.internet).toEqual(l.internet)
    expect(back.vpn_cidrs).toEqual(l.vpn_cidrs)
    expect(back.proxies).toEqual(l.proxies)
    expect(back.auth_providers.office?.match).toEqual({ traefik_middlewares: ['office@file'], forward_auth_urls: [], images: ['a/b', 'c/d'] })
  })

  it('trims names and drops blank entry points and lines', () => {
    const f = formOf(level())
    f.vpn = ' 10.8.0.0/24 \n\n'
    f.proxies.push({ container: ' traefik ', kind: '', entrypoints: [{ name: ' ', exposure: 'lan' }] })
    expect(levelOf(f)).toEqual(level({ vpn_cidrs: ['10.8.0.0/24'], proxies: { traefik: { kind: '', entrypoints: null } } }))
  })

  it('finds a name written twice', () => {
    const f = formOf(l)
    expect(twice(f)).toBe('')
    f.proxies.push({ container: 'traefik ', kind: '', entrypoints: [] })
    expect(twice(f)).toBe('traefik')
    f.proxies.pop()
    f.proxies[1]?.entrypoints.push({ name: 'wg', exposure: 'lan' })
    expect(twice(f)).toBe('traefik: wg')
    f.proxies[1]?.entrypoints.pop()
    f.auth.push({ name: 'office', kind: 'login', middlewares: '', urls: '', images: '' })
    expect(twice(f)).toBe('office')
  })
})

// D-139: a route to a plain host name is a link; wildcards, patterns, other protocols,
// redirects and health checks are not.
describe('linkOf', () => {
  const r = { proto: 'http', kind: 'service' as const }
  it('links a plain host and path with https', () => {
    expect(linkOf(r, 'n8n.example.org')).toBe('https://n8n.example.org')
    expect(linkOf(r, 'Example.org/app/')).toBe('https://example.org/app/')
  })
  it('links nothing else', () => {
    for (const a of ['*', '*.example.org', 'localhost', 'example.org/{id:[0-9]+}', 'example.org/a b', 'exa mple.org', 'example.org"><x']) {
      expect(linkOf(r, a)).toBeUndefined()
    }
    expect(linkOf({ proto: 'tcp', kind: 'service' }, 'db.example.org')).toBeUndefined()
    expect(linkOf({ proto: 'http', kind: 'redirect' }, 'example.org')).toBeUndefined()
    expect(linkOf({ ...r, health_only: true }, 'example.org')).toBeUndefined()
  })
})

describe('routeOff (D-190)', () => {
  it('is on when the router has none of its entry points', () => {
    expect(routeOff({ listeners: ['websecure'], missing_entrypoints: ['websecure'] })).toBe(true)
    expect(routeOff({ listeners: ['web', 'nope'], missing_entrypoints: ['nope'] })).toBe(false)
    expect(routeOff({ listeners: ['web'] })).toBe(false)
    expect(routeOff({ missing_entrypoints: [] })).toBe(false)
  })
})
