<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AppIcon from '../components/AppIcon.vue'
import MediaGrid from '../components/MediaGrid.vue'
import MediaViewer from '../components/MediaViewer.vue'
import PluginMount from '../components/PluginMount.vue'
import { albumFileUrl, api, mediaUrl, type AlbumDetail, type Media, type Progress } from '../lib/api'
import { ago, lang, t } from '../lib/i18n'
import { pluginsReady, rendererFor, slotsFor, type AlbumContext } from '../lib/plugins'
import { forgetProgress, markProgress, progressSent } from '../lib/progress'
import { dwellTimer } from '../lib/seen'
import { toast, useViewer } from '../lib/ui'
import { shownAs } from '../lib/display'

const route = useRoute()
const router = useRouter()
const viewer = useViewer()

const album = shallowRef<AlbumDetail | null>(null)
const error = ref('')
/** Comics open as a strip to scroll through; everything else as a grid. */
const reader = ref(false)
const kind = ref<'' | 'image' | 'video'>('')
/** Where this account left the album, kept up to date as it looks on. */
const progress = ref<Progress | null>(null)
/** The viewer opens as a slideshow. */
const playOnOpen = ref(false)
/** A plugin's renderer for this album, if one names or claims it. */
const renderer = shallowRef<ReturnType<typeof rendererFor>>(null)
/** The renderer is showing the album, rather than the grid or the strip. */
const usePlugin = ref(false)
/** What a plugin is handed, made once per album. */
const pluginCtx = shallowRef<AlbumContext | null>(null)

const items = computed(() => album.value?.media.filter((m) => !kind.value || m.kind === kind.value) ?? [])
const videos = computed(() => album.value?.media.filter((m) => m.kind === 'video').length ?? 0)

async function load() {
  error.value = ''
  try {
    await progressSent() // coming straight back should find it where it was just left
    const [a] = await Promise.all([api.album(String(route.params.id)), pluginsReady()])
    album.value = a
    progress.value = a.progress
    reader.value = shownAs(a) === 'reader'
    renderer.value = rendererFor(a)
    usePlugin.value = renderer.value !== null
    pluginCtx.value = {
      album: a,
      resume: a.progress,
      mediaUrl,
      open: (i) => {
        kind.value = '' // its index is in the whole album
        if (a.media[i]) viewer.open(i)
      },
      progress: record,
      files: a.files ?? [],
      readFile: (name) => api.albumFile(a.id, name),
      readJSON: async (name) => JSON.parse(await api.albumFile(a.id, name)),
      fileUrl: (name) => albumFileUrl(a.id, name),
      readBytes: (name, offset, length) => api.albumFileBytes(a.id, name, offset, length),
      annotations: async (kind) => (await api.albumAnnotations(a.id, kind)).items,
      lang: lang.value,
    }
  } catch (err) {
    error.value = (err as Error).message
  }
}
void load()

// A plugin shows every file, so the viewer it opens must count them all.
watch(usePlugin, (on) => on && (kind.value = ''))

function pluginFailed() {
  usePlugin.value = false
  toast(t("This album's plugin failed, so it is shown as usual."))
}

const heads = computed(() => (album.value ? slotsFor('album-head', album.value) : []))
const foots = computed(() => (album.value ? slotsFor('album-foot', album.value) : []))

function back() {
  if (window.history.state?.back) router.back()
  else void router.push('/albums')
}

async function surprise() {
  try {
    await router.replace(`/album/${(await api.randomAlbum(album.value?.nsfw ? 'nsfw' : '')).id}`)
  } catch (err) {
    toast((err as Error).message)
  }
}

// --- carrying on ------------------------------------------------------------------

/** Where to carry on from; not the last file, after which there is nothing left. */
const resumeAt = computed(() => {
  const p = progress.value
  return p && p.index < p.count - 1 ? p : null
})

/** Notes that the account is at m: in the viewer, or at the top of the strip. */
function record(m: Media) {
  const a = album.value
  const index = a?.media.findIndex((x) => x.id === m.id) ?? -1
  if (!a || index < 0) return
  markProgress(a.id, m.id)
  progress.value = { media: m.id, index, count: a.media.length, at: new Date().toISOString() }
}

/** The place of a file among those shown, dropping the filter if it hides the file. */
function place(media: string): number {
  if (kind.value && !items.value.some((m) => m.id === media)) kind.value = ''
  return Math.max(0, items.value.findIndex((m) => m.id === media))
}

/** Opens the viewer at i, or in the strip scrolls there. */
async function show(i: number, play = false) {
  if (!items.value[i]) return
  if (reader.value && !usePlugin.value && !play) {
    await nextTick() // the strip may still show a filter that place() has just dropped
    return scrollToItem(i)
  }
  playOnOpen.value = play
  viewer.open(i)
}
watch(viewer.index, (i) => i < 0 && (playOnOpen.value = false))

function carryOn() {
  if (resumeAt.value) void show(place(resumeAt.value.media))
}

