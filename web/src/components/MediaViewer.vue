<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, useTemplateRef, watch } from 'vue'

import { mediaUrl, type Media } from '../lib/api'
import { isSaved, toggleSaved } from '../lib/account'
import { useAutoAdvance } from '../lib/autoAdvance'
import { t } from '../lib/i18n'
import { prefs, SLIDE_SECONDS } from '../lib/prefs'
import { actionsFor, runAction } from '../lib/plugins'
import { dwellTimer, markSeen } from '../lib/seen'
import { bytes, download, isGif, isLong, share } from '../lib/ui'
import AppIcon from './AppIcon.vue'
import TimeBar from './TimeBar.vue'

/*
 * Full-screen viewer: swipe sideways to page, swipe down to close, pinch or
 * double-tap to zoom, tap to hide the controls. A strip too tall to read when
 * fitted to the screen scrolls at full width instead. Only the current slide
 * and its neighbors are in the DOM, however large the album.
 *
 * It also plays the list as a slideshow: pictures stay prefs.slideSeconds,
 * videos play to their end, a tap pauses. Swiping keeps it playing from
 * wherever it lands.
 *
 * touch-action: none hands every touch to us, and the state machine below
 * decides what it meant.
 */

/** A picture found by searching carries the text read off it, shown with its details. */
const props = defineProps<{ items: (Media & { text?: string })[]; index: number; showAlbum?: boolean; play?: boolean }>()
const emit = defineEmits<{
  close: []
  move: [number]
  /**
   * A file has stayed on screen long enough to count as looked at. Not while
   * a shuffled slideshow plays: that has no place in the list to come back to.
   */
  seen: [Media]
}>()

const root = useTemplateRef<HTMLElement>('root')
const chrome = ref(!props.play)
const size = reactive({ w: window.innerWidth, h: window.innerHeight })

const drag = reactive({ x: 0, y: 0 })
const animating = ref(false)
const zoom = reactive({ s: 1, x: 0, y: 0 })
const zoomAnimating = ref(false)

const current = computed(() => props.items[props.index])
/** The text of a search hit is shown in full, rather than its first lines. */
const textOpen = ref(false)
const slots = computed(() =>
  [-1, 0, 1].flatMap((offset) => {
    const item = props.items[props.index + offset]
    return item ? [{ offset, item }] : []
  }),
)

const loaded = reactive(new Set<string>())
const long = reactive(new Set<string>())
const broken = reactive(new Set<string>())
const currentIsLong = computed(() => !!current.value && long.has(current.value.id))

function onLoad(e: Event, m: Media) {
  loaded.add(m.id)
  if (isLong(e.target as HTMLImageElement)) long.add(m.id)
}

const MOVE = 'transform var(--med) var(--ease)'
const trackStyle = computed(() => ({ transform: `translate3d(${drag.x}px, 0, 0)`, transition: animating.value ? MOVE : 'none' }))
const dismiss = computed(() => Math.min(1, Math.abs(drag.y) / (size.h * 0.6)))
const backdropStyle = computed(() => ({ opacity: 1 - dismiss.value * 0.9 }))
const zoomStyle = computed(() => ({
  transform: `translate3d(${zoom.x}px, ${zoom.y}px, 0) scale(${zoom.s})`,
  transition: zoomAnimating.value ? MOVE : 'none',
}))

function slideStyle(offset: number) {
  const base = `translate3d(${offset * 100}%, 0, 0)`
  if (offset !== 0) return { transform: base }
  return {
    transform: `${base} translate3d(0, ${drag.y}px, 0) scale(${1 - dismiss.value * 0.25})`,
    transition: animating.value ? MOVE : 'none',
  }
}

// --- zoom -----------------------------------------------------------------------

function resetZoom(animate = false) {
  zoomAnimating.value = animate
  Object.assign(zoom, { s: 1, x: 0, y: 0 })
}

/** Keeps a zoomed picture from being dragged off the screen. */
function clampPan() {
  const img = root.value?.querySelector<HTMLImageElement>('.lb__slide--current img.lb__media')
  const w = img?.naturalWidth || size.w
  const h = img?.naturalHeight || size.h
  const fit = Math.min(size.w / w, size.h / h)
  const limX = Math.max(0, (w * fit * zoom.s - size.w) / 2)
  const limY = Math.max(0, (h * fit * zoom.s - size.h) / 2)
  zoom.x = Math.max(-limX, Math.min(limX, zoom.x))
  zoom.y = Math.max(-limY, Math.min(limY, zoom.y))
}

