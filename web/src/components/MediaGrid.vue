<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'

import { mediaUrl, type Media } from '../lib/api'
import { t } from '../lib/i18n'
import { isGif, useSentinel } from '../lib/ui'
import AppIcon from './AppIcon.vue'

/** Square thumbnails. Adds cells as you scroll, so a huge album opens at once. */
const props = defineProps<{ items: Media[] }>()
defineEmits<{ open: [number] }>()

const STEP = 90
const limit = ref(STEP)
const shown = computed(() => props.items.slice(0, limit.value))
const broken = reactive(new Set<string>())

const recheck = useSentinel('end', async () => {
  if (limit.value >= props.items.length) return
  limit.value += STEP
  await nextTick()
  recheck()
})
watch(
  () => props.items,
  () => (limit.value = STEP),
)
</script>

<template>
  <div class="grid">
    <button v-for="(m, i) in shown" :key="m.id" class="cell" :aria-label="m.name" @click="$emit('open', i)">
      <img v-if="!broken.has(m.id)" :src="mediaUrl(m, 'thumb')" alt="" loading="lazy" decoding="async" @error="broken.add(m.id)" />
      <span v-if="m.kind === 'video'" class="cell__tag"><AppIcon name="play" :size="12" filled />{{ t('Video') }}</span>
      <span v-else-if="isGif(m)" class="cell__tag">GIF</span>
    </button>
  </div>
  <div ref="end" />
</template>

<style scoped>
.grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 3px;
  margin: 0 calc(-1 * var(--sp-4));
}

.cell {
  position: relative;
  aspect-ratio: 1;
  overflow: hidden;
  background: var(--placeholder);
}

.cell img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.cell__tag {
  position: absolute;
  right: 4px;
  bottom: 4px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 1px 6px;
  border-radius: var(--r-pill);
  background: var(--chip-media);
  color: var(--on-media);
  font-size: var(--fs-xs);
  font-weight: 700;
}

@media (min-width: 900px) {
  .grid {
    grid-template-columns: repeat(auto-fill, minmax(168px, 1fr));
    gap: var(--sp-2);
    margin: 0;
  }

  .cell {
    border-radius: var(--r-sm);
  }
}
</style>