function startOver() {
  const a = album.value
  if (!a) return
  progress.value = null
  forgetProgress(a.id).catch((err: Error) => toast(err.message))
  void show(0)
}

/** A slideshow from where the strip is, else from where it was left, else from the start. */
function play() {
  if (reader.value && !usePlugin.value && moved && top.value >= 0) void show(top.value, true)
  else void show(resumeAt.value ? place(resumeAt.value.media) : 0, true)
}

// --- the strip ----------------------------------------------------------------------

const bar = useTemplateRef<HTMLElement>('bar')
const strip = useTemplateRef<HTMLElement>('strip')
const stripEnd = useTemplateRef<HTMLElement>('stripEnd')
/** The item at the top of the strip, -1 while unknown. */
const top = ref(-1)
/**
 * The strip has been moved since it appeared. Where it first stands is only
 * where opening the album put it, which must not overwrite where it was left.
 */
let moved = false
let observers: IntersectionObserver[] = []

function watchStrip() {
  observers.forEach((o) => o.disconnect())
  observers = []
  top.value = -1
  const el = strip.value
  if (!el || !stripEnd.value) return
  const near = new Set<number>()
  let atEnd = false
  const update = () => {
    if (atEnd) top.value = items.value.length - 1
    else if (near.size) top.value = Math.min(...near)
  }
  // An item is current once it is in the upper part of the screen, a little
  // below the bar: the end of the one before peeking out from under it does
  // not count.
  const below = (bar.value?.offsetHeight ?? 56) + Math.round(window.innerHeight * 0.1)
  const band = new IntersectionObserver(
    (entries) => {
      for (const e of entries) {
        const i = Number((e.target as HTMLElement).dataset.i)
        if (e.isIntersecting) near.add(i)
        else near.delete(i)
      }
      update()
    },
    { rootMargin: `-${below}px 0px -60% 0px` },
  )
  // The end of the strip in sight: the last item has been read to its end.
  const end = new IntersectionObserver(
    (entries) => {
      atEnd = entries.some((e) => e.isIntersecting)
      update()
    },
    { rootMargin: '0px 0px -64px 0px' },
  )
  for (const child of el.children) band.observe(child)
  end.observe(stripEnd.value)
  observers = [band, end]
}

watch(reader, () => (moved = false))
watch(
  [reader, items],
  async () => {
    await nextTick()
    watchStrip()
  },
  { flush: 'post' },
)

const noteTop = dwellTimer(
  () => (reader.value && moved && viewer.index.value < 0 ? items.value[top.value]?.id : undefined),
  (id) => {
    const m = items.value.find((x) => x.id === id)
    if (m) record(m)
  },
)
watch(top, (i, was) => {
  if (was >= 0 && i !== was) moved = true
  noteTop()
})
watch(viewer.index, noteTop)

let unpin: (() => void) | undefined

/**
 * Scrolls the strip to item i. Pictures above it may still be loading and
 * push it down as they arrive, so it is put back after each, until the reader
 * takes over or a few seconds have passed.
 */
function scrollToItem(i: number) {
  unpin?.()
  moved = true
  const el = strip.value
  const target = el?.children[i] as HTMLElement | undefined
  if (!el || !target) return
  target.scrollIntoView({ block: 'start' })
  const onLoad = (e: Event) => Number((e.target as HTMLElement).dataset.i) < i && target.scrollIntoView({ block: 'start' })
  const inputs = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const
  const stop = () => {
    el.removeEventListener('load', onLoad, true)
    inputs.forEach((type) => window.removeEventListener(type, stop))
    window.clearTimeout(timer)
    unpin = undefined
  }
  const timer = window.setTimeout(stop, 4000)
  el.addEventListener('load', onLoad, true)
  inputs.forEach((type) => window.addEventListener(type, stop, { passive: true }))
  unpin = stop
}

onBeforeUnmount(() => {
  unpin?.()
  observers.forEach((o) => o.disconnect())
  void progressSent()
})
</script>

