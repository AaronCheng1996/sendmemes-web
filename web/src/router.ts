import { createRouter, createWebHistory } from 'vue-router'

import { me, ready } from './lib/account'
import FeedView from './views/FeedView.vue'

declare module 'vue-router' {
  interface RouteMeta {
    /** Open to people who are not signed in. */
    open?: boolean
    admin?: boolean
  }
}

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'feed', component: FeedView },
    { path: '/albums', name: 'albums', component: () => import('./views/AlbumsView.vue') },
    { path: '/album/:id', name: 'album', component: () => import('./views/AlbumView.vue') },
    { path: '/saved', name: 'saved', component: () => import('./views/SavedView.vue') },
    { path: '/settings', name: 'settings', component: () => import('./views/SettingsView.vue') },
    { path: '/admin', name: 'admin', meta: { admin: true }, component: () => import('./views/AdminView.vue') },
    { path: '/p/:plugin/:page', name: 'plugin-page', component: () => import('./views/PluginPageView.vue') },
    { path: '/login', name: 'login', meta: { open: true }, component: () => import('./views/LoginView.vue') },
    { path: '/join', name: 'join', meta: { open: true }, component: () => import('./views/JoinView.vue') },
    { path: '/:rest(.*)*', redirect: '/' },
  ],
  scrollBehavior(to, from, saved) {
    if (to.path === from.path) return saved ?? false // the viewer opening or closing
    return saved ?? { top: 0 }
  },
})

router.beforeEach(async (to) => {
  if (to.meta.open) return
  await ready()
  if (me.value === null) return { name: 'login', query: to.fullPath === '/' ? {} : { next: to.fullPath } }
  if (to.meta.admin && !me.value?.admin) return '/'
})

export default router