/** Zooms to s, keeping the screen point (px, py) still. */
function zoomAt(s: number, px: number, py: number, from = { ...zoom }) {
  const cx = px - size.w / 2
  const cy = py - size.h / 2
  zoom.s = s
  zoom.x = cx - (s * (cx - from.x)) / from.s
  zoom.y = cy - (s * (cy - from.y)) / from.s
}

// --- gestures -------------------------------------------------------------------

type Point = { x: number; y: number }
let mode: 'idle' | 'pending' | 'swipeX' | 'swipeY' | 'pan' | 'pinch' = 'idle'
const pointers = new Map<number, Point>()
/** A finger is down, which holds the slideshow where it is. */
const held = ref(false)
let start = { x: 0, y: 0, t: 0 }
let panStart = { x: 0, y: 0 }
let pinch = { d: 1, mx: 0, my: 0, s: 1, x: 0, y: 0 }
let lastTap = { t: 0, x: 0, y: 0 }
let tapTimer = 0
let onVideo = false

const dist = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y)
const pair = () => [...pointers.values()] as [Point, Point]

/** The lower strip of a video is its own controls; leave those touches alone. */
function inVideoControls(e: PointerEvent) {
  const el = e.target as HTMLElement
  return el.tagName === 'VIDEO' && el.hasAttribute('controls') && e.clientY > el.getBoundingClientRect().bottom - 96
}

function onDown(e: PointerEvent) {
  if (animating.value || e.button !== 0 || inVideoControls(e)) return
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
  held.value = true
  root.value?.setPointerCapture(e.pointerId)
  zoomAnimating.value = false

  if (pointers.size === 2 && current.value?.kind === 'image' && !currentIsLong.value) {
    drag.x = drag.y = 0
    const [a, b] = pair()
    pinch = { d: dist(a, b) || 1, mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2, ...zoom }
    mode = 'pinch'
  } else if (pointers.size === 1) {
    start = { x: e.clientX, y: e.clientY, t: performance.now() }
    panStart = { x: zoom.x, y: zoom.y }
    onVideo = (e.target as HTMLElement).tagName === 'VIDEO'
    mode = zoom.s > 1.01 ? 'pan' : 'pending'
  }
}

function onMove(e: PointerEvent) {
  if (!pointers.has(e.pointerId)) return
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })

  if (mode === 'pinch' && pointers.size >= 2) {
    const [a, b] = pair()
    zoomAt(Math.max(0.8, Math.min(6, (pinch.s * dist(a, b)) / pinch.d)), pinch.mx, pinch.my, pinch)
    zoom.x += (a.x + b.x) / 2 - pinch.mx
    zoom.y += (a.y + b.y) / 2 - pinch.my
    return
  }
  const dx = e.clientX - start.x
  const dy = e.clientY - start.y
  if (mode === 'pan') {
    zoom.x = panStart.x + dx
    zoom.y = panStart.y + dy
    clampPan()
    return
  }
  if (mode === 'pending' && Math.hypot(dx, dy) > 8) {
    mode = Math.abs(dx) > Math.abs(dy) ? 'swipeX' : currentIsLong.value ? 'idle' : 'swipeY'
  }
  if (mode === 'swipeX') drag.x = props.items[props.index + (dx > 0 ? -1 : 1)] ? dx : dx / 3
  else if (mode === 'swipeY') drag.y = dy
}

