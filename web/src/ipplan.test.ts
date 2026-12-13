import { describe, expect, it } from 'vitest'
import { composeSnippet, numberFor, plan, subnetOf } from './ipplan'
import type { PurposeInfo } from './view'

const purpose = (name: string, cidr: string, pattern = `{service}_${name}`): PurposeInfo => ({
  name,
  label: name,
  cidr,
  pattern,
  color: '#06658e',
  text_color: '#ffffff',
})

const page = {
  purposes: [purpose('web', '10.20.0.0/16'), purpose('db', '10.30.0.0/16'), purpose('mail', '10.40.0.0/23')],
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
  it('several purposes, one number; existing networks left out, the rest shown as preview', () => {
    const p = plan(page, 'shop', ['web', 'db'])
    expect(p).toEqual([
      { purpose: 'web', name: 'shop_web', subnet: '10.20.3.0/24', exists: true },
      { purpose: 'db', name: 'shop_db', subnet: '10.30.3.0/24', exists: false },
    ])
    expect(composeSnippet(p)).toBe('networks:\n  shop_db:\n    name: shop_db\n    ipam:\n      config:\n        - subnet: 10.30.3.0/24\n')
  })

  it('a new service gets the next free number; a service with two numbers keeps the lowest', () => {
    expect(numberFor(page, 'new')).toBe(4)
    expect(numberFor(page, 'blog')).toBe(2)
    expect(plan(page, 'new', ['db', 'web']).map((n) => n.name)).toEqual(['new_web', 'new_db'])
  })

  it('plans nothing for an invalid name or when no number is left', () => {
    expect(plan(page, 'Bad Name', ['web'])).toEqual([])
    expect(plan({ ...page, next_number: 0 }, 'new', ['web'])).toEqual([])
    expect(composeSnippet(plan(page, 'shop', ['web']))).toBe('')
    expect(plan(page, 'new', ['mail'])).toEqual([{ purpose: 'mail', name: 'new_mail', subnet: '', exists: false }])
  })
})
