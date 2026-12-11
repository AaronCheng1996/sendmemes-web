<script setup lang="ts">
import { canSwitchRoom, room } from '../lib/account'
</script>

<template>
  <div v-if="canSwitchRoom" class="rooms" role="group" aria-label="要看的內容">
    <button :class="{ on: !room }" :aria-pressed="!room" @click="room = ''">一般</button>
    <button class="rooms__nsfw" :class="{ on: room }" :aria-pressed="!!room" @click="room = 'nsfw'">NSFW</button>
  </div>
</template>

<style scoped>
.rooms {
  display: flex;
  flex: none;
  padding: 2px;
  border-radius: var(--r-pill);
  background: var(--surface-2);
}

button {
  min-height: 32px;
  padding: 0 var(--sp-3);
  border-radius: var(--r-pill);
  color: var(--text-soft);
  font-size: var(--fs-sm);
  font-weight: 700;
  transition: background var(--fast);
}

.on {
  background: var(--text);
  color: var(--bg);
}

.rooms__nsfw.on {
  background: var(--like);
  color: var(--black);
}
</style>
