<script setup lang="ts">
import { computed, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, reactive, ref, shallowRef, useTemplateRef, watch } from 'vue'

import AppIcon from '../components/AppIcon.vue'
import MediaViewer from '../components/MediaViewer.vue'
import RoomSwitch from '../components/RoomSwitch.vue'
import { isSaved, room, toggleSaved } from '../lib/account'
import { api, mediaUrl, type Media } from '../lib/api'
import { shortDate, t } from '../lib/i18n'
import { prefs } from '../lib/prefs'
import { seenTimer } from '../lib/seen'
import { isGif, isLong, share, toast, useViewer } from '../lib/ui'

/*
 * The home page: one picture per screen, swiped vertically. It opens on
 * today's picks and, after a card marking their end, goes on at random for as
 * long as you keep swiping.
 */

const PAGE = 12
const AUTO_MS = 6000

/** null is the card after today's picks. */
type Slide = Media | null

const viewer = useViewer()
const slides = shallowRef<Slide[]>([])
const active = ref(0)
const date = ref('')
const daily = ref(0)
const loading = ref(false)
const error = ref('')
const scroller = useTemplateRef<HTMLElement>('scroller')

/** False while another page is in front of this one. */
const onScreen = ref(true)
const tabVisible = ref(!document.hidden)
const running = computed(() => onScreen.value && tabVisible.value && viewer.index.value < 0)

const current = computed(() => slides.value[active.value])
const inDaily = computed(() => active.value < daily.value)
const dateLabel = computed(() => (date.value ? shortDate(date.value) : ''))

// --- loading --------------------------------------------------------------------

let cursor = ''
let loadedOn = ''
let run = 0 // counts starts, so that answers from before the last one are dropped

const place = () => (room.value ? prefs.nsfwFeed : prefs.feed)

async function more(limit = PAGE) {
  if (loading.value) return
  const mine = run
  loading.value = true
  error.value = ''
  try {
    const page = await api.feed(room.value, cursor, limit)
    if (mine !== run) return
    const next: Slide[] = [...slides.value]
    for (const m of page.items) {
      next.push(m)
      if (next.length === page.daily) next.push(null)
    }
    cursor = page.next
    date.value = page.date
    daily.value = page.daily
    slides.value = next
  } catch (err) {
    if (mine === run) error.value = (err as Error).message
  } finally {
    if (mine === run) loading.value = false
  }
}

async function start() {
  const mine = ++run
  loading.value = false
  cursor = ''
  slides.value = []
  active.value = 0
  loadedOn = new Date().toDateString()
  const left = { ...place().value }
  await more()
  if (mine !== run) return
  // Carry on from where today's feed was left.
  if (left.date === date.value && left.index > 0) {
    if (left.index >= slides.value.length) await more(Math.min(200, left.index - slides.value.length + PAGE))
    active.value = Math.min(left.index, slides.value.length - 1)
  }
  await nextTick()
  align()
}

watch(room, () => void start())
watch(active, (i) => {
  if (slides.value.length) place().value = { date: date.value, index: i }
  if (i >= slides.value.length - 5 && cursor) void more()
})

// --- moving ---------------------------------------------------------------------

function onScroll() {
  const el = scroller.value
  if (el && onScreen.value && el.clientHeight) active.value = Math.round(el.scrollTop / el.clientHeight)
}

/** Puts the active slide back in place after a resize or a return to the page. */
function align() {
  const el = scroller.value
  if (el?.clientHeight) el.scrollTo({ top: active.value * el.clientHeight, behavior: 'instant' })
}

function go(step: 1 | -1) {
  const el = scroller.value
  if (el) el.scrollTo({ top: (active.value + step) * el.clientHeight, behavior: 'smooth' })
}

function onKey(e: KeyboardEvent) {
  if (!running.value || e.ctrlKey || e.metaKey || e.altKey) return
  if (e.key === 'ArrowDown' || e.key === 'j') go(1)
  else if (e.key === 'ArrowUp' || e.key === 'k') go(-1)
  else if (e.key === 'l' && current.value) toggleSaved(current.value)
  else if (e.key === 'm') prefs.muted.value = !prefs.muted.value
  else if (e.key === ' ' && current.value?.kind === 'video') paused.value = !paused.value
  else return
  e.preventDefault()
}

// --- video ----------------------------------------------------------------------

const videos = new Map<number, HTMLVideoElement>()
const paused = ref(false)
const progress = ref(0)
const broken = reactive(new Set<string>())

function setVideo(i: number, el: unknown) {
  if (el instanceof HTMLVideoElement) videos.set(i, el)
  else videos.delete(i)
}

watch(active, () => {
  paused.value = false
  progress.value = 0
})

// What stays on screen a moment counts as seen, and tomorrow's feed puts it
// behind what has not been.
const noteSeen = seenTimer(() => (running.value ? current.value?.id : undefined))
watch([current, running], noteSeen)