function onUp(e: PointerEvent) {
  if (!pointers.delete(e.pointerId)) return
  held.value = pointers.size > 0

  if (mode === 'pinch') {
    if (pointers.size === 1) {
      // One finger lifted: go on panning with the other.
      const [p] = pair()
      start = { ...p, t: 0 } // too old to count as a tap
      panStart = { x: zoom.x, y: zoom.y }
      mode = 'pan'
    } else mode = 'idle'
    if (zoom.s < 1.05) resetZoom(true)
    else {
      zoomAnimating.value = true
      clampPan()
    }
    return
  }
  if (pointers.size > 0) return

  const was = mode
  mode = 'idle'
  if (e.type === 'pointercancel') return settle() // the browser took it over to scroll
  const dx = e.clientX - start.x
  const quick = performance.now() - start.t < 300 && Math.hypot(dx, e.clientY - start.y) < 8
  if (was === 'swipeX') {
    const fast = Math.abs(dx) / (performance.now() - start.t) > 0.5
    if (Math.abs(dx) > size.w * 0.18 || fast) page(dx < 0 ? 1 : -1)
    else settle()
  } else if (was === 'swipeY') {
    if (Math.abs(drag.y) > 110) emit('close')
    else settle()
  } else if ((was === 'pending' || (was === 'pan' && quick)) && (!onVideo || playing.value)) onTap(e.clientX, e.clientY)
}

function settle() {
  if (!drag.x && !drag.y) return
  animating.value = true
  drag.x = drag.y = 0
  window.setTimeout(() => (animating.value = false), 280)
}

function page(dir: 1 | -1) {
  if (animating.value) return
  if (!props.items[props.index + dir]) return settle()
  animating.value = true
  drag.x = -dir * size.w
  window.setTimeout(() => {
    animating.value = false
    drag.x = 0
    emit('move', props.index + dir)
  }, 280)
}

function onTap(x: number, y: number) {
  const now = performance.now()
  if (now - lastTap.t < 300 && dist(lastTap, { x, y }) < 40) {
    window.clearTimeout(tapTimer)
    lastTap.t = 0
    if (current.value?.kind !== 'image' || currentIsLong.value) return
    if (zoom.s > 1.01) return resetZoom(true)
    zoomAnimating.value = true
    zoomAt(2.5, x, y)
    clampPan()
    return
  }
  lastTap = { t: now, x, y }
  // In a slideshow a tap pauses it, and the controls come with the pause.
  tapTimer = window.setTimeout(() => (playing.value ? setPaused(!paused.value) : (chrome.value = !chrome.value)), 300)
}

// --- slideshow --------------------------------------------------------------------

const playing = ref(!!props.play)
const paused = ref(false)
const tabVisible = ref(!document.hidden)
/** The current video's position, from 0 to 1. */
const videoAt = ref(0)
/** The current video plays muted because the browser refused it sound. */
const soundBlocked = ref(false)
/** The slideshow came to the end, and going on starts it over. */
let ended = false

const seconds = computed(() => ((SLIDE_SECONDS as readonly number[]).includes(prefs.slideSeconds.value) ? prefs.slideSeconds.value : 6))
const playsOn = (m: Media | undefined) => m?.kind === 'video' && !broken.has(m.id)
/** Videos keep their own controls, except while a slideshow runs. */
const videoControls = computed(() => !playing.value || paused.value)

const advancing = useAutoAdvance({
  key: () => props.index,
  on: () => playing.value && !paused.value && tabVisible.value && !held.value && zoom.s <= 1.01,
  wait: () => (!current.value || playsOn(current.value) ? 0 : seconds.value * 1000), // a video goes on when it ends
  next: advance,
})

/** Where the slideshow goes next; -1 is nowhere, the end. */
const upcoming = ref(-1)
/** Shuffled: what this round has shown. */
let played = new Set<number>()

function plan() {
  const n = props.items.length
  const i = props.index
  if (!prefs.slideShuffle.value) {
    upcoming.value = i + 1 < n ? i + 1 : prefs.slideLoop.value && n > 1 ? 0 : -1
    return
  }
  played.add(i)
  const unplayed = () => [...Array(n).keys()].filter((j) => !played.has(j))
  let left = unplayed()
  if (!left.length && prefs.slideLoop.value && n > 1) {
    played = new Set([i])
    left = unplayed()
  }
  upcoming.value = left.length ? left[Math.floor(Math.random() * left.length)] : -1
}
watch([() => props.index, () => props.items.length, prefs.slideShuffle, prefs.slideLoop], plan, { immediate: true })

// The neighbors are in the DOM already, loading; a shuffled next one is not.
watch(
  [upcoming, playing],
  () => {
    const m = props.items[upcoming.value]
    if (playing.value && m?.kind === 'image' && Math.abs(upcoming.value - props.index) > 1) new Image().src = mediaUrl(m, 'view')
  },
  { immediate: true },
)

