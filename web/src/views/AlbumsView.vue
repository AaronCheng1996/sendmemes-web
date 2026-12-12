<script setup lang="ts">
import { nextTick, onActivated, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AlbumCard from '../components/AlbumCard.vue'
import AppIcon from '../components/AppIcon.vue'
import RoomSwitch from '../components/RoomSwitch.vue'
import { canSwitchRoom, room } from '../lib/account'
import { api, type Album, type Resume, type Sort } from '../lib/api'
import { msg, t } from '../lib/i18n'
import { prefs } from '../lib/prefs'
import { progressSent } from '../lib/progress'
import { toast, useSentinel } from '../lib/ui'

const PAGE = 40
const SORTS: { value: Sort; label: string }[] = [
  { value: 'recent', label: msg('Recently updated') },
  { value: 'popular', label: msg('Most liked') },
  { value: 'name', label: msg('Name') },
  { value: 'size', label: msg('Most files') },
]

const router = useRouter()
const route = useRoute()
const q = ref('')
const folder = ref('')
const albums = shallowRef<Album[]>([])
const folders = shallowRef<{ path: string; count: number }[]>([])
const total = ref(-1)
const loading = ref(false)
const error = ref('')

let run = 0 // answers to anything but the latest question are dropped

async function load(reset: boolean) {
  if (!reset && (loading.value || albums.value.length >= total.value)) return
  const mine = ++run
  loading.value = true
  error.value = ''
  try {
    const page = await api.albums({ room: room.value, q: q.value.trim(), folder: folder.value, sort: prefs.sort.value, offset: reset ? 0 : albums.value.length, limit: PAGE })
    if (mine !== run) return
    albums.value = reset ? page.items : [...albums.value, ...page.items]
    total.value = page.total
    if (page.folders) folders.value = page.folders
  } catch (err) {
    if (mine === run) error.value = (err as Error).message
  } finally {
    if (mine === run) loading.value = false
  }
  await nextTick()
  recheck()
}

const recheck = useSentinel('end', () => void load(false))

let typing = 0
watch(q, () => {
  window.clearTimeout(typing)
  typing = window.setTimeout(() => void load(true), 250)
})
watch([folder, prefs.sort], () => void load(true))
watch(room, () => {
  folder.value = '' // the other half has other folders
  folders.value = []
  albums.value = []
  total.value = -1
  void load(true)
  resume.value = []
  void loadResume()
})

// --- carrying on ------------------------------------------------------------------

/** Albums started and not finished, the most recently looked at first. */
const resume = shallowRef<Resume[]>([])
let resumeRun = 0

async function loadResume() {
  const mine = ++resumeRun
  try {
    await progressSent() // an album just left should be in it, at the right place
    const { items } = await api.progress(room.value)
    if (mine === resumeRun) resume.value = items
  } catch {
    // It is only a shortcut; the albums are all below.
  }
}
// Also on the first visit. The page is kept while an album is open, and
// coming back from one is when this has changed.
onActivated(() => void loadResume())
// A notification of new albums links here with what it is about.
watch(
  () => route.query,
  (asked) => {
    if (route.name !== 'albums' || (!asked.room && !asked.sort)) return
    if (asked.room === 'nsfw' && canSwitchRoom.value) room.value = 'nsfw'
    if (asked.sort === 'recent') prefs.sort.value = 'recent'
    void router.replace({ query: {} })
  },
  { immediate: true },
)
void load(true)

async function surprise() {
  try {
    await router.push(`/album/${(await api.randomAlbum(room.value)).id}`)
  } catch (err) {
    toast((err as Error).message)
  }
}

const label = (path: string) => path.split('/').pop() || t('Other')
</script>

<template>
  <main class="page">
    <header class="topbar">
      <label class="search">
        <AppIcon name="search" :size="20" />
        <input v-model="q" type="search" :placeholder="t('Search albums')" :aria-label="t('Search albums')" enterkeyhint="search" />
      </label>
      <button class="iconbtn" :aria-label="t('Open one at random')" :title="t('Open one at random')" @click="surprise"><AppIcon name="shuffle" /></button>
    </header>

    <div class="chips">
      <RoomSwitch v-if="canSwitchRoom" />
      <select v-model="prefs.sort.value" class="chip" :aria-label="t('Sort')">
        <option v-for="s in SORTS" :key="s.value" :value="s.value">{{ t(s.label) }}</option>
      </select>
      <template v-if="folders.length > 1">
        <button class="chip" :class="{ 'chip--on': !folder }" @click="folder = ''">{{ t('All') }}</button>
        <button v-for="f in folders" :key="f.path" class="chip" :class="{ 'chip--on': folder === f.path }" :title="f.path" @click="folder = f.path">{{ label(f.path) }} {{ f.count }}</button>
      </template>
    </div>

    <section v-if="resume.length && !q.trim() && !folder" class="resume" :aria-label="t('Continue watching')">
      <h2>{{ t('Continue watching') }}</h2>
      <div class="resume__row">
        <AlbumCard v-for="a in resume" :key="a.id" :album="a" :progress="a.progress" />
      </div>
    </section>

    <div v-if="error && !albums.length" class="state">
      <strong>{{ t("Couldn't load") }}</strong>{{ error }}
      <button class="btn" @click="load(true)"><AppIcon name="refresh" :size="18" />{{ t('Try again') }}</button>
    </div>
    <div v-else-if="total === 0" class="state">
      <strong>{{ t('No albums found') }}</strong>{{ q ? t('Try another word.') : t('They will show up here once the library has synced.') }}
    </div>
    <div v-else class="cards">
      <template v-if="total < 0"><div v-for="i in 8" :key="i" class="skeleton cards__ghost" /></template>
      <AlbumCard v-for="a in albums" :key="a.id" :album="a" />
    </div>
    <div ref="end" />
  </main>
</template>

<style scoped>
.search {
  flex: 1;
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  min-width: 0;
  height: var(--tap);
  padding: 0 var(--sp-3);
  border-radius: var(--r-pill);
  background: var(--surface);
  color: var(--muted);
}

.search:focus-within {
  outline: 2px solid var(--accent);
}

.search input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: 0;
  background: none;
  color: var(--text);
  font-size: 1rem; /* smaller makes iOS zoom in on focus */
}

select.chip {
  appearance: none;
  border: 1px solid var(--line-strong);
  background: none;
}

select.chip option {
  background: var(--surface);
}

.resume {
  margin-bottom: var(--sp-4);
}

.resume h2 {
  margin-bottom: var(--sp-2);
  font-size: var(--fs-md);
  font-weight: 800;
}

.resume__row {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: min(140px, 36vw);
  gap: var(--sp-3);
  overflow-x: auto;
  overscroll-behavior-x: contain;
  scroll-snap-type: x proximity;
  scroll-padding-inline: var(--sp-4);
  scrollbar-width: none;
  margin: 0 calc(-1 * var(--sp-4));
  padding: 0 var(--sp-4);
}

.resume__row::-webkit-scrollbar {
  display: none;
}

.resume__row > * {
  scroll-snap-align: start;
}

.cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(150px, 40vw), 1fr));
  gap: var(--sp-4) var(--sp-3);
}

.cards__ghost {
  aspect-ratio: 1;
  border-radius: var(--r-md);
}

@media (min-width: 900px) {
  .cards {
    grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
    gap: var(--sp-5) var(--sp-4);
  }
}
</style>