async function play(v: HTMLVideoElement) {
  try {
    await v.play()
  } catch (err) {
    // Browsers refuse sound until the page has been touched.
    if ((err as Error).name === 'NotAllowedError' && !v.muted) prefs.muted.value = true
  }
}

watch(
  [active, running, paused, prefs.muted, slides],
  () => {
    for (const [i, v] of videos) {
      v.muted = prefs.muted.value
      if (i === active.value && running.value && !paused.value) void play(v)
      else v.pause()
      if (i !== active.value && v.currentTime) v.currentTime = 0
    }
  },
  { flush: 'post' },
)

function onTime(i: number, e: Event) {
  const v = e.target as HTMLVideoElement
  if (i === active.value && v.duration) progress.value = v.currentTime / v.duration
}

// --- moving by itself -------------------------------------------------------------

let autoTimer = 0
watch([active, running, prefs.auto, slides], () => {
  window.clearTimeout(autoTimer)
  const m = current.value
  const waits = m?.kind === 'video' && !broken.has(m.id) // until it ends
  if (prefs.auto.value && running.value && slides.value.length && !waits) {
    autoTimer = window.setTimeout(() => go(1), AUTO_MS)
  }
})

function toggleAuto() {
  prefs.auto.value = !prefs.auto.value
  toast(prefs.auto.value ? t('Moving on by itself') : t('Staying on each one'))
}

// --- tapping ----------------------------------------------------------------------

const longOnes = reactive(new Set<string>())
const burst = ref<{ x: number; y: number; key: number } | null>(null)
let tapTimer = 0
let burstTimer = 0

/** One tap opens a picture or pauses a video; two taps heart it. */
function onTap(e: MouseEvent, m: Media) {
  if (tapTimer) {
    window.clearTimeout(tapTimer)
    tapTimer = 0
    if (!isSaved(m)) toggleSaved(m)
    burst.value = { x: e.clientX, y: e.clientY, key: Date.now() }
    window.clearTimeout(burstTimer)
    burstTimer = window.setTimeout(() => (burst.value = null), 800)
    return
  }
  tapTimer = window.setTimeout(() => {
    tapTimer = 0
    if (m.kind === 'video') paused.value = !paused.value
    else viewer.open(0)
  }, 240)
}

function onLoad(e: Event, m: Media) {
  if (isLong(e.target as HTMLImageElement)) longOnes.add(m.id)
}

// --- life cycle -------------------------------------------------------------------

function onVisibility() {
  tabVisible.value = !document.hidden
  // Left open overnight: today has new picks.
  if (tabVisible.value && loadedOn && loadedOn !== new Date().toDateString()) void start()
}

const resize = new ResizeObserver(() => {
  if (onScreen.value) align()
})

onMounted(() => {
  void start()
  if (scroller.value) resize.observe(scroller.value)
  window.addEventListener('keydown', onKey)
  document.addEventListener('visibilitychange', onVisibility)
})
onActivated(async () => {
  await nextTick()
  align()
  onScreen.value = true
})
onDeactivated(() => (onScreen.value = false))
onBeforeUnmount(() => {
  resize.disconnect()
  window.clearTimeout(autoTimer)
  window.removeEventListener('keydown', onKey)
  document.removeEventListener('visibilitychange', onVisibility)
})
</script>

