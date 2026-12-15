import { describe, expect, it } from 'vitest'
import { ALIAS, aliasSnippet, composeSnippet, connectCommands, numberFor, plan, proxyNetwork, randomULA, stackPlan, subnetOf, traefikNetwork } from './ipplan'
import type { PurposeInfo } from './view'

const purpose = (name: string, cidr: string, pattern = `{service}_${name}`, hub = ''): PurposeInfo => ({
  name,
  label: name,
  cidr,
  pattern,
  hub: hub || undefined,
  color: '#06658e',
  text_color: '#ffffff',
})

const page = {
  purposes: [purpose('web', '10.20.0.0/16', '{service}_web', 'traefik'), purpose('db', '10.30.0.0/16', '{service}_db', 'db-{service}'), purpose('mail', '10.40.0.0/23')],
  service_numbers: { shop: [3], blog: [2, 7] },
  next_number: 4,
  networks: ['shop_web', 'blog_web'],
}

describe('subnetOf', () => {
  it('counts /24 steps from the start of the range, from 1 (D-95)', () => {
    expect(subnetOf('10.20.0.0/16', 1)).toBe('10.20.1.0/24')
    expect(subnetOf('10.20.0.0/16', 255)).toBe('10.20.255.0/24')
    expect(subnetOf('172.16.4.0/22', 3)).toBe('172.16.7.0/24')
    expect(() => subnetOf('10.40.0.0/23', 2)).toThrow()
    expect(() => subnetOf('10.20.0.0/16', 0)).toThrow()
  })
})

describe('planner', () => {
  it('several purposes, one number; existing networks external, new ones internal (D-95)', () => {
    const p = plan(page, 'shop', ['web', 'db'])
    expect(p).toEqual([
      { purpose: 'web', name: 'shop_web', subnet: '10.20.3.0/24', exists: true, hub: 'traefik' },
      { purpose: 'db', name: 'shop_db', subnet: '10.30.3.0/24', exists: false, hub: 'db-shop' },
    ])
    expect(composeSnippet('shop', p, null)).toBe(
      [
        'services:',
        '  shop:',
        '    networks:',
        '      - default',
        '      - shop_web',
        '      - shop_db',
        '',
        'networks:',
        '  shop_web:',
        '    name: shop_web',
        '    external: true',
        '  shop_db:',
        '    name: shop_db',
        '    internal: true',
        '    ipam:',
        '      config:',
        '        - subnet: 10.30.3.0/24',
        '',
      ].join('\n'),
    )
    // Only the hubs of new networks are connected.
    expect(connectCommands(p)).toBe('docker network connect shop_db db-shop\n')
  })

  it('a stack network with the next free /24 and a ULA /64, unless the stack exists', () => {
    const stack = { cidr: '172.30.0.0/16', cells: 256, used: [], reserved: [], next_free: '172.30.7.0/24' }
    const s = stackPlan({ networks: page.networks, stack }, 'new', 'fd12:3456:789a:bcde::/64')
    expect(s).toEqual({ subnet: '172.30.7.0/24', ula: 'fd12:3456:789a:bcde::/64' })
    expect(composeSnippet('new', plan(page, 'new', ['web']), s)).toContain(
      '  default:\n    enable_ipv6: true\n    ipam:\n      config:\n        - subnet: 172.30.7.0/24\n        - subnet: fd12:3456:789a:bcde::/64\n',
    )
    expect(stackPlan({ networks: ['new_default'], stack }, 'new', 'x')).toBeNull()
    expect(stackPlan({ networks: [], stack: undefined }, 'new', 'x')).toBeNull()
    expect(stackPlan({ networks: [], stack: { ...stack, next_free: undefined } }, 'new', 'x')).toBeNull()
  })

  it('ULA: fd, 40 bits of global ID and 16 bits of subnet, random', () => {
    expect(randomULA(new Uint8Array([0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde]))).toBe('fd12:3456:789a:bcde::/64')
    expect(randomULA()).toMatch(/^fd[0-9a-f]{2}:[0-9a-f]{4}:[0-9a-f]{4}:[0-9a-f]{4}::\/64$/)
    expect(randomULA()).not.toBe(randomULA())
  })

  it('a new service gets the next free number; a service with two numbers keeps the lowest', () => {
    expect(numberFor(page, 'new')).toBe(4)
    expect(numberFor(page, 'blog')).toBe(2)
    expect(plan(page, 'new', ['db', 'web']).map((n) => n.name)).toEqual(['new_web', 'new_db'])
  })

  it('plans nothing for an invalid name or when no number is left', () => {
    expect(plan(page, 'Bad Name', ['web'])).toEqual([])
    expect(plan({ ...page, next_number: 0 }, 'new', ['web'])).toEqual([])
    expect(composeSnippet('Bad Name', plan(page, 'shop', ['web']), null)).toBe('')
    expect(plan(page, 'new', ['mail'])).toEqual([{ purpose: 'mail', name: 'new_mail', subnet: '', exists: false, hub: '' }])
    expect(composeSnippet('new', plan(page, 'new', ['mail']), null)).toBe('')
  })
})

