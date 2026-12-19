import { describe, expect, it } from 'vitest'
import de from './locales/de.json'
import en from './locales/en.json'
import { fileLook, likelyDir, mountLines, stackLook, type Stack } from './stacks'

const stack = (name: string, dir?: string): Stack => ({ name, state: 'not-in-repo', containers: 1, running: 1, dir })

describe('likelyDir', () => {
  it('finds the folder in which the stacks lie', () => {
    expect(likelyDir([stack('a', '/srv/stacks/a'), stack('b', '/srv/stacks/b'), stack('c', '/opt/rosdock')])).toBe('/srv/stacks')
  })
  it('proposes neither a single stack nor a folder with more than stacks', () => {
    expect(likelyDir([stack('a', '/srv/stacks/a'), stack('b')])).toBe('')
    expect(likelyDir([stack('a', '/root/a'), stack('b', '/root/b')])).toBe('')
    expect(likelyDir([stack('a', '/a'), stack('b', '/b')])).toBe('')
  })
  it('proposes no folder that would break the lines to copy', () => {
    expect(likelyDir([stack('a', '/x: y/a'), stack('b', '/x: y/b')])).toBe('')
    expect(likelyDir([stack('a', '/x\ny/a'), stack('b', '/x\ny/b')])).toBe('')
  })
})

describe('mountLines', () => {
  it('names the variable only for another folder than the default', () => {
    expect(mountLines('/opt/docker')).toBe('volumes:\n  - /opt/docker:/opt/docker:ro')
    expect(mountLines('/srv/stacks')).toContain('ROSDOCK_DOCKER_STACKS_DIR: /srv/stacks\nvolumes:\n  - /srv/stacks:/srv/stacks:ro')
  })
})

describe('texts', () => {
  it('has a text for every state in both languages', () => {
    for (const d of [de, en]) {
      expect(Object.keys(d.stacks.states).sort()).toEqual(Object.keys(stackLook).sort())
      expect(Object.keys(d.stacks.meaning).sort()).toEqual(Object.keys(stackLook).sort())
      expect(Object.keys(d.stacks.fileStates).sort()).toEqual(Object.keys(fileLook).sort())
    }
  })
})
