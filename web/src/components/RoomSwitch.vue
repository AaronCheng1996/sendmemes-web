<script setup lang="ts">
import { canSwitchRoom, room } from '../lib/account'
import { t } from '../lib/i18n'
</script>

<template>
  <div v-if="canSwitchRoom" class="rooms" role="group" :aria-label="t('Which albums')">
    <button :class="{ on: !room }" :aria-pressed="!room" @click="room = ''">{{ t('Regular') }}</button>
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