function advance() {
  const to = upcoming.value
  if (to < 0) {
    // Stay on the last one, with the controls, until told to go round again.
    ended = true
    setPaused(true)
  } else if (to === props.index + 1) page(1)
  else emit('move', to)
}

function setPaused(on: boolean) {
  if (!on && ended) {
    ended = false
    played = new Set()
    plan()
    const first = prefs.slideShuffle.value ? upcoming.value : 0
    if (first >= 0 && first !== props.index) emit('move', first)
  }
  paused.value = on
  chrome.value = on
}

function startShow() {
  played = new Set([props.index])
  ended = false
  playing.value = true
  setPaused(false)
  void enterFullscreen()
  // Opened playing, nothing changes for the watch below to see.
  void playVideo(currentVideo())
}

function stopShow() {
  playing.value = false
  paused.value = false
  chrome.value = true
  leaveFullscreen()
}

function toggleShuffle() {
  played = new Set()
  prefs.slideShuffle.value = !prefs.slideShuffle.value
}

function nextSeconds() {
  const at = SLIDE_SECONDS.indexOf(seconds.value as (typeof SLIDE_SECONDS)[number])
  prefs.slideSeconds.value = SLIDE_SECONDS[(at + 1) % SLIDE_SECONDS.length]
}

// --- slideshow: video -------------------------------------------------------------

const currentVideo = () => root.value?.querySelector<HTMLVideoElement>('.lb__slide--current video') ?? null

async function playVideo(v: HTMLVideoElement | null) {
  if (!v) return
  try {
    await v.play()
  } catch (err) {
    // Browsers may refuse sound until the page has been touched: play it
    // muted, and offer the sound.
    if ((err as Error).name !== 'NotAllowedError' || v.muted) return
    v.muted = true
    soundBlocked.value = true
    await v.play().catch(() => {})
  }
}

function unmute() {
  soundBlocked.value = false
  const v = currentVideo()
  if (!v) return
  v.muted = false // a tap, so now it is allowed
  void v.play().catch(() => {})
}

watch([playing, paused], () => {
  const v = currentVideo()
  if (!playing.value || !v) return
  if (paused.value) v.pause()
  else void playVideo(v)
})

function onTime(e: Event) {
  const v = e.target as HTMLVideoElement
  if (v.duration) videoAt.value = v.currentTime / v.duration
}

function onEnded() {
  if (playing.value && !paused.value) advance()
}

// --- slideshow: the screen ----------------------------------------------------------

type FullscreenRoot = HTMLElement & { webkitRequestFullscreen?: () => void }
type FullscreenDocument = Document & { webkitFullscreenElement?: Element | null; webkitExitFullscreen?: () => void }
const doc = document as FullscreenDocument
const fullscreenElement = () => document.fullscreenElement ?? doc.webkitFullscreenElement ?? null
let fullscreen = false

/**
 * Fills the screen, where the browser lets an element do that. An iPhone does
 * not; hiding the controls has to do there.
 */
async function enterFullscreen() {
  const el = root.value as FullscreenRoot | null
  if (!el || fullscreenElement()) return
  try {
    if (el.requestFullscreen) await el.requestFullscreen({ navigationUI: 'hide' })
    else el.webkitRequestFullscreen?.()
  } catch {
    // Refused, say without a recent tap: the slideshow plays all the same.
  }
}

function leaveFullscreen() {
  if (!root.value || fullscreenElement() !== root.value) return
  if (document.exitFullscreen) void document.exitFullscreen().catch(() => {})
  else doc.webkitExitFullscreen?.()
}

function onFullscreenChange() {
  const now = !!root.value && fullscreenElement() === root.value
  // Esc reaches the browser rather than the page in full screen: leaving full
  // screen ends the slideshow, as Esc does otherwise.
  if (fullscreen && !now && playing.value) stopShow()
  fullscreen = now
}

/** Keeps the screen on while a slideshow plays. */
let wakeLock: WakeLockSentinel | null = null
let wantAwake = false

