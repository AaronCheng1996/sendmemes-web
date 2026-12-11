<script setup lang="ts">
import { nextTick, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'

import AlbumCard from '../components/AlbumCard.vue'
import AppIcon from '../components/AppIcon.vue'
import RoomSwitch from '../components/RoomSwitch.vue'
import { canSwitchRoom, room } from '../lib/account'
import { api, type Album, type Sort } from '../lib/api'
import { prefs } from '../lib/prefs'
import { toast, useSentinel } from '../lib/ui'

const PAGE = 40
const SORTS: { value: Sort; label: string }[] = [
  { value: 'recent', label: '最近更新' },
  { value: 'popular', label: '最多喜歡' },
  { value: 'name', label: '名稱' },
  { value: 'size', label: '張數' },
]

const router = useRouter()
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
})
void load(true)

async function surprise() {
  try {
    await router.push(`/album/${(await api.randomAlbum(room.value)).id}`)
  } catch (err) {
    toast((err as Error).message)
  }
}

const label = (path: string) => path.split('/').pop() || '其他'
</script>

<template>
  <main class="page">
    <header class="topbar">
      <label class="search">
        <AppIcon name="search" :size="20" />
        <input v-model="q" type="search" placeholder="搜尋相簿" aria-label="搜尋相簿" enterkeyhint="search" />
      </label>
      <button class="iconbtn" aria-label="隨便開一本" title="隨便開一本" @click="surprise"><AppIcon name="shuffle" /></button>
    </header>

    <div class="chips">
      <RoomSwitch v-if="canSwitchRoom" />
      <select v-model="prefs.sort.value" class="chip" aria-label="排序">
        <option v-for="s in SORTS" :key="s.value" :value="s.value">{{ s.label }}</option>
      </select>
      <template v-if="folders.length > 1">
        <button class="chip" :class="{ 'chip--on': !folder }" @click="folder = ''">全部</button>
        <button v-for="f in folders" :key="f.path" class="chip" :class="{ 'chip--on': folder === f.path }" :title="f.path" @click="folder = f.path">{{ label(f.path) }} {{ f.count }}</button>
      </template>
    </div>

    <div v-if="error && !albums.length" class="state">
      <strong>載入失敗</strong>{{ error }}
      <button class="btn" @click="load(true)"><AppIcon name="refresh" :size="18" />再試一次</button>
    </div>
    <div v-else-if="total === 0" class="state"><strong>找不到相簿</strong>{{ q ? '換個關鍵字試試' : '同步完成後就會出現在這裡' }}</div>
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
