import { describe, expect, it } from 'vitest'
import { restoreName, stackNameWhy, valueWhy } from './newstack'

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
