<script setup lang="ts">
import { onBeforeUnmount, onMounted, useTemplateRef } from 'vue'

import type { AlbumContext, Cleanup } from '../lib/plugins'

/**
 * Hands an element to a plugin to fill. The plugin owns everything inside it;
 * what its mount returns is called when the element goes. Key it by album, so
 * another album is a fresh mount.
 */
const props = defineProps<{
  mount: (el: HTMLElement, ctx: AlbumContext) => Cleanup
  ctx: AlbumContext
  plugin: string
}>()
const emit = defineEmits<{ failed: [err: unknown] }>()

const el = useTemplateRef<HTMLElement>('el')
let cleanup: (() => void) | undefined

onMounted(() => {
  if (!el.value) return
  try {
    const out = props.mount(el.value, props.ctx)
    if (typeof out === 'function') cleanup = out
  } catch (err) {
    console.error(`plugin ${props.plugin}: mount failed`, err)
    emit('failed', err)
  }
})

onBeforeUnmount(() => {
  try {
    cleanup?.()
  } catch (err) {
    console.error(`plugin ${props.plugin}: cleanup failed`, err)
  }
})
</script>

<template>
  <div ref="el" class="plugin" :data-plugin="plugin" />
</template>
