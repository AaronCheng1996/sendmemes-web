<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'

import AppIcon from '../components/AppIcon.vue'
import MediaGrid from '../components/MediaGrid.vue'
import MediaViewer from '../components/MediaViewer.vue'
import RoomSwitch from '../components/RoomSwitch.vue'
import { room } from '../lib/account'
import { api, type Media } from '../lib/api'
import { useViewer } from '../lib/ui'

const viewer = useViewer()
const loaded = shallowRef<Media[] | null>(null)
const error = ref('')

// The list as it was when the page opened: taking a heart back in the viewer
// should not pull the picture out from under you.
const items = computed(() => loaded.value ?? [])

async function load() {
  const mine = room.value
  error.value = ''
  loaded.value = null
  try {
    const { items } = await api.saved(mine)
    if (mine === room.value) loaded.value = items
  } catch (err) {
    if (mine === room.value) error.value = (err as Error).message
  }
}
watch(room, load, { immediate: true })
</script>

<template>
  <main class="page">
    <header class="topbar">
      <h1>喜歡</h1>
      <RoomSwitch class="right" />
    </header>
    <div v-if="error" class="state">
      <strong>載入失敗</strong>{{ error }}
      <button class="btn" @click="load"><AppIcon name="refresh" :size="18" />再試一次</button>
    </div>
    <div v-else-if="!loaded" class="state"><span class="spinner" /></div>
    <div v-else-if="!items.length" class="state">
      <strong>還沒有喜歡的圖</strong>在推薦頁點兩下，就會收進這裡
      <RouterLink to="/" class="btn btn--primary">去看推薦</RouterLink>
    </div>
    <MediaGrid v-else :items="items" @open="viewer.open" />

    <Teleport to="body">
      <MediaViewer v-if="items[viewer.index.value]" :items="items" :index="viewer.index.value" show-album @close="viewer.close" @move="viewer.move" />
    </Teleport>
  </main>
</template>

<style scoped>
.right {
  margin-left: auto;
}

h1 {
  font-size: var(--fs-lg);
  font-weight: 800;
}
</style>
