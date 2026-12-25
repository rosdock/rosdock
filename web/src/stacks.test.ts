import { describe, expect, it } from 'vitest'
import de from './locales/de.json'
import en from './locales/en.json'
import { canAdopt, canTake, cleanDir, fileLook, isEnv, isYAML, likelyDir, mountLines, offered, proposal, secretPlace, stackLook, stackOf, suggested, unsureCompose, validSecretName, type Stack, type StackFile } from './stacks'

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
    expect(mountLines('/opt/docker')).toBe('volumes:\n  - /opt/docker:/opt/docker')
    expect(mountLines('/srv/stacks')).toContain('ROSDOCK_DOCKER_STACKS_DIR: /srv/stacks\nvolumes:\n  - /srv/stacks:/srv/stacks')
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

describe('taking over (D-161)', () => {
  const file = (path: string, kind: StackFile['kind'], readable = true, state: StackFile['state'] = 'only-host'): StackFile => ({ path, kind, size: 10, state, readable })
  const env = file('app/.env', 'secret', false)
  const secret = file('certs/key.pem', 'secret', false)

  it('knows .env files by the last part of the name', () => {
    expect(isEnv('.env')).toBe(true)
    expect(isEnv('conf/DB.ENV')).toBe(true)
    expect(isEnv('env/readme.md')).toBe(false)
    expect(isEnv('.env.example')).toBe(false)
    for (const p of ['.env.production', 'a/.env.local', '.ENV.Prod.Local', 'db.env.local']) {
      expect(isEnv(p), p).toBe(true)
    }
    for (const p of ['.env.local.example', '.env.prod.bak', '.env.prod~', '.env.json', 'app.env.properties', '.envrc', '.env.', '.env..x', 'x.environment']) {
      expect(isEnv(p), p).toBe(false)
    }
  })

  it('takes a .env file only while rosdock may, other files with passwords not yet', () => {
    expect(canTake(env, 'encrypt')).toBe(true)
    expect(canTake(env, 'plaintext')).toBe(true)
    expect(canTake(env, 'no-key')).toBe(false)
    expect(canTake(env, 'off')).toBe(false)
    expect(canTake(secret, 'encrypt')).toBe(false)
    expect(canTake(file('a.txt', 'other'), 'off')).toBe(true)
    expect(canTake(file('big.yml', 'config', false), 'encrypt')).toBe(false)
    expect(canTake({ ...file('.sops.yaml', 'other', false), reserved: true }, 'encrypt')).toBe(false)
  })

  it('proposes the files of prompt 6.4 and leaves the others to choose', () => {
    expect(suggested(file('compose.yaml', 'compose'), 'no-key')).toBe(true)
    expect(suggested(file('Dockerfile', 'dockerfile'), 'no-key')).toBe(true)
    expect(suggested(file('conf/app.yml', 'config'), 'no-key')).toBe(true)
    expect(suggested(file('notes.txt', 'other'), 'no-key')).toBe(false)
    expect(suggested(env, 'encrypt')).toBe(true)
    expect(suggested(env, 'no-key')).toBe(false)
  })

  it('offers no ignored file and needs a scan without error', () => {
    const s: Stack = {
      name: 'wiki', state: 'not-in-repo', containers: 1, running: 1, dir: '/opt/docker/wiki',
      files: [file('compose.yaml', 'compose'), file('notes.txt', 'other'), file('old.log', 'other', false, 'ignored'), env, { path: 'gone.yml', size: 0, state: 'missing' }],
    }
    expect(offered(s).map((f) => f.path)).toEqual(['compose.yaml', 'notes.txt', 'app/.env'])
    expect(proposal(s, 'encrypt')).toEqual({ paths: ['compose.yaml', 'app/.env'], ignore: [], reasons: {} })
    expect(proposal(s, 'off')).toEqual({ paths: ['compose.yaml'], ignore: [], reasons: {} })
    const scan = { at: '2026-12-20T10:00:00Z' }
    expect(canAdopt(s, scan)).toBe(true)
    expect(canAdopt(s, {})).toBe(false)
    expect(canAdopt(s, { ...scan, code: 'expired' })).toBe(false)
    expect(canAdopt({ ...s, outside: true }, scan)).toBe(false)
    expect(canAdopt({ ...s, files: [] }, scan)).toBe(false)
  })
})

