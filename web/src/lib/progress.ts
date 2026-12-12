import { api, progressPath } from './api'

/*
 * Remembers where each album was left, so it can be carried on from. What
 * counts is a file that has stayed on screen while looking through the album
 * (in the viewer, or in the strip), never the grid scrolling by; the album
 * page decides that and calls markProgress.
 *
 * Only the latest file of an album matters, so marks are kept per album and
 * sent a few seconds later at most. Whatever is left when the page is hidden
 * goes with a beacon, which outlives the page.
 */

const queue = new Map<string, string>() // album -> media
const sending = new Set<Promise<unknown>>()
let timer = 0

export function markProgress(album: string, media: string) {
  queue.set(album, media)
  if (!timer) timer = window.setTimeout(flush, 3000)
}

/** Forgets where album was left: starting over. */
export function forgetProgress(album: string): Promise<void> {
  queue.delete(album)
  return track(api.clearProgress(album))
}

/**
 * Sends what is waiting, and resolves once everything sent so far has
 * landed: before asking the server where albums were left.
 */
export async function progressSent() {
  flush()
  await Promise.allSettled([...sending])
}

function track<T>(sent: Promise<T>): Promise<T> {
  sending.add(sent)
  sent.then(
    () => sending.delete(sent),
    () => sending.delete(sent),
  )
  return sent
}

function take(): [string, string][] {
  window.clearTimeout(timer)
  timer = 0
  const marks = [...queue]
  queue.clear()
  return marks
}

function flush() {
  for (const [album, media] of take()) {
    // Tried again with the next mark, unless a newer one has taken its place.
    track(api.setProgress(album, media)).catch(() => queue.has(album) || queue.set(album, media))
  }
}

function leave() {
  for (const [album, media] of take()) {
    // A string goes as text/plain, which every browser lets a beacon carry.
    const body = JSON.stringify({ media })
    if (!navigator.sendBeacon?.(progressPath(album), body)) void api.setProgress(album, media).catch(() => {})
  }
}

document.addEventListener('visibilitychange', () => document.hidden && leave())
window.addEventListener('pagehide', leave)
