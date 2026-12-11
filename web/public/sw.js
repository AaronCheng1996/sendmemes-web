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
