// Service worker of rosdock (prompt 9): it makes the UI installable and has no offline
// function. Every request goes to the network first. Only the shell, the icons and the files
// under /assets/ (their names carry a content hash) are kept, as a fallback when the network
// fails. Nothing under /api/ or /agent/ is ever cached or even touched.
const CACHE = 'rosdock-shell-v1'

self.addEventListener('install', () => {
  void self.skipWaiting()
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  )
})

function cacheable(url) {
  return (
    url.origin === self.location.origin &&
    !url.pathname.startsWith('/api/') &&
    !url.pathname.startsWith('/agent/') &&
    url.pathname !== '/healthz'
  )
}

self.addEventListener('fetch', (event) => {
  const req = event.request
  const url = new URL(req.url)
  if (req.method !== 'GET' || !cacheable(url)) {
    return
  }
  // Pages of the UI are all the same shell (D-42); one cache entry serves them all.
  const key = req.mode === 'navigate' ? '/' : req
  event.respondWith(
    fetch(req)
      .then((resp) => {
        if (resp.ok && resp.type === 'basic') {
          const copy = resp.clone()
          void caches.open(CACHE).then((c) => c.put(key, copy))
        }
        return resp
      })
      .catch(() => caches.match(key).then((hit) => hit ?? Response.error())),
  )
})
