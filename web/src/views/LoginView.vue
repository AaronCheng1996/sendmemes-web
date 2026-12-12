<script setup lang="ts">
import { ref } from 'vue'
import { useRoute } from 'vue-router'

import AuthPage from '../components/AuthPage.vue'
import { api } from '../lib/api'
import { t } from '../lib/i18n'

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
  <AuthPage title="SendMemes" :button="t('Sign in')" :error="error" :disabled="busy || !name || !password" @submit="submit">
    <input v-model="name" class="field" :placeholder="t('Name')" :aria-label="t('Name')" autocomplete="username" autocapitalize="off" spellcheck="false" autofocus />
    <input v-model="password" class="field" type="password" :placeholder="t('Password')" :aria-label="t('Password')" autocomplete="current-password" />
  </AuthPage>
</template>
