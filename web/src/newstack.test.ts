import { describe, expect, it } from 'vitest'
import { ApiError } from './api'
import {
  SCAFFOLD, addressWhy, composeServices, draftOf, dropDraft, mainCompose, putConnect, putDraft, readFiles, reasonWhy, restoreName, stackNameWhy, takeConnect,
  valueWhy,
} from './newstack'

describe('stackNameWhy', () => {
  it('takes the names of a Compose project, as the server does', () => {
    for (const ok of ['shop', 'a', '0db', 'my_app-2', 'x'.repeat(63)]) {
      expect(stackNameWhy(ok), ok).toBe('')
    }
    expect(stackNameWhy('')).toBe('empty')
    expect(stackNameWhy('x'.repeat(64))).toBe('long')
    expect(stackNameWhy('-shop')).toBe('start')
    expect(stackNameWhy('_shop')).toBe('start')
    expect(stackNameWhy('Shop')).toBe('start')
    expect(stackNameWhy('shop.prod')).toBe('chars')
    expect(stackNameWhy('shöp')).toBe('chars')
    expect(stackNameWhy('rosdock')).toBe('reserved')
  })
})

describe('restoreName', () => {
  it('drops the date that removing appended', () => {
    expect(restoreName('shop-2026-12-25')).toBe('shop')
    expect(restoreName('shop-2026-12-25-2')).toBe('shop')
    expect(restoreName('my-shop-2026-01-02')).toBe('my-shop')
  })
  it('keeps a name without that date, and one that would not be valid without it', () => {
    expect(restoreName('shop')).toBe('shop')
    expect(restoreName('2026-12-25')).toBe('2026-12-25')
    expect(restoreName('shop-2026-12')).toBe('shop-2026-12')
    expect(restoreName('rosdock-2026-12-25')).toBe('rosdock-2026-12-25')
  })
})

describe('valueWhy', () => {
  it('takes what the .env holds as it is (D-163)', () => {
    expect(valueWhy('s3cr3t-Value_1!')).toBe('')
    expect(valueWhy('x'.repeat(4096))).toBe('')
    expect(valueWhy('')).toBe('empty')
    expect(valueWhy('x'.repeat(4097))).toBe('long')
    for (const bad of ['a b', 'a"b', "a'b", 'a`b', 'a$b', 'a\\b', 'a#b', 'grün', 'a\tb', 'a\nb']) {
      expect(valueWhy(bad), bad).toBe('chars')
    }
  })
})

describe('readFiles', () => {
  const list = {
    commit: 'c1',
    deleted: [],
    files: [
      { path: 'compose.yaml', size: 10, editable: true, oid: 'a' },
      { path: '.env', size: 10, editable: false, why: 'secret' as const },
      { path: 'config/app.yaml', size: 10, editable: true, oid: 'b' },
      { path: 'logo.png', size: 10, editable: true, oid: 'c' },
    ],
  }
  it('reads what the editor opens and names the rest', async () => {
    const read = (p: string) =>
      p === 'logo.png'
        ? Promise.reject(new ApiError(409, 'editor.refused', { path: p, why: 'binary' }))
        : Promise.resolve({ path: p, commit: 'c1', oid: 'x', content: `text of ${p}` })
    expect(await readFiles(list, read)).toEqual({
      files: [
        { path: 'compose.yaml', content: 'text of compose.yaml' },
        { path: 'config/app.yaml', content: 'text of config/app.yaml' },
      ],
      skipped: ['.env', 'logo.png'],
    })
  })
  it('stops at another error', async () => {
    await expect(readFiles(list, () => Promise.reject(new ApiError(502, 'agent.offline')))).rejects.toThrow('agent.offline')
  })
})

describe('the draft', () => {
  it('is there only for its host and stack, until dropped', () => {
    putDraft({ host: 'nas', stack: 'shop', source: 'empty', files: [SCAFFOLD], skipped: [] })
    expect(draftOf('nas', 'shop')?.files).toEqual([SCAFFOLD])
    expect(draftOf('nas', 'blog')).toBeNull()
    expect(draftOf('pi', 'shop')).toBeNull()
    dropDraft()
    expect(draftOf('nas', 'shop')).toBeNull()
  })
})

describe('composeServices', () => {
  it('names the services one step in, in their order', () => {
    expect(composeServices(SCAFFOLD.content)).toEqual(['app'])
    const text = [
      '# a stack', 'name: shop', 'services:', '  # the shop', '', '  web:', '    image: x', '    environment:', '      db: y',
      "  'db':", '    image: y', '  web:', 'networks:', '  front: {}', 'x-other:', '  side:', '    image: z',
    ].join('\n')
    expect(composeServices(text)).toEqual(['web', 'db'])
  })
  it('finds nothing without services', () => {
    expect(composeServices('networks:\n  a: {}\n')).toEqual([])
    expect(composeServices('')).toEqual([])
  })
})

describe('mainCompose', () => {
  it('takes the first name Compose looks for', () => {
    expect(mainCompose([{ path: 'docker-compose.yml' }, { path: 'compose.yaml' }])?.path).toBe('compose.yaml')
    expect(mainCompose([{ path: 'docker-compose.yml' }])?.path).toBe('docker-compose.yml')
    expect(mainCompose([{ path: 'base.yaml' }])).toBeUndefined()
  })
})

describe('the commands for the hubs', () => {
  it('go to the page of their stack once', () => {
    putConnect('nas', 'web', ['docker network connect web_proxy traefik'])
    expect(takeConnect('nas', 'other')).toEqual([])
    putConnect('nas', 'web', ['docker network connect web_proxy traefik'])
    expect(takeConnect('nas', 'web')).toEqual(['docker network connect web_proxy traefik'])
    expect(takeConnect('nas', 'web')).toEqual([])
  })
})

// D-189: the address of a way in is a DNS name as the server checks it (names.DNS), and the
// reason of a public route one line of at most 200 characters, as the route lists show it.
describe('addressWhy', () => {
  it('takes DNS names only', () => {
    expect(addressWhy('')).toBe('empty')
    for (const ok of ['app.example.org', 'a_b.example.org', `${'a'.repeat(63)}.org`]) {
      expect(addressWhy(ok), ok).toBe('')
    }
    for (const bad of ['app', 'App.example.org', 'app..org', '*.example.org', 'a`.example.org', 'app.example.org.', `${'a'.repeat(64)}.org`, `${'a.'.repeat(127)}org`]) {
      expect(addressWhy(bad), bad).toBe('name')
    }
  })
})

describe('reasonWhy', () => {
  it('takes one line of at most 200 characters', () => {
    expect(reasonWhy('  ')).toBe('empty')
    expect(reasonWhy(' a page for everyone ')).toBe('')
    expect(reasonWhy('ä'.repeat(200))).toBe('')
    expect(reasonWhy('ä'.repeat(201))).toBe('long')
    expect(reasonWhy('a\nb')).toBe('line')
    expect(reasonWhy('a\tb')).toBe('line')
  })
})
