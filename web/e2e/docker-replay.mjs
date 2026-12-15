// A replaying Docker daemon for the end-to-end tests (prompt 10): it answers on the Unix
// socket DOCKER_SOCKET like the Docker of the recording in
// internal/dockerapi/dockertest/lxc-proxy (see its README.md): the sample stack with a
// Traefik in front, so that the own host of the test server has real data with routes. GET of the recorded objects only, 404 for everything else, the
// event stream stays open. The placeholder of the made-up secret becomes the canary of the
// tests. DOCKER_REPLAY_PORT answers /healthz once the socket listens.
import http from 'node:http'
import { readdirSync, readFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const dir = process.env.DOCKER_RECORDING ?? fileURLToPath(new URL('../../internal/dockerapi/dockertest/lxc-proxy', import.meta.url))
const socket = process.env.DOCKER_SOCKET
const healthPort = Number(process.env.DOCKER_REPLAY_PORT)
const canary = 'c4n4ry-s3cr3t-9f1e'

const fixed = {
  'version.json': '/version', 'info.json': '/info', 'containers.json': '/containers/json', 'networks.json': '/networks',
  'volumes.json': '/volumes', 'images.json': '/images/json', 'system-df.json': '/system/df', 'events.jsonl': '/events',
}

const routes = new Map()
for (const name of readdirSync(dir)) {
  if (!/\.jsonl?$/.test(name)) {
    continue
  }
  const body = readFileSync(join(dir, name), 'utf8').replaceAll('@CANARY@', canary)
  if (fixed[name]) {
    routes.set(fixed[name], body)
    continue
  }
  const obj = JSON.parse(body)
  const id = obj.Id ?? obj.id
  if (name.startsWith('inspect-')) {
    routes.set(`/containers/${id}/json`, body)
    routes.set(`/containers/${name.slice('inspect-'.length, -'.json'.length)}/json`, body)
  } else if (name.startsWith('stats-oneshot-')) {
    routes.set(`/containers/${id}/stats?one-shot`, body)
  } else if (name.startsWith('stats-')) {
    routes.set(`/containers/${id}/stats`, body)
  }
}
const api = JSON.parse(routes.get('/version')).ApiVersion

const server = http.createServer((req, res) => {
  const url = new URL(req.url ?? '/', 'http://docker')
  let path = url.pathname.replace(/^\/v\d+\.\d+(?=\/)/, '')
  res.setHeader('Api-Version', api)
  res.setHeader('Ostype', 'linux')
  if (path === '/_ping' && (req.method === 'GET' || req.method === 'HEAD')) {
    res.end('OK')
    return
  }
  const oneShot = url.searchParams.get('one-shot')
  if (path.endsWith('/stats') && (oneShot === '1' || oneShot === 'true')) {
    path += '?one-shot'
  }
  const body = routes.get(path)
  res.setHeader('Content-Type', 'application/json')
  if (body === undefined || req.method !== 'GET') {
    res.writeHead(404)
    res.end('{"message":"no such object in the recording"}')
    return
  }
  if (path === '/events') {
    res.writeHead(200)
    res.write(body) // then nothing until the client goes
    return
  }
  res.end(body)
})

rmSync(socket, { force: true })
server.listen(socket, () => {
  http.createServer((_req, res) => res.end('ok')).listen(healthPort, '127.0.0.1')
})