<template>
  <main class="feed">
    <div ref="scroller" class="feed__scroll" @scroll.passive="onScroll">
      <section v-for="(m, i) in slides" :key="i" class="slide" :aria-label="m?.album_name">
        <template v-if="Math.abs(i - active) <= 2">
          <div v-if="!m" class="done">
            <img src="/icon.svg" alt="" width="72" height="72" />
            <h2>{{ t("That's all of today's picks") }}</h2>
            <p>{{ t('New ones arrive tomorrow.') }}<br />{{ t('Keep swiping to wander through the whole collection.') }}</p>
            <RouterLink to="/albums" class="btn">{{ t('Browse albums') }}</RouterLink>
          </div>

          <template v-else>
            <img v-if="Math.abs(i - active) <= 1" class="slide__bg" :src="mediaUrl(m, 'thumb')" alt="" @error="($event.target as HTMLElement).hidden = true" />
            <div v-if="broken.has(m.id)" class="state slide__broken"><strong>{{ t("This file won't open") }}</strong>{{ t("Its format isn't supported, or it can't be fetched right now.") }}</div>
            <video
              v-else-if="m.kind === 'video'"
              :ref="(el) => setVideo(i, el)"
              class="slide__media"
              :src="Math.abs(i - active) <= 1 ? mediaUrl(m, 'orig') : undefined"
              :poster="mediaUrl(m, 'thumb')"
              :preload="i === active ? 'auto' : 'metadata'"
              :loop="!prefs.auto.value"
              :muted="prefs.muted.value"
              playsinline
              @click="onTap($event, m)"
              @timeupdate="onTime(i, $event)"
              @ended="i === active && go(1)"
              @error="broken.add(m.id)"
            />
            <img
              v-else
              class="slide__media"
              :src="mediaUrl(m, 'view')"
              :alt="m.name"
              decoding="async"
              draggable="false"
              @click="onTap($event, m)"
              @load="onLoad($event, m)"
              @error="broken.add(m.id)"
            />
            <AppIcon v-if="m.kind === 'video' && i === active && paused" class="slide__paused" name="play" :size="72" filled />
            <button v-if="longOnes.has(m.id)" class="slide__long" @click="viewer.open(0)"><AppIcon name="reader" :size="18" />{{ t('A long one. Tap to read it all') }}</button>

            <div class="slide__info">
              <RouterLink class="slide__album" :to="`/album/${m.album_id}`">{{ m.album_name }}</RouterLink>
              <div class="slide__name">
                <span v-if="isGif(m)" class="tag">GIF</span>
                {{ m.name }}
              </div>
            </div>
          </template>
        </template>
      </section>
    </div>

    <div v-if="!slides.length" class="state feed__state">
      <span v-if="loading" class="spinner" />
      <template v-else-if="error">
        <strong>{{ t("Couldn't load") }}</strong>{{ error }}
        <button class="btn" @click="start"><AppIcon name="refresh" :size="18" />{{ t('Try again') }}</button>
      </template>
      <template v-else>
        <strong>{{ t('Nothing here yet') }}</strong>{{ t('It will show up once the library has synced.') }}
        <button class="btn" @click="start">{{ t('Refresh') }}</button>
      </template>
    </div>

    <header class="feed__top">
      <template v-if="slides.length">
        <strong>{{ inDaily ? t("Today's picks") : t('At random') }}</strong>
        <span v-if="inDaily">{{ dateLabel }} · {{ active + 1 }} / {{ daily }}</span>
      </template>
      <RoomSwitch class="feed__room" />
    </header>
    <div v-if="slides.length && inDaily" class="feed__progress"><i :style="{ transform: `scaleX(${(active + 1) / daily})` }" /></div>

    <div v-if="current" class="rail">
      <button class="rail__btn" :class="{ 'rail__btn--on': isSaved(current) }" :aria-pressed="isSaved(current)" @click="toggleSaved(current)">
        <span><AppIcon name="heart" :size="28" :filled="isSaved(current)" /></span>{{ t('Like') }}
      </button>
      <RouterLink class="rail__btn" :to="`/album/${current.album_id}`">
        <span><AppIcon name="albums" :size="26" /></span>{{ t('Album') }}
      </RouterLink>
      <button class="rail__btn" @click="share(current)">
        <span><AppIcon name="share" :size="26" /></span>{{ t('Share') }}
      </button>
      <button v-if="current.kind === 'video'" class="rail__btn" @click="prefs.muted.value = !prefs.muted.value">
        <span><AppIcon :name="prefs.muted.value ? 'mute' : 'volume'" :size="26" /></span>{{ prefs.muted.value ? t('Muted') : t('Sound') }}
      </button>
      <button class="rail__btn" :class="{ 'rail__btn--auto': prefs.auto.value }" :aria-pressed="prefs.auto.value" @click="toggleAuto">
        <span><AppIcon name="auto" :size="24" :filled="prefs.auto.value" /></span>{{ t('Auto') }}
      </button>
    </div>

    <div v-if="slides.length" class="arrows">
      <button class="iconbtn" :aria-label="t('Previous')" :disabled="active === 0" @click="go(-1)"><AppIcon name="up" /></button>
      <button class="iconbtn" :aria-label="t('Next')" @click="go(1)"><AppIcon name="down" /></button>
    </div>

    <div v-if="current?.kind === 'video'" class="feed__time"><i :style="{ transform: `scaleX(${progress})` }" /></div>
    <div v-else-if="prefs.auto.value && running && slides.length" :key="active" class="feed__time"><i class="feed__count" :style="{ animationDuration: `${AUTO_MS}ms` }" /></div>

    <div v-if="burst" :key="burst.key" class="burst" :style="{ left: `${burst.x}px`, top: `${burst.y}px` }"><AppIcon name="heart" :size="110" filled /></div>

    <Teleport to="body">
      <MediaViewer v-if="viewer.index.value === 0 && current" :items="[current]" :index="0" @close="viewer.close" />
    </Teleport>
  </main>
</template>

<style scoped>
.feed {
  position: fixed;
  inset: 0 0 var(--nav-b) var(--nav-l);
  background: var(--black);
  color: var(--on-media);
  overflow: hidden;
}