describe('traefik.docker.network (D-95)', () => {
  const list = [
    { purpose: 'db', name: 'shop_db', subnet: '10.13.1.0/24', exists: false, hub: 'db-shop' },
    { purpose: 'web', name: 'shop_web', subnet: '10.20.1.0/24', exists: false, hub: 'traefik' },
  ]
  it('names the first network whose hub is a Traefik of the host', () => {
    expect(traefikNetwork(list, ['traefik'])?.name).toBe('shop_web')
    expect(traefikNetwork(list, [])).toBeNull()
    expect(traefikNetwork([{ ...list[1], subnet: '' } as (typeof list)[number]], ['traefik'])).toBeNull()
  })
  it('puts the label below the networks of the service', () => {
    expect(composeSnippet('shop', list, null, 'shop_web')).toContain('      - shop_web\n    labels:\n      traefik.docker.network: shop_web\n\nnetworks:\n')
    expect(composeSnippet('shop', list, null)).not.toContain('labels:')
  })
})

describe('alias at a reverse proxy (D-124)', () => {
  const list = [
    { purpose: 'db', name: 'shop_db', subnet: '10.13.1.0/24', exists: false, hub: 'db-shop' },
    { purpose: 'web', name: 'shop_web', subnet: '10.20.1.0/24', exists: false, hub: 'caddy' },
  ]
  it('finds the network whose hub is a proxy of the host', () => {
    expect(proxyNetwork(list, ['caddy'])?.name).toBe('shop_web')
    expect(proxyNetwork(list, ['traefik'])).toBeNull()
  })
  it('writes the block for the stack of the proxy and the alias into the command', () => {
    const net = list[1] as (typeof list)[number]
    expect(aliasSnippet(net, 'auth.example.org')).toBe(
      'services:\n  caddy:\n    networks:\n      shop_web:\n        aliases:\n          - auth.example.org\n\nnetworks:\n  shop_web:\n    name: shop_web\n    external: true\n',
    )
    expect(aliasSnippet(net, 'Not Valid')).toBe('')
    expect(connectCommands(list, { network: 'shop_web', name: 'auth.example.org' })).toBe(
      'docker network connect shop_db db-shop\ndocker network connect --alias auth.example.org shop_web caddy\n',
    )
  })
  it('takes host names only', () => {
    for (const ok of ['auth', 'auth.example.org', 'a-1.b2']) {
      expect(ALIAS.test(ok)).toBe(true)
    }
    for (const bad of ['', '-a', 'a-', 'A', 'a..b', 'a b', 'a;rm', `${'a'.repeat(64)}`, 'a\nb']) {
      expect(ALIAS.test(bad)).toBe(false)
    }
  })
})
