<script setup lang="ts">
import { computed, nextTick, onActivated, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AlbumCard from '../components/AlbumCard.vue'
import AppIcon from '../components/AppIcon.vue'
import MediaGrid from '../components/MediaGrid.vue'
import MediaViewer from '../components/MediaViewer.vue'
import RoomSwitch from '../components/RoomSwitch.vue'
import { canSearchText, canSwitchRoom, room } from '../lib/account'
import { api, type Album, type Resume, type Sort, type TextHit } from '../lib/api'
import { msg, t } from '../lib/i18n'
import { prefs } from '../lib/prefs'
import { progressSent } from '../lib/progress'
import { toast, useSentinel, useViewer } from '../lib/ui'

const PAGE = 40
/** Albums shown above the pictures found, before asking for all of them. */
const PEEK = 6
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

const recheck = useSentinel('end', () => {
  if (!capped.value) void load(false)
})

let typing = 0
watch(q, () => {
  window.clearTimeout(typing)
  allAlbums.value = false
  if (textOn.value) textBusy.value = true // from the first keystroke, not once typing stops
  typing = window.setTimeout(() => {
    void load(true)
    void findText()
  }, 300)
})
watch([folder, prefs.sort], () => void load(true))
watch(room, () => {
  folder.value = '' // the other half has other folders
  folders.value = []
  albums.value = []
  total.value = -1
  void load(true)
  hits.value = [] // never shown in the other room, even for a moment
  void findText()
  resume.value = []
  void loadResume()
})

// --- the text in pictures -----------------------------------------------------------

/** Worth searching the pictures for: two characters, or a single Chinese, Japanese or Korean one, which is a word already. */
const searchable = (s: string) => [...s].length >= 2 || /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(s)
/** The search box looks in the pictures too, below the albums. */
const textOn = computed(() => canSearchText.value && searchable(q.value.trim()))

const hits = shallowRef<TextHit[]>([])
/** There were more than came back. */
const hitsMore = ref(false)
const textBusy = ref(false)
const textError = ref('')
let textRun = 0
let textAsked: AbortController | undefined

async function findText() {
  textAsked?.abort() // a query typed over is not worth the bot's time
  const mine = ++textRun
  const query = q.value.trim()
  textError.value = ''
  if (!canSearchText.value || !searchable(query)) {
    hits.value = []
    hitsMore.value = false
    textBusy.value = false
    return
  }
  const asked = (textAsked = new AbortController())
  textBusy.value = true
  try {
    const page = await api.searchText(room.value, query, asked.signal)
    if (mine !== textRun) return
    hits.value = page.items
    hitsMore.value = page.more
  } catch (err) {
    if (mine !== textRun) return
    hits.value = []
    textError.value = (err as Error).message
  } finally {
    if (mine === textRun) textBusy.value = false
  }
}

/** Albums all shown, even with pictures found below them. */
const allAlbums = ref(false)
/** With pictures found too, only the first few albums, or the pictures would be out of reach. */
const capped = computed(() => textOn.value && !allAlbums.value)
const shownAlbums = computed(() => (capped.value ? albums.value.slice(0, PEEK) : albums.value))

async function showAllAlbums() {
  allAlbums.value = true
  await nextTick()
  recheck()
}

const viewer = useViewer()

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
const searchLabel = computed(() => (canSearchText.value ? t('Albums or text in pictures') : t('Search albums')))
</script>

<template>
  <main class="page">
    <header class="topbar">
      <label class="search">
        <AppIcon name="search" :size="20" />
        <input v-model="q" type="search" :placeholder="searchLabel" :aria-label="searchLabel" enterkeyhint="search" />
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

    <h2 v-if="textOn" class="found">{{ t('Albums') }}<small v-if="total > 0">{{ total }}</small></h2>
    <div v-if="error && !albums.length" class="state">
      <strong>{{ t("Couldn't load") }}</strong>{{ error }}
      <button class="btn" @click="load(true)"><AppIcon name="refresh" :size="18" />{{ t('Try again') }}</button>
    </div>
    <p v-else-if="total === 0 && textOn" class="found__none">{{ t('No albums found') }}</p>
    <div v-else-if="total === 0" class="state">
      <strong>{{ t('No albums found') }}</strong>{{ q ? t('Try another word.') : t('They will show up here once the library has synced.') }}
    </div>
    <div v-else class="cards">
      <template v-if="total < 0"><div v-for="i in capped ? PEEK : 8" :key="i" class="skeleton cards__ghost" /></template>
      <AlbumCard v-for="a in shownAlbums" :key="a.id" :album="a" />
    </div>
    <button v-if="capped && total > PEEK" class="btn found__all" @click="showAllAlbums">{{ t('Show all {n} albums', { n: total }) }}</button>
    <div ref="end" />

    <section v-if="textOn" class="pictures" :aria-label="t('Text in pictures')" :aria-busy="textBusy">
      <h2 class="found">
        {{ t('Text in pictures') }}<small v-if="hits.length">{{ hits.length }}</small>
        <span v-if="textBusy" class="spinner found__busy" />
      </h2>
      <div v-if="textError" class="state">
        <strong>{{ t("Couldn't load") }}</strong>{{ textError }}
        <button class="btn" @click="findText"><AppIcon name="refresh" :size="18" />{{ t('Try again') }}</button>
      </div>
      <div v-else-if="textBusy && !hits.length" class="state"><span class="spinner" /></div>
      <p v-else-if="!hits.length" class="found__none">{{ t('No pictures with this text') }}</p>
      <div v-else :class="{ found__stale: textBusy }">
        <MediaGrid :items="hits" @open="viewer.open" />
        <p v-if="hitsMore" class="found__none">{{ t('Only the newest matches are shown. Add a word or two to narrow it down.') }}</p>
      </div>
    </section>

    <Teleport to="body">
      <MediaViewer v-if="textOn && hits[viewer.index.value]" :items="hits" :index="viewer.index.value" show-album @close="viewer.close" @move="viewer.move" />
    </Teleport>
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

/* --- searching both the albums and the text in pictures */

.found {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  margin-bottom: var(--sp-2);
  font-size: var(--fs-md);
  font-weight: 800;
}

.found small {
  color: var(--muted);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.found__busy {
  width: var(--sp-4);
  height: var(--sp-4);
  border-width: 2px;
}

.found__none {
  padding: var(--sp-2) 0;
  color: var(--muted);
  font-size: var(--fs-sm);
}

.found__all {
  margin-top: var(--sp-3);
}

.found__stale {
  opacity: 0.5;
  transition: opacity var(--fast);
}

.pictures {
  margin-top: var(--sp-5);
}

@media (min-width: 900px) {
  .cards {
    grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
    gap: var(--sp-5) var(--sp-4);
  }
}
</style>
