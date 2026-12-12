<script setup lang="ts">
/**
 * A thin bar for how far along the current item is: filling by itself over
 * `ms` (the wait before moving on, see lib/autoAdvance.ts), or standing at
 * `value` from 0 to 1 (a video's position). It takes the color of the text
 * around it.
 */
defineProps<{ ms?: number; value?: number }>()
</script>

<template>
  <div class="timebar">
    <i v-if="ms" class="timebar__count" :style="{ animationDuration: `${ms}ms` }" />
    <i v-else :style="{ transform: `scaleX(${value ?? 0})` }" />
  </div>
</template>

<style scoped>
.timebar {
  height: 2px;
  background: var(--line-strong);
}

.timebar i {
  display: block;
  height: 100%;
  background: currentColor;
  transform-origin: left;
}

.timebar__count {
  animation: count linear both;
}

@keyframes count {
  from {
    transform: scaleX(0);
  }
}
</style>
