import { describe, expect, it } from 'vitest'
import { filePath, saveInput, saved } from './editor'

describe('filePath', () => {
  it('encodes each part of the path on its own', () => {
    expect(filePath('nas.example.org', 'shop', 'conf/app.yml')).toBe('/api/stacks/nas.example.org/shop/files/conf/app.yml')
    expect(filePath('nas', 'shop', 'my conf/a#b?.yml')).toBe('/api/stacks/nas/shop/files/my%20conf/a%23b%3F.yml')
  })
})

describe('saveInput', () => {
  it('sends only what differs, the text exactly as typed', () => {
    const typed = 'services:\r\n  app:\r\n    image: nginx'
    expect(
      saveInput('c1', [
        { path: 'compose.yaml', oid: 'o1', read: 'services: {}\n', text: typed },
        { path: 'same.conf', oid: 'o2', read: 'a\n', text: 'a\n' },
        { path: 'new.conf', oid: '', read: '', text: '' },
        { path: 'old.txt', oid: 'o3', read: 'x', text: 'x', deleted: true },
        { path: 'never.txt', oid: '', read: '', text: 'y', deleted: true },
      ]),
    ).toEqual({
      base: 'c1',
      files: [
        { path: 'compose.yaml', oid: 'o1', content: typed },
        { path: 'new.conf', oid: '', content: '' },
        { path: 'old.txt', oid: 'o3', content: '', delete: true },
      ],
    })
  })
  it('passes on reasons only for files it sends', () => {
    const open = [{ path: 'a.conf', oid: 'o1', read: 'a', text: 'b' }]
    expect(saveInput('c1', open, { 'a.conf': 'Testwert', 'b.conf': 'x' }).reasons).toEqual({ 'a.conf': 'Testwert' })
    expect(saveInput('c1', open, { 'a.conf': '  ' }).reasons).toBeUndefined()
  })
})

describe('saved', () => {
  it('counts only an answer with a commit', () => {
    const empty = { saved: [], deleted: [], conflicts: [], leaks: [], hidden: [] }
    expect(saved({ ...empty, commit: 'c2' })).toBe(true)
    expect(saved({ ...empty, unchanged: true })).toBe(false)
    expect(saved({ ...empty, conflicts: [{ path: 'a' }] })).toBe(false)
  })
})
