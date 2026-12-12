<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, useTemplateRef, watch } from 'vue'

import { mediaUrl, type Media } from '../lib/api'
import { isSaved, toggleSaved } from '../lib/account'
import { t } from '../lib/i18n'
import { seenTimer } from '../lib/seen'
import { bytes, download, isGif, isLong, share } from '../lib/ui'
import AppIcon from './AppIcon.vue'

/*
 * Full-screen viewer: swipe sideways to page, swipe down to close, pinch or
 * double-tap to zoom, tap to hide the controls. A strip too tall to read when
 * fitted to the screen scrolls at full width instead. Only the current slide
 * and its neighbors are in the DOM, however large the album.
 *
 * touch-action: none hands every touch to us, and the state machine below
 * decides what it meant.
 */

const props = defineProps<{ items: Media[]; index: number; showAlbum?: boolean }>()
const emit = defineEmits<{ close: []; move: [number] }>()

const root = useTemplateRef<HTMLElement>('root')
const chrome = ref(true)
const size = reactive({ w: window.innerWidth, h: window.innerHeight })

const drag = reactive({ x: 0, y: 0 })
const animating = ref(false)
const zoom = reactive({ s: 1, x: 0, y: 0 })
const zoomAnimating = ref(false)

const current = computed(() => props.items[props.index])
const slots = computed(() =>
  [-1, 0, 1].flatMap((offset) => {
    const item = props.items[props.index + offset]
    return item ? [{ offset, item }] : []
  }),
)

const loaded = reactive(new Set<string>())
const long = reactive(new Set<string>())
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
  return el.tagName === 'VIDEO' && e.clientY > el.getBoundingClientRect().bottom - 96
}

function onDown(e: PointerEvent) {
  if (animating.value || e.button !== 0 || inVideoControls(e)) return
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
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
  } else if ((was === 'pending' || (was === 'pan' && quick)) && !onVideo) onTap(e.clientX, e.clientY)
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
  tapTimer = window.setTimeout(() => (chrome.value = !chrome.value), 300)
}

// --- life cycle -----------------------------------------------------------------

const open = ref(true)
const noteSeen = seenTimer(() => (open.value ? current.value?.id : undefined))
watch(current, noteSeen, { immediate: true })

watch(
  () => props.index,
  async () => {
    resetZoom()
    await nextTick()
    root.value?.querySelectorAll('video').forEach((v) => v.closest('.lb__slide--current') || v.pause())
  },
)

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') emit('close')
  else if (e.key === 'ArrowRight') page(1)
  else if (e.key === 'ArrowLeft') page(-1)
}

function onResize() {
  Object.assign(size, { w: window.innerWidth, h: window.innerHeight })
  resetZoom()
}

onMounted(() => {
  document.documentElement.style.overflow = 'hidden'
  window.addEventListener('keydown', onKey)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  open.value = false
  noteSeen() // closed before it counted
  document.documentElement.style.overflow = ''
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('resize', onResize)
  window.clearTimeout(tapTimer)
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
        <video v-if="item.kind === 'video'" class="lb__media" :src="mediaUrl(item, 'orig')" :poster="mediaUrl(item, 'thumb')" :autoplay="offset === 0" controls playsinline preload="metadata" />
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

    <Transition name="fade">
      <header v-show="chrome" class="lb__top" @pointerdown.stop>
        <button class="iconbtn" :aria-label="t('Close')" @click="emit('close')"><AppIcon name="close" /></button>
        <span v-if="items.length > 1">{{ index + 1 }} / {{ items.length }}</span>
      </header>
    </Transition>

    <Transition name="fade">
      <footer v-if="current && chrome" class="lb__bottom" @pointerdown.stop>
        <div class="lb__info">
          <RouterLink v-if="showAlbum" class="lb__album" :to="`/album/${current.album_id}`">{{ current.album_name }}</RouterLink>
          <div>{{ current.name }}</div>
          <small>{{ isGif(current) ? 'GIF · ' : '' }}{{ bytes(current.size) }}</small>
        </div>
        <button class="iconbtn" :class="{ lb__saved: isSaved(current) }" :aria-pressed="isSaved(current)" :aria-label="t('Like')" @click="toggleSaved(current)"><AppIcon name="heart" :filled="isSaved(current)" /></button>
        <button class="iconbtn" :aria-label="t('Share')" @click="share(current)"><AppIcon name="share" /></button>
        <button class="iconbtn" :aria-label="t('Download')" @click="download(current)"><AppIcon name="download" /></button>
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
</style>
