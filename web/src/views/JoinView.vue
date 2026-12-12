<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

import AuthPage from '../components/AuthPage.vue'
import { api } from '../lib/api'
import { t } from '../lib/i18n'

// The invitation is in the part of the address that browsers keep to
// themselves, so it does not end up in anyone's logs.
const route = useRoute()
const token = computed(() => route.hash.slice(1))

const state = ref<'checking' | 'new' | 'reset' | 'invalid'>('checking')
const name = ref('')
const password = ref('')
const error = ref('')
const busy = ref(false)

async function check() {
  state.value = 'checking'
  error.value = ''
  try {
    name.value = (await api.invite(token.value)).name
    state.value = name.value ? 'reset' : 'new'
  } catch (err) {
    error.value = (err as Error).message
    state.value = 'invalid'
  }
}
// Pasting another link over this one changes the address without a reload.
watch(token, check, { immediate: true })

async function submit() {
  busy.value = true
  error.value = ''
  try {
    await api.join(token.value, name.value, password.value)
    window.location.replace('/')
  } catch (err) {
    error.value = (err as Error).message
    busy.value = false
  }
}
</script>

<template>
  <main v-if="state === 'checking'" class="state"><span class="spinner" /></main>
  <main v-else-if="state === 'invalid'" class="state">
    <strong>{{ error }}</strong>{{ t('Ask whoever sent it for a new one.') }}
    <RouterLink to="/login" class="btn">{{ t('I have an account. Sign in') }}</RouterLink>
  </main>
  <AuthPage
    v-else
    :title="state === 'new' ? t('Welcome! Pick a name') : t('{name}, choose a new password', { name })"
    :button="state === 'new' ? t('Start') : t('Done')"
    :error="error"
    :disabled="busy || !name || [...password].length < 8"
    @submit="submit"
  >
    <input v-model="name" class="field" :hidden="state === 'reset'" :placeholder="t('Name')" :aria-label="t('Name')" autocomplete="username" autocapitalize="off" spellcheck="false" maxlength="24" />
    <input v-model="password" class="field" type="password" :placeholder="t('Password, 8 characters or more')" :aria-label="t('Password, 8 characters or more')" autocomplete="new-password" />
  </AuthPage>
</template>

<style scoped>
.state {
  min-height: 100dvh;
  align-content: center;
}
</style>
