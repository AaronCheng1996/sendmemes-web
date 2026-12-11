import { createApp } from 'vue'

import App from './App.vue'
import { session } from './lib/api'
import router from './router'
import './style.css'

session.expired = () => {
  const to = router.currentRoute.value
  if (!to.meta.open) void router.replace({ name: 'login', query: to.fullPath === '/' ? {} : { next: to.fullPath } })
}

createApp(App).use(router).mount('#app')

// Needs https (or localhost); without it the browser's ordinary cache still
// keeps pictures.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  void navigator.serviceWorker.register('/sw.js').catch(() => {})
}
