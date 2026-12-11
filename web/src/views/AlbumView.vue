<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AppIcon from '../components/AppIcon.vue'
import MediaGrid from '../components/MediaGrid.vue'
import MediaViewer from '../components/MediaViewer.vue'
import { api, mediaUrl, type AlbumDetail } from '../lib/api'
import { ago, toast, useViewer } from '../lib/ui'

const route = useRoute()
const router = useRouter()
const viewer = useViewer()

const album = shallowRef<AlbumDetail | null>(null)
const error = ref('')
/** Comics open as a strip to scroll through; everything else as a grid. */
const reader = ref(false)
const kind = ref<'' | 'image' | 'video'>('')

const items = computed(() => album.value?.media.filter((m) => !kind.value || m.kind === kind.value) ?? [])
const videos = computed(() => album.value?.media.filter((m) => m.kind === 'video').length ?? 0)

async function load() {
  error.value = ''
  try {
    album.value = await api.album(String(route.params.id))
    reader.value = album.value.mode === 'Order'
  } catch (err) {
    error.value = (err as Error).message
  }
}
void load()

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
</script>

<template>
  <main class="page">
    <header class="topbar">
      <button class="iconbtn" aria-label="返回" @click="back"><AppIcon name="back" /></button>
      <span class="gap" />
      <button class="iconbtn" aria-label="隨機換一本" title="隨機換一本" @click="surprise"><AppIcon name="shuffle" /></button>
      <button v-if="album" class="iconbtn" :aria-label="reader ? '格狀檢視' : '連續閱讀'" :title="reader ? '格狀檢視' : '連續閱讀'" @click="reader = !reader">
        <AppIcon :name="reader ? 'grid' : 'reader'" />
      </button>
    </header>

    <div v-if="error" class="state">
      <strong>打不開這本相簿</strong>{{ error }}
      <button class="btn" @click="load"><AppIcon name="refresh" :size="18" />再試一次</button>
    </div>
    <div v-else-if="!album" class="state"><span class="spinner" /></div>

    <template v-else>
      <div class="head">
        <h1>{{ album.name }}</h1>
        <p>
          <span v-if="album.nsfw" class="nsfw">NSFW</span>
          {{ album.count }} 個檔案　{{ ago(album.updated_at) }}更新
          <template v-if="album.likes">　♥ {{ album.likes }}</template>
          <template v-if="album.folder">　{{ album.folder }}</template>
        </p>
      </div>
      <div v-if="videos && videos < album.count" class="chips">
        <button v-for="k in ['', 'image', 'video'] as const" :key="k" class="chip" :class="{ 'chip--on': kind === k }" @click="kind = k">
          {{ k === '' ? '全部' : k === 'image' ? `圖片 ${album.count - videos}` : `影片 ${videos}` }}
        </button>
      </div>

      <div v-if="reader" class="reader">
        <template v-for="(m, i) in items" :key="m.id">
          <video v-if="m.kind === 'video'" :src="mediaUrl(m, 'orig')" :poster="mediaUrl(m, 'thumb')" controls playsinline preload="none" />
          <img v-else class="reader__wait" :src="mediaUrl(m, 'view')" :alt="m.name" loading="lazy" decoding="async" @load="($event.target as HTMLElement).classList.remove('reader__wait')" @click="viewer.open(i)" />
        </template>
      </div>
      <MediaGrid v-else :items="items" @open="viewer.open" />
    </template>

    <Teleport to="body">
      <MediaViewer v-if="items[viewer.index.value]" :items="items" :index="viewer.index.value" @close="viewer.close" @move="viewer.move" />
    </Teleport>
  </main>
</template>

<style scoped>
.gap {
  flex: 1;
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

.reader {
  max-width: 760px;
  margin: 0 calc(-1 * var(--sp-4));
}

.reader img,
.reader video {
  width: 100%;
  height: auto;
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
