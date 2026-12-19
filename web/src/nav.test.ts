import { describe, expect, it } from 'vitest'
import { areas, current } from './nav'

// The navigation marks the area of every page (D-108).

const area = (to: string) => areas.find((a) => a.to === to)!

/** marked returns the area a page marks and how. */
function marked(path: string): string[] {
  return areas.flatMap((a) => {
    const c = current(path, a)
    return c ? [`${a.to} ${c}`] : []
  })
}

describe('navigation', () => {
  it.each([
    ['/', ['/ page']],
    ['/sites/home', ['/ true']],
    ['/hosts', ['/hosts page']],
    ['/hosts/web-01', ['/hosts true']],
    ['/hosts/web-01/containers/app-1', ['/hosts true']],
    ['/machines/pve-01', ['/machines true']],
    ['/agents/web-01', ['/agents true']],
    ['/settings/ip-plan', ['/settings true']],
    ['/audit', ['/audit page']],
    ['/updates/images', ['/updates true']],
    ['/no/such/page', []],
  ])('%s marks %j', (path, want) => {
    expect(marked(path)).toEqual(want)
  })

  it('does not take a longer name for a page below an area', () => {
    expect(current('/hostsfoo', area('/hosts'))).toBeUndefined()
    expect(current('/sitesfoo', area('/'))).toBeUndefined()
  })

  it('keeps four areas and "More" in the bar on phones', () => {
    expect(areas.filter((a) => !a.more).map((a) => a.label)).toEqual(['overview', 'hosts', 'updates', 'audit'])
  })
})
