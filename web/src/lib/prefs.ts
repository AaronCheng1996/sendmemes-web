import { ref, watch, type Ref } from 'vue'

import type { Sort } from './api'
import type { LangChoice } from './i18n'

/** A ref that remembers its value on this device. */
function stored<T>(key: string, fallback: T): Ref<T> {
  const name = `sendmemes.${key}`
  let value = fallback
  try {
    const raw = localStorage.getItem(name)
    if (raw !== null) value = JSON.parse(raw) as T
  } catch {
    // Unreadable or unavailable storage: start from the fallback.
  }
  const r = ref(value) as Ref<T>
  watch(
    r,
    (v) => {
      try {
        localStorage.setItem(name, JSON.stringify(v))
      } catch {
        // Storage full or blocked: keep working in memory.
      }
    },
    { deep: true },
  )
  return r
}

/** Seconds a slideshow stays on a picture. */
export const SLIDE_SECONDS = [3, 6, 10, 15] as const

export const prefs = {
  /** 'auto' follows the device. */
  lang: stored<LangChoice>('lang', 'auto'),
  sort: stored<Sort>('sort', 'recent'),
  muted: stored('muted', true),
  /** Move to the next slide by itself. */
  auto: stored('auto', false),
  /** Where the feed was left off, so reopening it the same day carries on. */
  feed: stored('feed', { date: '', index: 0 }),
  nsfwFeed: stored('nsfw-feed', { date: '', index: 0 }),
  /** Notifications on this device also count new NSFW files. */
  pushNSFW: stored('push-nsfw', false),
  /** One of SLIDE_SECONDS. */
  slideSeconds: stored<number>('slide-seconds', 6),
  slideShuffle: stored('slide-shuffle', false),
  slideLoop: stored('slide-loop', false),
}