<template>
  <main class="page">
    <header ref="bar" class="topbar">
      <button class="iconbtn" :aria-label="t('Back')" @click="back"><AppIcon name="back" /></button>
      <span class="gap" />
      <button v-if="items.length" class="iconbtn" :aria-label="t('Slideshow')" :title="t('Slideshow')" @click="play"><AppIcon name="play" /></button>
      <button class="iconbtn" :aria-label="t('Another album at random')" :title="t('Another album at random')" @click="surprise"><AppIcon name="shuffle" /></button>
      <button
        v-if="album && renderer"
        class="iconbtn"
        :class="{ 'iconbtn--on': usePlugin }"
        :aria-pressed="usePlugin"
        :aria-label="renderer.label || t('Plugin view')"
        :title="renderer.label || t('Plugin view')"
        @click="usePlugin = !usePlugin"
      >
        <AppIcon name="sparkle" />
      </button>
      <button v-if="album && !usePlugin" class="iconbtn" :aria-label="reader ? t('Grid') : t('Read in a strip')" :title="reader ? t('Grid') : t('Read in a strip')" @click="reader = !reader">
        <AppIcon :name="reader ? 'grid' : 'reader'" />
      </button>
    </header>

    <div v-if="error" class="state">
      <strong>{{ t("Couldn't open this album") }}</strong>{{ error }}
      <button class="btn" @click="load"><AppIcon name="refresh" :size="18" />{{ t('Try again') }}</button>
    </div>
    <div v-else-if="!album" class="state"><span class="spinner" /></div>

    <template v-else>
      <div class="head">
        <h1>{{ album.name }}</h1>
        <p>
          <span v-if="album.nsfw" class="nsfw">NSFW</span>
          {{ t('{n} file|{n} files', { n: album.count }) }} · {{ t('updated {ago}', { ago: ago(album.updated_at) }) }}
          <template v-if="album.likes"> · ♥ {{ album.likes }}</template>
          <template v-if="album.folder"> · {{ album.folder }}</template>
        </p>
        <div v-if="resumeAt" class="resume">
          <button class="btn btn--primary" @click="carryOn">
            <AppIcon name="play" :size="18" filled />{{ t('Continue from {at} / {count}', { at: resumeAt.index + 1, count: resumeAt.count }) }}
          </button>
          <button class="resume__over" @click="startOver"><AppIcon name="refresh" :size="16" />{{ t('Start over') }}</button>
        </div>
      </div>
      <template v-if="pluginCtx">
        <PluginMount v-for="(s, i) in heads" :key="`${album.id}-head-${i}`" :mount="s.mount" :ctx="pluginCtx" :plugin="s.plugin" />
      </template>
      <div v-if="!usePlugin && videos && videos < album.count" class="chips">
        <button v-for="k in ['', 'image', 'video'] as const" :key="k" class="chip" :class="{ 'chip--on': kind === k }" @click="kind = k">
          {{ k === '' ? t('All') : k === 'image' ? t('Pictures {n}', { n: album.count - videos }) : t('Videos {n}', { n: videos }) }}
        </button>
      </div>

      <PluginMount
        v-if="usePlugin && renderer && pluginCtx"
        :key="`${album.id}-${renderer.id}`"
        :mount="renderer.mount"
        :ctx="pluginCtx"
        :plugin="renderer.plugin"
        @failed="pluginFailed"
      />
      <template v-else-if="reader">
        <div ref="strip" class="reader">
          <template v-for="(m, i) in items" :key="m.id">
            <video v-if="m.kind === 'video'" :data-i="i" :src="mediaUrl(m, 'orig')" :poster="mediaUrl(m, 'thumb')" controls playsinline preload="none" />
            <img
              v-else
              class="reader__wait"
              :data-i="i"
              :src="mediaUrl(m, 'view')"
              :alt="m.name"
              loading="lazy"
              decoding="async"
              @load="($event.target as HTMLElement).classList.remove('reader__wait')"
              @click="viewer.open(i)"
            />
          </template>
        </div>
        <div ref="stripEnd" />
      </template>
      <MediaGrid v-else :items="items" @open="viewer.open" />
      <template v-if="pluginCtx">
        <PluginMount v-for="(s, i) in foots" :key="`${album.id}-foot-${i}`" :mount="s.mount" :ctx="pluginCtx" :plugin="s.plugin" />
      </template>
    </template>

    <Teleport to="body">
      <MediaViewer v-if="items[viewer.index.value]" :items="items" :index="viewer.index.value" :play="playOnOpen" @close="viewer.close" @move="viewer.move" @seen="record" />
    </Teleport>
  </main>
</template>

<style scoped>
.gap {
  flex: 1;
}

.iconbtn--on {
  color: var(--accent);
}

.head {
  padding: var(--sp-1) 0 var(--sp-4);
}

.head h1 {
  font-size: var(--fs-xl);
  font-weight: 800;
  line-height: 1.25;
  text-wrap: balance;
}

.head p {
  font-size: var(--fs-sm);
  color: var(--muted);
}

.nsfw {
  margin-right: var(--sp-1);
  padding: 1px 8px;
  border-radius: var(--r-pill);
  background: var(--like);
  color: var(--black);
  font-size: var(--fs-xs);
  font-weight: 700;
}

.resume {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-2) var(--sp-3);
  margin-top: var(--sp-3);
}

.resume__over {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-1);
  min-height: var(--tap);
  padding: 0 var(--sp-2);
  color: var(--muted);
  font-size: var(--fs-sm);
  font-weight: 600;
}

.reader {
  max-width: 760px;
  margin: 0 calc(-1 * var(--sp-4));
}

.reader img,
.reader video {
  width: 100%;
  height: auto;
  scroll-margin-top: calc(var(--bar) + var(--safe-t));
}

.reader__wait {
  min-height: 60vh;
  background: var(--placeholder);
}

@media (min-width: 900px) {
  .reader {
    margin: 0 auto;
  }
}
</style>
