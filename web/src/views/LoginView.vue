<script setup lang="ts">
import { ref } from 'vue'
import { useRoute } from 'vue-router'

import AuthPage from '../components/AuthPage.vue'
import { api } from '../lib/api'

const route = useRoute()
const name = ref('')
const password = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  busy.value = true
  error.value = ''
  try {
    await api.login(name.value, password.value)
    const next = String(route.query.next ?? '')
    // A full load, so that nothing from before signing in is left over. Only
    // ever to this site.
    window.location.replace(/^\/(?![/\\])/.test(next) ? next : '/')
  } catch (err) {
    error.value = (err as Error).message
    busy.value = false
  }
}
</script>

<template>
  <AuthPage title="SendMemes" button="登入" :error="error" :disabled="busy || !name || !password" @submit="submit">
    <input v-model="name" class="field" placeholder="名稱" aria-label="名稱" autocomplete="username" autocapitalize="off" spellcheck="false" autofocus />
    <input v-model="password" class="field" type="password" placeholder="密碼" aria-label="密碼" autocomplete="current-password" />
  </AuthPage>
</template>
