import type { Album } from './api'

/** The ways this page can show an album without a plugin. */
export type BuiltinDisplay = 'grid' | 'reader'

/**
 * How to show an album with what this page has: the album's own display when
 * it is built in, else the send mode's default (Order reads as a comic). An
 * album that names a plugin renderer this page lacks lands here too.
 */
export function shownAs(a: Pick<Album, 'display' | 'mode'>): BuiltinDisplay {
  if (a.display === 'grid' || a.display === 'reader') return a.display
  return a.mode === 'Order' ? 'reader' : 'grid'
}
