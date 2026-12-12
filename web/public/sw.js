// Keeps pictures on the device. URLs carry the file's version, so a stored
// copy never goes stale; each store just has a size limit, oldest out first.
// Everything else (pages, the API, video) goes straight to the network.
const STORES = {
  thumb: { name: 'thumbs-v1', max: 1500 },
  view: { name: 'views-v1', max: 250 },
}
const MAX_BYTES = 4 * 1024 * 1024 // a 20 MB GIF is not worth 20 MB of a phone

self.addEventListener('install', () => self.skipWaiting())
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()))

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url)
  const variant = /^\/media\/[^/]+\/(thumb|view)$/.exec(url.pathname)?.[1]
  if (!variant || url.origin !== location.origin || !url.searchParams.has('v')) return
  if (e.request.method !== 'GET' || e.request.headers.has('range')) return
  e.respondWith(serve(e, STORES[variant]))
})

async function serve(e, { name, max }) {
  const cache = await caches.open(name)
  const hit = await cache.match(e.request)
  if (hit) return hit
  const res = await fetch(e.request)
  const size = Number(res.headers.get('content-length') || Infinity)
  if (res.status === 200 && size <= MAX_BYTES) {
    e.waitUntil(keep(cache, name, e.request, res.clone(), max))
  }
  return res
}

let puts = 0
async function keep(cache, name, request, response, max) {
  try {
    await cache.put(request, response)
    if (++puts % 20) return // listing the whole store on every picture is slow
    const keys = await cache.keys()
    await Promise.all(keys.slice(0, Math.max(0, keys.length - max)).map((k) => cache.delete(k)))
  } catch {
    await caches.delete(name) // out of space: start over
  }
}

// --- notifications ------------------------------------------------------------------
// The server writes the words, in the language the device asked for.

self.addEventListener('push', (e) => {
  let m = {}
  try {
    m = e.data?.json() ?? {}
  } catch {
    // Not ours to read; still say something, as browsers require.
  }
  e.waitUntil(
    self.registration.showNotification(m.title || 'SendMemes', {
      body: m.body || '',
      icon: '/icon-180.png',
      data: { url: typeof m.url === 'string' && m.url.startsWith('/') ? m.url : '/' },
    }),
  )
})

self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  const url = e.notification.data?.url || '/'
  e.waitUntil(
    (async () => {
      const open = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
      const app = open.find((c) => new URL(c.url).origin === location.origin)
      if (!app) return self.clients.openWindow(url)
      await app.focus()
      app.postMessage({ open: url }) // the app routes there without reloading
    })(),
  )
})

// The browser replaced the subscription: hand the new one to the server, which
// carries over what the old one asked for.
self.addEventListener('pushsubscriptionchange', (e) => {
  e.waitUntil(
    (async () => {
      const old = e.oldSubscription
      const sub = e.newSubscription ?? (await self.registration.pushManager.subscribe(old?.options ?? { userVisibleOnly: true }))
      const { endpoint, keys } = sub.toJSON()
      await fetch('/api/push', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ endpoint, keys, replaces: old?.endpoint ?? '' }),
      })
    })(),
  )
})
