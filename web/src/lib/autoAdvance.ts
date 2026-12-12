import { onBeforeUnmount, ref, watch } from 'vue'

/*
 * Moving on by itself: the feed's Auto mode and the album slideshow.
 *
 * Whenever what is on screen changes, or whether to count, or for how long,
 * the count starts again from zero. A wait of 0 leaves moving on to something
 * else, such as a video reaching its end.
 */
export function useAutoAdvance(o: {
  /** What is on screen; a new one starts the count again. */
  key: () => unknown
  /** Whether to count at all just now. */
  on: () => boolean
  /** How long to stay, in ms; 0 waits for something else. */
  wait: () => number
  next: () => void
}) {
  /** The length of the count running now, in ms; 0 when there is none. */
  const ms = ref(0)
  /** Goes up with every count started. A countdown bar keyed on it starts over with the count. */
  const run = ref(0)
  let timer = 0

  watch(
    [o.key, o.on, o.wait],
    () => {
      window.clearTimeout(timer)
      const wait = o.on() ? o.wait() : 0
      ms.value = wait
      if (!wait) return
      run.value++
      timer = window.setTimeout(() => {
        ms.value = 0
        o.next()
      }, wait)
    },
    { immediate: true },
  )
  onBeforeUnmount(() => window.clearTimeout(timer))
  return { ms, run }
}
