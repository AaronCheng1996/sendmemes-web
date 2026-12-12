import { ref, watch } from 'vue'

import { api } from './api'
import { lang, t } from './i18n'
import { prefs } from './prefs'

/*
 * Notifications of new albums on this device. The browser's subscription is
 * what counts: the server keeps what devices give it, and each time the app
 * opens it is told again, so a server that lost push.json, or a language
 * changed since, puts itself right.
 */

export type PushState =
  | 'checking'
  | 'insecure' // opened over plain http: browsers allow push only over https
  | 'install' // an iPhone or iPad, not opened from the Home Screen
  | 'unsupported'
  | 'server-off'
  | 'denied'
  | 'off'
  | 'on'

export const pushState = ref<PushState>('checking')

const isIOS = /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
const standalone = () =>
  matchMedia('(display-mode: standalone)').matches || (navigator as Navigator & { standalone?: boolean }).standalone === true
const supported = () => window.isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window

function keyBytes(key: string): Uint8Array<ArrayBuffer> {
  const b64 = key.replace(/-/g, '+').replace(/_/g, '/')
  const raw = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4))
  return Uint8Array.from(raw, (c) => c.charCodeAt(0))
}

function sameKey(sub: PushSubscription, key: string) {
  const had = sub.options.applicationServerKey
  if (!had) return false
  const a = new Uint8Array(had)
  const b = keyBytes(key)
  return a.length === b.length && a.every((x, i) => x === b[i])
}

/** The service worker, or undefined if there is none (a dev build has none). */
async function registration(): Promise<ServiceWorkerRegistration | undefined> {
  if (!supported()) return undefined
  const none = new Promise<undefined>((resolve) => setTimeout(resolve, 4000))
  return Promise.race([navigator.serviceWorker.ready, none])
}

const subscription = async () => (await registration())?.pushManager.getSubscription() ?? null

function tell(sub: PushSubscription) {
  const { keys } = sub.toJSON()
  return api.subscribe({
    endpoint: sub.endpoint,
    keys: { p256dh: keys?.p256dh ?? '', auth: keys?.auth ?? '' },
    nsfw: prefs.pushNSFW.value,
    lang: lang.value,
  })
}

let serverKey = ''

/** Works out where this device stands, and reminds the server of it. */
export async function checkPush(): Promise<void> {
  if (!window.isSecureContext) return void (pushState.value = 'insecure')
  if (!supported()) return void (pushState.value = isIOS && !standalone() ? 'install' : 'unsupported')
  try {
    serverKey = (await api.pushKey()).key
    if (!serverKey) return void (pushState.value = 'server-off')
    if (Notification.permission === 'denied') return void (pushState.value = 'denied')
    const reg = await registration()
    if (!reg) return void (pushState.value = 'unsupported')
    let sub = await reg.pushManager.getSubscription()
    if (sub && !sameKey(sub, serverKey)) {
      // The server has a new key, so the old subscription is useless.
      await sub.unsubscribe()
      sub = null
      if (Notification.permission === 'granted') sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(serverKey) })
    }
    if (!sub || Notification.permission !== 'granted') return void (pushState.value = 'off')
    await tell(sub)
    pushState.value = 'on'
  } catch {
    if (pushState.value === 'checking') pushState.value = 'off'
  }
}

export async function enablePush(): Promise<void> {
  const permission = await Notification.requestPermission()
  if (permission !== 'granted') {
    pushState.value = permission === 'denied' ? 'denied' : 'off'
    return
  }
  const reg = await registration()
  if (!reg) throw new Error(t('This browser cannot show notifications from the site.'))
  const sub = (await reg.pushManager.getSubscription()) ?? (await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(serverKey) }))
  try {
    await tell(sub)
  } catch (err) {
    await sub.unsubscribe()
    throw err
  }
  pushState.value = 'on'
}

export async function disablePush(): Promise<void> {
  const sub = await subscription()
  if (sub) {
    await api.unsubscribe(sub.endpoint).catch(() => {})
    await sub.unsubscribe()
  }
  pushState.value = 'off'
}

/** Tells the server what this device now asks for. */
export async function updatePush(): Promise<void> {
  if (pushState.value !== 'on') return
  const sub = await subscription()
  if (sub) await tell(sub)
}

export async function testPush(): Promise<void> {
  const sub = await subscription()
  if (!sub) throw new Error(t('This device is not subscribed any more. Turn notifications on again.'))
  await api.testPush(sub.endpoint)
}

/** On signing out: whoever uses the device next starts with notifications off. */
export async function dropPush(): Promise<void> {
  try {
    await (await subscription())?.unsubscribe()
  } catch {
    // Nothing to drop, or the browser will not say: the server forgets the
    // device with the session anyway.
  }
}

watch(lang, () => void updatePush().catch(() => {}))