describe('names of moved passwords (D-163)', () => {
  it('takes what the server takes', () => {
    for (const n of ['DB_PASSWORD', '_X', 'a1', 'X'.repeat(64)]) {
      expect(validSecretName(n), n).toBe(true)
    }
    for (const n of ['', '1A', 'A B', 'A-B', 'X'.repeat(65), 'sops_key', 'COMPOSE_FILE', 'docker_host', 'PATH', 'home', 'PW_UNENCRYPTED', '${A}']) {
      expect(validSecretName(n), n).toBe(false)
    }
  })

  it('finds the place of a password that may go into the .env', () => {
    const f = (object: string, line = '5', code = 'repo.secret', agent = 'h1') => ({ agent, code, object, params: { line } })
    expect(secretPlace(f('app/compose.yaml'))).toEqual({ host: 'h1', stack: 'app', path: 'compose.yaml', line: 5 })
    expect(secretPlace(f('app/docker-compose.YML', '12'))).toEqual({ host: 'h1', stack: 'app', path: 'docker-compose.YML', line: 12 })
    // A configuration file in a folder of the stack too (D-165).
    expect(secretPlace(f('app/conf/app.yml', '3'))).toEqual({ host: 'h1', stack: 'app', path: 'conf/app.yml', line: 3 })
    // Only a YAML file in the folder of a stack of a host, with a line.
    for (const x of [f('app/conf/.env'), f('app//app.yml'), f('app/../app.yml'), f('app/app.conf'), f('compose.yaml'), f('app/compose.yaml', '0'), f('app/compose.yaml', 'x'),
      f('app/compose.yaml', '5', 'repo.unchecked'), f('app/compose.yaml', '5', 'repo.secret', ''), f('/compose.yaml')]) {
      expect(secretPlace(x), JSON.stringify(x)).toBeUndefined()
    }
  })
})

describe('unsureCompose', () => {
  const f = (path: string, kind: StackFile['kind'], extra: Partial<StackFile> = {}): StackFile => ({ path, kind, size: 1, state: 'only-host', ...extra })
  it('asks only about a file named like YAML and like a password that is not known as a Compose file', () => {
    expect(unsureCompose(f('credentials.yaml', 'secret'))).toBe(true)
    expect(unsureCompose(f('deploy/Passwords.YML', 'secret'))).toBe(true)
    expect(unsureCompose(f('credentials.yaml', 'secret', { compose: true }))).toBe(false)
    expect(unsureCompose(f('credentials.yaml', 'secret', { state: 'ignored' }))).toBe(false)
    expect(unsureCompose(f('.env', 'secret'))).toBe(false)
    expect(unsureCompose(f('compose.yaml', 'compose'))).toBe(false)
    expect(isYAML('a.yml')).toBe(true)
    expect(isYAML('a.yaml.bak')).toBe(false)
  })
})

describe('stackOf', () => {
  const stack = (name: string, dir?: string): Stack => ({ name, state: 'in-sync', dir, containers: 1, running: 1 })
  const labels = (project: string, dir?: string) => ({
    'com.docker.compose.project': project, ...(dir ? { 'com.docker.compose.project.working_dir': dir } : {}),
  })
  const stacks = [stack('shop', '/opt/docker/shop'), stack('b', '/opt/docker/b'), stack('loose'), stack('elsewhere', '/srv/elsewhere')]
  it('goes by the folder, not by the name of the project', () => {
    expect(stackOf(stacks, labels('shop-prod', '/opt/docker/shop'))).toBe('shop')
    expect(stackOf(stacks, labels('b', '/opt/docker/shop/'))).toBe('shop')
    expect(stackOf(stacks, labels('x', '/opt/docker/./b'))).toBe('b')
    expect(stackOf(stacks, labels('elsewhere', '/srv/elsewhere'))).toBe('elsewhere')
  })
  it('goes by the name of the project only without a folder, and knows no other', () => {
    expect(stackOf(stacks, labels('loose'))).toBe('loose')
    expect(stackOf(stacks, labels('shop'))).toBe('')
    expect(stackOf(stacks, labels('shop', '/opt/docker/other'))).toBe('')
    expect(stackOf(stacks, {})).toBe('')
    expect(stackOf(stacks, undefined)).toBe('')
  })
  it('cleans a folder as Go does', () => {
    expect(cleanDir('/a//b/../c/.')).toBe('/a/c')
    expect(cleanDir('/')).toBe('/')
    expect(cleanDir('rel/dir')).toBe('')
  })
})