async function stayAwake(on: boolean) {
  wantAwake = on
  if (!on) {
    void wakeLock?.release().catch(() => {})
    wakeLock = null
    return
  }
  if (wakeLock || !('wakeLock' in navigator) || document.hidden) return
  try {
    const lock = await navigator.wakeLock.request('screen')
    if (!wantAwake || wakeLock) return void lock.release().catch(() => {})
    wakeLock = lock
    lock.addEventListener('release', () => wakeLock === lock && (wakeLock = null))
  } catch {
    // Refused, on low battery say.
  }
}

const awake = computed(() => playing.value && !paused.value)
watch(awake, (on) => void stayAwake(on), { immediate: true })

function onVisibility() {
  tabVisible.value = !document.hidden
  // The browser lets go of the lock whenever the page is hidden.
  if (tabVisible.value && awake.value) void stayAwake(true)
}

// --- life cycle -----------------------------------------------------------------

const open = ref(true)
const noteSeen = dwellTimer(
  () => (open.value ? current.value?.id : undefined),
  (id) => {
    markSeen(id)
    const m = current.value
    if (m?.id === id && !(playing.value && prefs.slideShuffle.value)) emit('seen', m)
  },
)
watch(current, noteSeen, { immediate: true })

watch(
  () => props.index,
  async () => {
    resetZoom()
    videoAt.value = 0
    soundBlocked.value = false
    ended = false
    await nextTick()
    root.value?.querySelectorAll('video').forEach((v) => v.closest('.lb__slide--current') || v.pause())
    if (playing.value && !paused.value) void playVideo(currentVideo())
  },
)

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    if (playing.value) stopShow()
    else emit('close')
  } else if (e.key === 'ArrowRight') page(1)
  else if (e.key === 'ArrowLeft') page(-1)
  else if (e.key === ' ' && playing.value) {
    e.preventDefault() // nor scroll, nor press a focused button
    setPaused(!paused.value)
  }
}

function onResize() {
  Object.assign(size, { w: window.innerWidth, h: window.innerHeight })
  resetZoom()
}

onMounted(() => {
  document.documentElement.style.overflow = 'hidden'
  window.addEventListener('keydown', onKey)
  window.addEventListener('resize', onResize)
  document.addEventListener('visibilitychange', onVisibility)
  document.addEventListener('fullscreenchange', onFullscreenChange)
  document.addEventListener('webkitfullscreenchange', onFullscreenChange)
  if (props.play) startShow()
})
onBeforeUnmount(() => {
  open.value = false
  noteSeen() // closed before it counted
  document.documentElement.style.overflow = ''
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('resize', onResize)
  document.removeEventListener('visibilitychange', onVisibility)
  document.removeEventListener('fullscreenchange', onFullscreenChange)
  document.removeEventListener('webkitfullscreenchange', onFullscreenChange)
  window.clearTimeout(tapTimer)
  void stayAwake(false)
  leaveFullscreen()
})
</script>

