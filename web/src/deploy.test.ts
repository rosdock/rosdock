import { describe, expect, it } from 'vitest'
import { blocked, dockerSocket, ended, holdsDir, sameAccess } from './deploy'

describe('holdsDir', () => {
  it('takes the folder itself and every folder above it', () => {
    expect(holdsDir('/opt/docker', '/opt/docker')).toBe(true)
    expect(holdsDir('/opt/docker/', '/opt/docker')).toBe(true)
    expect(holdsDir('/opt', '/opt/docker')).toBe(true)
    expect(holdsDir('/', '/opt/docker')).toBe(true)
  })
  it('leaves out folders below it and beside it', () => {
    expect(holdsDir('/opt/docker/wiki', '/opt/docker')).toBe(false)
    expect(holdsDir('/opt/dock', '/opt/docker')).toBe(false)
    expect(holdsDir('/srv', '/opt/docker')).toBe(false)
  })
})

describe('the states of a deploy', () => {
  it('offers no deploy where the host cannot write or is too old', () => {
    expect(blocked('read_only')).toBe(true)
    expect(blocked('no_dir')).toBe(true)
    expect(blocked('too_old')).toBe(true)
    expect(blocked('ready')).toBe(false)
    expect(blocked('unknown')).toBe(false)
    expect(blocked(undefined)).toBe(false)
  })
  it('knows when a job is over', () => {
    expect(ended('succeeded')).toBe(true)
    expect(ended('expired')).toBe(true)
    expect(ended('acked')).toBe(false)
    expect(ended('queued')).toBe(false)
  })
  it('compares access by service, kind and detail', () => {
    expect(sameAccess({ service: 'a', kind: 'bind', detail: '/srv' }, { service: 'a', kind: 'bind', detail: '/srv' })).toBe(true)
    expect(sameAccess({ service: 'a', kind: 'privileged' }, { service: 'a', kind: 'privileged', detail: '' })).toBe(true)
    expect(sameAccess({ service: 'a', kind: 'bind', detail: '/srv' }, { service: 'b', kind: 'bind', detail: '/srv' })).toBe(false)
  })
})

describe('dockerSocket', () => {
  it('knows the socket of the Docker daemon at both of its places', () => {
    expect(dockerSocket('/var/run/docker.sock')).toBe(true)
    expect(dockerSocket('/run/docker.sock')).toBe(true)
    expect(dockerSocket('/var/run/docker.sock.bak')).toBe(false)
    expect(dockerSocket('/srv/docker.sock')).toBe(false)
    expect(dockerSocket(undefined)).toBe(false)
  })
})
