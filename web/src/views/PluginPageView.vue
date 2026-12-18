<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AppIcon from '../components/AppIcon.vue'
import PluginMount from '../components/PluginMount.vue'
import { t } from '../lib/i18n'
import { findPage, loadPlugins, pageContext, registered } from '../lib/plugins'

const route = useRoute()
const router = useRouter()
const loaded = ref(false)
void loadPlugins().finally(() => (loaded.value = true))

const page = computed(() => {
  void registered.value
  return findPage(String(route.params.plugin), String(route.params.page))
})

function back() {
  if (window.history.state?.back) router.back()
  else void router.push('/settings')
}
</script>

<template>
  <main class="page">
    <header class="topbar">
      <button class="iconbtn" :aria-label="t('Back')" @click="back"><AppIcon name="back" /></button>
      <h1 class="title">{{ page?.title ?? '' }}</h1>
    </header>
    <PluginMount v-if="page" :key="`${page.plugin}/${page.path}`" :mount="page.mount" :ctx="pageContext" :plugin="page.plugin" />
    <div v-else-if="loaded" class="state">
      <strong>{{ t('No such page') }}</strong>{{ t('The plugin that made it may have been turned off or removed.') }}
    </div>
    <div v-else class="state"><span class="spinner" /></div>
  </main>
</template>

<style scoped>
.title {
  overflow: hidden;
  font-size: var(--fs-lg);
  font-weight: 800;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
