import { describe, expect, it } from 'vitest'
import { maxShown, parts, suggest } from './suggest'

describe('suggest', () => {
  const tags = ['Bug', 'Hardware', 'Wartung', 'Update', 'wartbar']

  it('finds the typed text anywhere, whatever the case, the starts first', () => {
    expect(suggest(tags, 'war')).toEqual(['Wartung', 'wartbar', 'Hardware'])
    expect(suggest(tags, ' WAR ')).toEqual(['Wartung', 'wartbar', 'Hardware'])
    expect(suggest(tags, 'x')).toEqual([])
  })

  it('shows all while the field is empty, up to the most', () => {
    expect(suggest(tags, '')).toEqual(tags)
    const many = Array.from({ length: maxShown + 5 }, (_, i) => `t${i}`)
    expect(suggest(many, '')).toHaveLength(maxShown)
    expect(suggest(many, 't')).toHaveLength(maxShown)
  })

  it('cuts a suggestion around the match', () => {
    expect(parts('Hardware', 'WAR')).toEqual({ before: 'Hard', match: 'war', after: 'e' })
    expect(parts('Bug', '')).toEqual({ before: 'Bug', match: '', after: '' })
    expect(parts('Bug', 'x')).toEqual({ before: 'Bug', match: '', after: '' })
  })

  it('marks the right place also after a letter whose lower case is longer', () => {
    // 'İ'.toLowerCase() has two characters; the mark must not move by one.
    expect(parts('İstanbul', 'stan')).toEqual({ before: 'İ', match: 'stan', after: 'bul' })
    expect(suggest(['İstanbul'], 'STAN')).toEqual(['İstanbul'])
  })

  it('shows a suggestion that the list holds twice once', () => {
    expect(suggest(['Bug', 'Bug', 'bug'], '')).toEqual(['Bug', 'bug'])
    expect(suggest(['Bug', 'Bug'], 'b')).toEqual(['Bug'])
  })
})
