<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AppIcon from '../components/AppIcon.vue'
import MediaGrid from '../components/MediaGrid.vue'
import MediaViewer from '../components/MediaViewer.vue'
import { api, mediaUrl, type AlbumDetail } from '../lib/api'
import { ago, t } from '../lib/i18n'
import { toast, useViewer } from '../lib/ui'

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
      <button class="iconbtn" :aria-label="t('Back')" @click="back"><AppIcon name="back" /></button>
      <span class="gap" />
      <button class="iconbtn" :aria-label="t('Another album at random')" :title="t('Another album at random')" @click="surprise"><AppIcon name="shuffle" /></button>
      <button v-if="album" class="iconbtn" :aria-label="reader ? t('Grid') : t('Read in a strip')" :title="reader ? t('Grid') : t('Read in a strip')" @click="reader = !reader">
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
      </div>
      <div v-if="videos && videos < album.count" class="chips">
        <button v-for="k in ['', 'image', 'video'] as const" :key="k" class="chip" :class="{ 'chip--on': kind === k }" @click="kind = k">
          {{ k === '' ? t('All') : k === 'image' ? t('Pictures {n}', { n: album.count - videos }) : t('Videos {n}', { n: videos }) }}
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
