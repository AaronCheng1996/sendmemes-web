import { api } from './api'

/*
 * Tells the server which files have been on screen, so the feed can put what
 * someone has not seen yet first. Sightings are batched: a request every few
 * seconds at most, and whatever is left when the page is hidden goes with a
 * beacon, which outlives the page.
 */

/** How long a file has to stay on screen to count as seen. */
export const SEEN_AFTER_MS = 1200

const queue = new Set<string>() // in the order seen, the most recent last
let timer = 0

export function markSeen(id: string) {
  queue.delete(id)
  queue.add(id)
  if (queue.size >= 20) flush()
  else if (!timer) timer = window.setTimeout(flush, 5000)
}

function take(): string[] {
  window.clearTimeout(timer)
  timer = 0
  const ids = [...queue]
  queue.clear()
  return ids
}

function flush() {
  const ids = take()
  if (ids.length) api.seen(ids).catch(() => ids.forEach((id) => queue.add(id)))
}

function leave() {
  const ids = take()
  if (!ids.length) return
  const body = new Blob([JSON.stringify({ ids })], { type: 'application/json' })
  if (!navigator.sendBeacon?.('/api/seen', body)) void api.seen(ids).catch(() => {})
}

document.addEventListener('visibilitychange', () => document.hidden && leave())
window.addEventListener('pagehide', leave)

/**
 * Calls then(id) once id() has returned the same id for SEEN_AFTER_MS. Call
 * the result whenever id() may have changed.
 */
export function dwellTimer(id: () => string | undefined, then: (id: string) => void) {
  let pending = 0
  let current: string | undefined
  return () => {
    const next = id()
    if (next === current) return
    current = next
    window.clearTimeout(pending)
    if (next) pending = window.setTimeout(() => then(next), SEEN_AFTER_MS)
  }
}

/**
 * Marks whatever id() returns as seen once it has been the same for
 * SEEN_AFTER_MS. Call the result whenever id() may have changed.
 */
export const seenTimer = (id: () => string | undefined) => dwellTimer(id, markSeen)
