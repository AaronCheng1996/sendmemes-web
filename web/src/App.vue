<script setup lang="ts">
import NavBar from './components/NavBar.vue'
import { toastText } from './lib/ui'
</script>

<template>
  <RouterView v-slot="{ Component, route }">
    <!-- The feed and the album list keep their place while you look elsewhere. -->
    <KeepAlive include="FeedView,AlbumsView">
      <component :is="Component" :key="route.name === 'album' ? route.path : undefined" />
    </KeepAlive>
    <NavBar v-if="route.name && !route.meta.open" />
  </RouterView>
  <Transition name="fade">
    <div v-if="toastText" class="toast" role="status">{{ toastText }}</div>
  </Transition>
</template>

<style scoped>
.toast {
  position: fixed;
  left: 50%;
  bottom: calc(var(--nav-b) + var(--sp-5));
  z-index: 200;
  transform: translateX(-50%);
  padding: var(--sp-2) var(--sp-4);
  border-radius: var(--r-pill);
  background: var(--text);
  color: var(--bg);
  font-size: var(--fs-sm);
  font-weight: 600;
  white-space: nowrap;
}
</style>