<template>
  <div ref="root" class="lb" role="dialog" aria-modal="true" :aria-label="t('Viewer')" @pointerdown="onDown" @pointermove="onMove" @pointerup="onUp" @pointercancel="onUp">
    <div class="lb__backdrop" :style="backdropStyle" />

    <div class="lb__track" :style="trackStyle">
      <div
        v-for="{ offset, item } in slots"
        :key="item.id"
        class="lb__slide"
        :class="{ 'lb__slide--current': offset === 0, 'lb__slide--long': long.has(item.id) }"
        :style="slideStyle(offset)"
      >
        <video
          v-if="item.kind === 'video'"
          class="lb__media"
          :src="mediaUrl(item, 'orig')"
          :poster="mediaUrl(item, 'thumb')"
          :autoplay="offset === 0 && !(playing && paused)"
          :controls="videoControls"
          playsinline
          :preload="playing && items[upcoming]?.id === item.id ? 'auto' : 'metadata'"
          @timeupdate="offset === 0 && onTime($event)"
          @ended="offset === 0 && onEnded()"
          @error="broken.add(item.id)"
        />
        <template v-else>
          <img v-if="!loaded.has(item.id)" class="lb__thumb" :src="mediaUrl(item, 'thumb')" alt="" draggable="false" />
          <img
            class="lb__media"
            :src="mediaUrl(item, 'view')"
            :alt="item.name"
            draggable="false"
            :style="offset === 0 && !long.has(item.id) ? zoomStyle : undefined"
            @load="onLoad($event, item)"
          />
        </template>
      </div>
    </div>

    <template v-if="playing && !paused">
      <TimeBar v-if="playsOn(current)" class="lb__time" :value="videoAt" />
      <TimeBar v-else-if="advancing.ms.value" :key="advancing.run.value" class="lb__time" :ms="advancing.ms.value" />
    </template>

    <Transition name="fade">
      <header v-show="chrome" class="lb__top" @pointerdown.stop>
        <button class="iconbtn" :aria-label="t('Close')" @click="emit('close')"><AppIcon name="close" /></button>
        <span v-if="items.length > 1">{{ index + 1 }} / {{ items.length }}</span>
        <div v-if="playing" class="lb__show">
          <button class="lb__secs" :aria-label="t('Seconds per picture')" :title="t('Seconds per picture')" @click="nextSeconds">{{ t('{n} s', { n: seconds }) }}</button>
          <button class="iconbtn" :class="{ lb__on: prefs.slideShuffle.value }" :aria-pressed="prefs.slideShuffle.value" :aria-label="t('Shuffle')" :title="t('Shuffle')" @click="toggleShuffle">
            <AppIcon name="shuffle" />
          </button>
          <button class="iconbtn" :class="{ lb__on: prefs.slideLoop.value }" :aria-pressed="prefs.slideLoop.value" :aria-label="t('Loop')" :title="t('Loop')" @click="prefs.slideLoop.value = !prefs.slideLoop.value">
            <AppIcon name="loop" />
          </button>
          <button class="iconbtn" :aria-label="paused ? t('Play') : t('Pause')" :title="paused ? t('Play') : t('Pause')" @click="setPaused(!paused)">
            <AppIcon :name="paused ? 'play' : 'pause'" filled />
          </button>
        </div>
        <div v-else-if="items.length > 1" class="lb__show">
          <button class="iconbtn" :aria-label="t('Slideshow')" :title="t('Slideshow')" @click="startShow"><AppIcon name="play" /></button>
        </div>
      </header>
    </Transition>

    <button v-if="soundBlocked && current?.kind === 'video'" class="lb__unmute" @pointerdown.stop @click="unmute"><AppIcon name="mute" :size="20" />{{ t('Unmute') }}</button>

    <Transition name="fade">
      <footer v-if="current && chrome" class="lb__bottom" :class="{ 'lb__bottom--open': textOpen && current.text }" @pointerdown.stop>
        <div class="lb__info">
          <RouterLink v-if="showAlbum" class="lb__album" :to="`/album/${current.album_id}`">{{ current.album_name }}</RouterLink>
          <button v-if="current.text" class="lb__text" :class="{ 'lb__text--open': textOpen }" :aria-expanded="textOpen" @click="textOpen = !textOpen">{{ current.text }}</button>
          <div>{{ current.name }}</div>
          <small>{{ isGif(current) ? 'GIF · ' : '' }}{{ bytes(current.size) }}</small>
        </div>
        <button class="iconbtn" :class="{ lb__saved: isSaved(current) }" :aria-pressed="isSaved(current)" :aria-label="t('Like')" @click="toggleSaved(current)"><AppIcon name="heart" :filled="isSaved(current)" /></button>
        <button class="iconbtn" :aria-label="t('Share')" @click="share(current)"><AppIcon name="share" /></button>
        <button class="iconbtn" :aria-label="t('Download')" @click="download(current)"><AppIcon name="download" /></button>
        <button v-for="a in actionsFor(current)" :key="`${a.plugin}:${a.id}`" class="iconbtn" :aria-label="a.label" :title="a.label" @click="runAction(a, current)">
          <AppIcon :path="a.icon" name="sparkle" />
        </button>
      </footer>
    </Transition>

    <template v-if="chrome">
      <button v-if="index > 0" class="iconbtn lb__arrow lb__arrow--prev" :aria-label="t('Previous')" @pointerdown.stop @click="page(-1)"><AppIcon name="back" /></button>
      <button v-if="index < items.length - 1" class="iconbtn lb__arrow lb__arrow--next" :aria-label="t('Next')" @pointerdown.stop @click="page(1)"><AppIcon name="next" /></button>
    </template>
  </div>
</template>

<style scoped>
.lb {
  position: fixed;
  inset: 0;
  z-index: 100;
  overflow: hidden;
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
  color: var(--on-media);
}

