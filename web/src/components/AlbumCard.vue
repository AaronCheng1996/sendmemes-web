<script setup lang="ts">
import { computed, ref } from 'vue'

import { mediaUrl, type Album, type Progress } from '../lib/api'
import { ago } from '../lib/i18n'
import { badgesFor } from '../lib/plugins'
import AppIcon from './AppIcon.vue'

/** With progress, it is an album to carry on with: how far, and when it was left. */
const props = defineProps<{ album: Album; progress?: Progress }>()
const state = ref<'loading' | 'ok' | 'broken'>(props.album.cover ? 'loading' : 'broken')
const isNew = computed(() => Date.now() - new Date(props.album.updated_at).getTime() < 3 * 86_400_000)
const badges = computed(() => badgesFor(props.album))
</script>

<template>
  <RouterLink :to="`/album/${album.id}`" class="card">
    <div class="card__cover" :class="{ skeleton: state === 'loading' }">
      <img v-if="album.cover && state !== 'broken'" :src="mediaUrl(album.cover, 'thumb')" alt="" loading="lazy" decoding="async" @load="state = 'ok'" @error="state = 'broken'" />
      <AppIcon v-else name="albums" :size="36" />
      <span v-if="isNew" class="card__new">NEW</span>
      <span v-if="badges.length" class="card__badges"><span v-for="b in badges" :key="b" class="card__badge">{{ b }}</span></span>
      <span class="card__count">{{ progress ? `${progress.index + 1} / ${progress.count}` : album.count }}</span>
      <div v-if="progress" class="card__progress"><i :style="{ transform: `scaleX(${(progress.index + 1) / progress.count})` }" /></div>
    </div>
    <div class="card__name">{{ album.name }}</div>
    <div v-if="progress" class="card__meta">{{ ago(progress.at) }}</div>
    <div v-else class="card__meta">{{ ago(album.updated_at) }}<template v-if="album.likes"> · ♥ {{ album.likes }}</template></div>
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
.card__count,
.card__badge {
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

/* Plugins' labels, along the bottom left, clear of the count. */
.card__badges {
  position: absolute;
  left: var(--sp-2);
  right: 3.5rem;
  bottom: var(--sp-2);
  display: flex;
  flex-wrap: wrap-reverse;
  gap: var(--sp-1);
  pointer-events: none;
}

.card__badge {
  position: static;
  overflow: hidden;
  max-width: 100%;
  background: var(--chip-media);
  color: var(--on-media);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card__count {
  right: var(--sp-2);
  bottom: var(--sp-2);
  background: var(--chip-media);
  color: var(--on-media);
  font-variant-numeric: tabular-nums;
}

.card__progress {
  position: absolute;
  inset: auto 0 0;
  height: 3px;
  background: var(--chip-media);
}

.card__progress i {
  display: block;
  height: 100%;
  background: var(--accent);
  transform-origin: left;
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
