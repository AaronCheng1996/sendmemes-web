import { computed, ref, shallowRef } from 'vue'

import { api, type Me, type Media, type Room } from './api'
import { dropPush } from './push'
import { toast } from './ui'

/** Who is signed in: null for nobody, undefined until the server has said. */
export const me = shallowRef<Me | null>()

/**
 * The half of the library being looked at. It is deliberately not remembered:
 * opening the site always starts among the ordinary albums.
 */
const chosen = ref<Room>('')
export const canSwitchRoom = computed(() => !!me.value?.show_nsfw)
export const room = computed<Room>({
  get: () => (canSwitchRoom.value ? chosen.value : ''),
  set: (r) => (chosen.value = r),
})

const saved = ref(new Set<string>())

/** The library can be searched by the text in its pictures, which takes the bot. */
export const canSearchText = ref(false)

export async function loadMe() {
  const { user, text_search } = await api.session()
  me.value = user
  canSearchText.value = !!text_search
  saved.value = new Set(user?.saved)
  if (!canSwitchRoom.value) chosen.value = ''
}

let first: Promise<void> | undefined

/**
 * Resolves once it is known who is signed in. It never fails: if the server
 * cannot be reached, the page that needs it says so.
 */
export const ready = () => (first ??= loadMe().catch(() => {}))

// --- hearts -------------------------------------------------------------------

export const isSaved = (m: Media) => saved.value.has(m.id)

export function toggleSaved(m: Media) {
  const on = !isSaved(m)
  const set = (v: boolean) => (v ? saved.value.add(m.id) : saved.value.delete(m.id))
  set(on)
  const sent = on ? api.save(m.id) : api.unsave(m.id)
  sent.catch((err: Error) => {
    set(!on)
    toast(err.message)
  })
}

// --- leaving --------------------------------------------------------------------

/** Removes the pictures kept on this device. */
export async function forgetPictures() {
  if ('caches' in window) for (const name of await caches.keys()) await caches.delete(name)
}

export async function signOut() {
  await dropPush()
  await api.logout()
  await forgetPictures()
  window.location.replace('/login') // a full load, so nothing is left in memory
}