.lb__backdrop,
.lb__track,
.lb__slide {
  position: absolute;
  inset: 0;
}

.lb__backdrop {
  background: var(--black);
}

.lb__track {
  will-change: transform;
}

.lb__slide {
  display: grid;
  place-items: center;
}

.lb__slide > * {
  grid-area: 1 / 1;
}

.lb__thumb,
.lb__media {
  width: 100%;
  height: 100%;
  object-fit: contain;
  -webkit-user-drag: none;
}

.lb__thumb {
  filter: blur(6px);
  opacity: 0.6;
}

.lb__slide--long {
  display: block;
  overflow-y: auto;
  touch-action: pan-y;
  overscroll-behavior: contain;
}

.lb__slide--long .lb__media {
  width: min(100%, 760px);
  height: auto;
  margin: 0 auto;
}

.lb__top,
.lb__bottom {
  position: absolute;
  inset-inline: 0;
  display: flex;
  align-items: center;
  gap: var(--sp-1);
}

/* Only the controls themselves take touches; a swipe that starts between them
   belongs to the picture underneath. */
.lb__top,
.lb__bottom {
  pointer-events: none;
}

.lb__top > *,
.lb__bottom :is(a, button) {
  pointer-events: auto;
}

.lb__top {
  top: 0;
  padding: calc(var(--safe-t) + var(--sp-1)) var(--sp-2) var(--sp-4);
  background: var(--scrim-t);
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.lb__bottom {
  bottom: 0;
  padding: var(--sp-6) var(--sp-2) calc(var(--safe-b) + var(--sp-2)) var(--sp-4);
  background: var(--scrim-b);
}

.lb__info {
  flex: 1;
  min-width: 0;
  font-size: var(--fs-sm);
}

.lb__info > * {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lb__info small {
  opacity: 0.7;
}

.lb__album {
  font-size: var(--fs-md);
  font-weight: 700;
}

/* The first lines only, until tapped. It has a backing of its own, since
   opened it reaches up over the picture, past the scrim. */
.lb__info > .lb__text {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 3;
  line-clamp: 3;
  max-width: 40em;
  margin: var(--sp-1) 0 var(--sp-2);
  padding: var(--sp-1) var(--sp-3);
  border-left: 3px solid var(--accent);
  border-radius: var(--r-sm);
  background: var(--chip-media);
  white-space: pre-line;
  overflow-wrap: anywhere;
  text-align: start;
  font-size: var(--fs-sm);
}

/* Opened, the text lifts the details far above where the scrim fades out. */
.lb__bottom--open {
  padding-top: var(--sp-3);
  background: var(--glass);
  backdrop-filter: blur(16px);
  -webkit-backdrop-filter: blur(16px);
}

.lb__info > .lb__text--open {
  display: block;
  max-height: 40vh;
  overflow-y: auto;
  overscroll-behavior: contain;
  touch-action: pan-y;
}

.lb__saved {
  color: var(--like);
}

.lb__arrow {
  display: none;
  position: absolute;
  top: calc(50% - var(--tap) / 2);
  background: var(--chip-media);
}

.lb__arrow--prev {
  left: var(--sp-4);
}

.lb__arrow--next {
  right: var(--sp-4);
}

@media (pointer: fine) {
  .lb__arrow {
    display: inline-grid;
  }
}

/* --- slideshow */

.lb__show {
  display: flex;
  align-items: center;
  gap: var(--sp-1);
  margin-left: auto;
}

.lb__secs {
  min-width: var(--tap);
  min-height: 32px;
  padding: 0 var(--sp-2);
  border-radius: var(--r-pill);
  background: var(--chip-media);
  font-size: var(--fs-sm);
  font-weight: 700;
}

.lb__on {
  color: var(--accent);
}

.lb__time {
  position: absolute;
  inset: var(--safe-t) 0 auto;
  pointer-events: none;
}

.lb__unmute {
  position: absolute;
  top: calc(var(--safe-t) + 64px);
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  min-height: var(--tap);
  padding: 0 var(--sp-4);
  border-radius: var(--r-pill);
  background: var(--accent);
  color: var(--on-accent);
  font-size: var(--fs-sm);
  font-weight: 700;
  white-space: nowrap;
}
</style>
