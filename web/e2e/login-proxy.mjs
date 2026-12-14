// A minimal login proxy for the tests of mode proxy: it listens on PROXY_PORT, drops any
// Remote-User header the browser sends, sets its own and forwards everything, streams too,
// to rosdock on UPSTREAM_PORT. A real proxy (Authentik, Authelia, oauth2-proxy) does the
// same after its own login. GET /proxy-sign-out stands for the proxy's sign-out page.
import http from 'node:http'

const listen = Number(process.env.PROXY_PORT)
const upstream = Number(process.env.UPSTREAM_PORT)
const user = process.env.PROXY_USER ?? 'alice'

http
  .createServer((req, res) => {
    if (req.method === 'GET' && req.url === '/proxy-sign-out') {
      res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' })
      res.end('signed out at the login proxy')
      return
    }
    const headers = { ...req.headers }
    delete headers['remote-user']
    headers['remote-user'] = user
    const up = http.request({ host: '127.0.0.1', port: upstream, method: req.method, path: req.url, headers }, (r) => {
      res.writeHead(r.statusCode ?? 502, r.headers)
      r.pipe(res)
    })
    up.on('error', () => {
      res.writeHead(502)
      res.end()
    })
    req.pipe(up)
  })
  .listen(listen, '127.0.0.1')
