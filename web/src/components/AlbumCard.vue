<script setup lang="ts">
import { computed, ref } from 'vue'

import { mediaUrl, type Album } from '../lib/api'
import { ago } from '../lib/i18n'
import AppIcon from './AppIcon.vue'

const props = defineProps<{ album: Album }>()
const state = ref<'loading' | 'ok' | 'broken'>(props.album.cover ? 'loading' : 'broken')
const isNew = computed(() => Date.now() - new Date(props.album.updated_at).getTime() < 3 * 86_400_000)
</script>

<template>
  <RouterLink :to="`/album/${album.id}`" class="card">
    <div class="card__cover" :class="{ skeleton: state === 'loading' }">
      <img v-if="album.cover && state !== 'broken'" :src="mediaUrl(album.cover, 'thumb')" alt="" loading="lazy" decoding="async" @load="state = 'ok'" @error="state = 'broken'" />
      <AppIcon v-else name="albums" :size="36" />
      <span v-if="isNew" class="card__new">NEW</span>
      <span class="card__count">{{ album.count }}</span>
    </div>
    <div class="card__name">{{ album.name }}</div>
    <div class="card__meta">{{ ago(album.updated_at) }}<template v-if="album.likes"> · ♥ {{ album.likes }}</template></div>
  </RouterLink>
</template>

<style scoped>
.card {
  display: block;
  min-width: 0;
}

.card__cover {
  position: relative;
  display: grid;
  place-items: center;
  aspect-ratio: 1;
  margin-bottom: var(--sp-2);
  border-radius: var(--r-md);
  overflow: hidden;
  background: var(--placeholder);
  color: var(--muted);
}

.card__cover img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  transition: transform var(--med) var(--ease);
}

@media (hover: hover) {
  .card:hover img {
    transform: scale(1.05);
  }
}

.card__new,
.card__count {
  position: absolute;
  padding: 1px 8px;
  border-radius: var(--r-pill);
  font-size: var(--fs-xs);
  font-weight: 700;
}

.card__new {
  top: var(--sp-2);
  left: var(--sp-2);
  background: var(--accent);
  color: var(--on-accent);
}

.card__count {
  right: var(--sp-2);
  bottom: var(--sp-2);
  background: var(--chip-media);
  color: var(--on-media);
}

.card__name {
  overflow: hidden;
  font-weight: 700;
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}

.card__meta {
  font-size: var(--fs-xs);
  color: var(--muted);
}
</style>
