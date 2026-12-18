import { createApp } from 'vue'

import App from './App.vue'
import { me, ready } from './lib/account'
import { session } from './lib/api'
import { loadPlugins } from './lib/plugins'
import { checkPush } from './lib/push'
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

// A notification that was tapped while the app was open.
navigator.serviceWorker?.addEventListener('message', (e: MessageEvent<{ open?: unknown }>) => {
  if (typeof e.data?.open === 'string' && e.data.open.startsWith('/')) void router.push(e.data.open)
})

void ready().then(() => {
  if (!me.value) return
  void checkPush()
  // Viewer buttons and album badges come from plugins on every page, not
  // only on an album's.
  void loadPlugins()
})
