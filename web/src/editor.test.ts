import { describe, expect, it } from 'vitest'
import { diffText, filePath, languageOf, lineSeparatorOf, own, saved, saveInput } from './editor'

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

describe('languageOf', () => {
  it('picks the colours by the name of the file', () => {
    expect(languageOf('compose.yaml')).toBe('yaml')
    expect(languageOf('conf/app.YML')).toBe('yaml')
    expect(languageOf('_rosdock.yml')).toBe('yaml')
    expect(languageOf('Dockerfile')).toBe('dockerfile')
    expect(languageOf('build/Dockerfile.dev')).toBe('dockerfile')
    expect(languageOf('nginx/default.conf')).toBe('nginx')
    expect(languageOf('my.cnf')).toBe('ini')
    expect(languageOf('app.conf')).toBe('ini')
    expect(languageOf('start.sh')).toBe('shell')
    expect(languageOf('config.json')).toBe('json')
    expect(languageOf('pyproject.toml')).toBe('toml')
    expect(languageOf('README')).toBe('')
    expect(languageOf('.rosdockignore')).toBe('')
  })
})

describe('diffText', () => {
  const ops = (d: ReturnType<typeof diffText>) => d.hunks.map((h) => h.lines.map((l) => `${l.op}${l.text}`))
  it('shows the changed lines with three around them, numbered on both sides', () => {
    const before = 'a\nb\nc\nd\ne\nf\ng\nh\n'
    const after = 'a\nb\nc\nd\nE\nf\ng\nh\n'
    const d = diffText(before, after)
    expect(ops(d)).toEqual([[' b', ' c', ' d', '-e', '+E', ' f', ' g', ' h']])
    const removed = d.hunks[0]!.lines[3]!
    expect([removed.old, removed.new]).toEqual([5, undefined])
    const added = d.hunks[0]!.lines[4]!
    expect([added.old, added.new]).toEqual([undefined, 5])
    expect(d.replaced).toBeUndefined()
  })
  it('makes two hunks of changes far apart and one of changes close together', () => {
    const lines = Array.from({ length: 20 }, (_, i) => `l${i}`)
    const far = [...lines]
    far[1] = 'X'
    far[18] = 'Y'
    expect(diffText(lines.join('\n'), far.join('\n')).hunks).toHaveLength(2)
    const close = [...lines]
    close[5] = 'X'
    close[10] = 'Y'
    expect(diffText(lines.join('\n'), close.join('\n')).hunks).toHaveLength(1)
  })
  it('handles a new file, an emptied one and a missing line break at the end', () => {
    expect(ops(diffText('', 'a\nb\n'))).toEqual([['+a', '+b']])
    expect(ops(diffText('a\n', ''))).toEqual([['-a']])
    const d = diffText('a\nb', 'a\nc')
    expect(ops(d)).toEqual([[' a', '-b', '+c']])
    expect(d.hunks[0]!.lines.filter((l) => l.no_eol).map((l) => l.text)).toEqual(['b', 'c'])
    expect(diffText('same\n', 'same\n').hunks).toEqual([])
    // Only the line break at the end differs: the last line goes and comes, as in Git.
    const lost = diffText('a\nb\n', 'a\nb')
    expect(ops(lost)).toEqual([[' a', '-b', '+b']])
    expect(lost.hunks[0]!.lines.map((l) => !!l.no_eol)).toEqual([false, false, true])
    const got = diffText('a\nb', 'a\nb\n')
    expect(ops(got)).toEqual([[' a', '-b', '+b']])
    expect(got.hunks[0]!.lines.map((l) => !!l.no_eol)).toEqual([false, true, false])
  })
  it('shows a very large change whole instead of matching it', () => {
    const big = (p: string) => Array.from({ length: 2500 }, (_, i) => `${p}${i}`).join('\n')
    const d = diffText(big('a'), big('b'))
    expect(d.replaced).toBe(true)
    expect(d.hunks[0]!.lines.filter((l) => l.op === '-')).toHaveLength(2500)
  })
})

describe('lineSeparatorOf', () => {
  it('keeps \\r\\n only where every line ends so', () => {
    expect(lineSeparatorOf('a\r\nb\r\n')).toBe('\r\n')
    expect(lineSeparatorOf('a\r\nb')).toBe('\r\n')
    expect(lineSeparatorOf('a\nb\n')).toBe('\n')
    expect(lineSeparatorOf('')).toBe('\n')
    // Mixed or a lone \r: \n, the \r stays a character of its line.
    expect(lineSeparatorOf('a\r\nb\n')).toBe('\n')
    expect(lineSeparatorOf('a\r\nb\rc')).toBe('\n')
  })
})

describe('own', () => {
  it('takes only keys of the object itself', () => {
    const o: Record<string, string> = { 'compose.yaml': 'x' }
    expect(own(o, 'compose.yaml')).toBe('x')
    expect(own(o, 'constructor')).toBeUndefined()
    expect(own(o, 'toString')).toBeUndefined()
    expect(own(Object.fromEntries([['__proto__', 'y']]), '__proto__')).toBe('y')
  })
})
