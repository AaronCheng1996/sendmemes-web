<script setup lang="ts">
import AppIcon, { type IconName } from './AppIcon.vue'

const tabs: { to: string; label: string; icon: IconName }[] = [
  { to: '/', label: '推薦', icon: 'home' },
  { to: '/albums', label: '相簿', icon: 'albums' },
  { to: '/saved', label: '喜歡', icon: 'heart' },
  { to: '/settings', label: '設定', icon: 'settings' },
]
</script>

<template>
  <nav class="nav" aria-label="主選單">
    <div class="nav__logo"><img src="/icon.svg" alt="" width="32" height="32" /> SendMemes</div>
    <RouterLink
      v-for="t in tabs"
      :key="t.to"
      :to="t.to"
      class="nav__tab"
      :class="{ 'nav__tab--on': (t.to === '/albums' && $route.name === 'album') || (t.to === '/settings' && $route.name === 'admin') }"
      exact-active-class="nav__tab--on"
    >
      <AppIcon :name="t.icon" :size="22" />
      <span>{{ t.label }}</span>
    </RouterLink>
  </nav>
</template>

<style scoped>
.nav {
  position: fixed;
  inset: auto 0 0;
  z-index: 50;
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  height: var(--nav-b);
  padding-bottom: var(--safe-b);
  background: var(--bg);
  border-top: 1px solid var(--line);
}

.nav__logo {
  display: none;
}

.nav__tab {
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 2px;
  font-size: var(--fs-xs);
  color: var(--muted);
  transition: color var(--fast);
}

.nav__tab--on {
  color: var(--accent);
  font-weight: 700;
}

@media (min-width: 900px) {
  .nav {
    inset: 0 auto 0 0;
    display: flex;
    flex-direction: column;
    gap: var(--sp-1);
    width: var(--nav-l);
    height: auto;
    padding: var(--sp-4) var(--sp-3);
    border-top: 0;
    border-right: 1px solid var(--line);
  }

  .nav__logo {
    display: flex;
    align-items: center;
    gap: var(--sp-2);
    padding: var(--sp-2) var(--sp-2) var(--sp-4);
    font-size: var(--fs-lg);
    font-weight: 800;
  }

  .nav__tab {
    display: flex;
    place-content: normal;
    align-items: center;
    gap: var(--sp-3);
    min-height: var(--tap);
    padding: 0 var(--sp-3);
    border-radius: var(--r-sm);
    font-size: var(--fs-md);
  }

  .nav__tab:hover {
    background: var(--surface);
  }
}
</style>