.feed__scroll {
  height: 100%;
  overflow-y: scroll;
  overscroll-behavior: contain;
  scroll-snap-type: y mandatory;
  scrollbar-width: none;
}

.feed__scroll::-webkit-scrollbar {
  display: none;
}

.slide {
  position: relative;
  height: 100%;
  overflow: hidden;
  scroll-snap-align: start;
  scroll-snap-stop: always;
}

.slide__bg,
.slide__media {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}

.slide__bg {
  object-fit: cover;
  filter: blur(28px) brightness(0.4);
  transform: scale(1.15);
}

.slide__media {
  object-fit: contain;
  user-select: none;
  -webkit-user-select: none;
}

.slide__broken {
  position: absolute;
  inset: 0;
  align-content: center;
}

.slide__paused {
  position: absolute;
  inset: 0;
  margin: auto;
  opacity: 0.8;
  pointer-events: none;
}

.slide__long {
  position: absolute;
  top: calc(var(--safe-t) + 72px);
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

.slide__info {
  position: absolute;
  inset: auto 0 0;
  padding: var(--sp-6) 88px var(--sp-4) var(--sp-4);
  background: var(--scrim-b);
  pointer-events: none;
}

.slide__album {
  pointer-events: auto;
  font-size: var(--fs-lg);
  font-weight: 800;
}

.slide__name {
  overflow: hidden;
  font-size: var(--fs-sm);
  opacity: 0.75;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag {
  margin-right: var(--sp-1);
  padding: 0 5px;
  border: 1px solid currentColor;
  border-radius: 4px;
  font-size: var(--fs-xs);
  font-weight: 700;
}

.done {
  height: 100%;
  display: grid;
  place-content: center;
  justify-items: center;
  gap: var(--sp-4);
  padding: var(--sp-5);
  text-align: center;
  color: var(--text-soft);
  background: var(--bg);
}

.done h2 {
  font-size: var(--fs-xl);
  color: var(--text);
}

.feed__state {
  position: absolute;
  inset: 0;
  align-content: center;
}

.feed__top {
  position: absolute;
  inset: 0 0 auto;
  display: flex;
  align-items: baseline;
  gap: var(--sp-2);
  padding: calc(var(--safe-t) + var(--sp-3)) var(--sp-4) var(--sp-5);
  background: var(--scrim-t);
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
  pointer-events: none;
}

.feed__top strong {
  font-size: var(--fs-lg);
  font-weight: 800;
}

.feed__room {
  margin-left: auto;
  pointer-events: auto;
}

.feed__progress,
.feed__time {
  position: absolute;
  inset: 0 0 auto;
  height: 3px;
  background: var(--line-strong);
}

.feed__time {
  inset: auto 0 0;
  height: 2px;
}

.feed__progress i,
.feed__time i {
  display: block;
  height: 100%;
  background: var(--accent);
  transform-origin: left;
  transition: transform var(--med) var(--ease);
}

.feed__time i {
  background: var(--on-media);
  transition: none;
}

.feed__count {
  animation: count linear both;
}

@keyframes count {
  from {
    transform: scaleX(0);
  }
}

.rail {
  position: absolute;
  right: var(--sp-2);
  bottom: var(--sp-4);
  display: grid;
  gap: var(--sp-3);
}

.rail__btn {
  display: grid;
  justify-items: center;
  width: 60px;
  font-size: var(--fs-xs);
  font-weight: 600;
  text-shadow: 0 1px 3px rgb(0 0 0 / 0.7);
}

.rail__btn span {
  display: grid;
  place-items: center;
  width: var(--tap);
  height: var(--tap);
  border-radius: var(--r-pill);
  background: var(--chip-media);
  transition: transform var(--fast) var(--ease);
}

.rail__btn:active span {
  transform: scale(0.88);
}

.rail__btn--on span {
  color: var(--like);
}

.rail__btn--auto span {
  color: var(--accent);
}

.arrows {
  display: none;
}

@media (min-width: 900px) and (pointer: fine) {
  .arrows {
    position: absolute;
    top: 50%;
    right: 18px;
    display: grid;
    gap: var(--sp-2);
    transform: translateY(-100%);
  }

  .arrows .iconbtn {
    background: var(--chip-media);
  }

  .arrows .iconbtn:disabled {
    opacity: 0.3;
  }
}

.burst {
  position: fixed;
  margin: -55px 0 0 -55px;
  color: var(--like);
  pointer-events: none;
  animation: burst 0.8s var(--ease) both;
}

@keyframes burst {
  from {
    opacity: 0;
    transform: scale(0.3) rotate(-12deg);
  }
  25% {
    opacity: 1;
    transform: scale(1.1) rotate(-12deg);
  }
  to {
    opacity: 0;
    transform: translateY(-60px) scale(1) rotate(-12deg);
  }
}
</style>
