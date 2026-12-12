<script setup lang="ts">
import { ref } from 'vue'

import AppIcon from '../components/AppIcon.vue'
import { forgetPictures, loadMe, me, signOut } from '../lib/account'
import { api } from '../lib/api'
import { msg, t, type LangChoice } from '../lib/i18n'
import { prefs } from '../lib/prefs'
import { bytes, toast } from '../lib/ui'

// --- account --------------------------------------------------------------------

const changing = ref(false)
const old = ref('')
const next = ref('')
const error = ref('')

async function changePassword() {
  error.value = ''
  try {
    await api.changePassword(old.value, next.value)
    changing.value = false
    old.value = next.value = ''
    toast(t('Password changed. Your other devices are signed out.'))
  } catch (err) {
    error.value = (err as Error).message
  }
}

async function attempt(action: () => Promise<void>) {
  try {
    await action()
  } catch (err) {
    toast((err as Error).message)
  }
}

const setNsfw = (e: Event) =>
  attempt(async () => {
    const box = e.target as HTMLInputElement
    const on = box.checked
    try {
      await api.showNsfw(on)
    } catch (err) {
      box.checked = !on
      throw err
    }
    if (!on) await forgetPictures()
    await loadMe()
    await measure()
  })

// --- this device ------------------------------------------------------------------

const onDevice = ref<{ files: number; used: number } | null>(null)

async function measure() {
  // The stores the service worker keeps; only available over https.
  if (!('caches' in window)) return
  let files = 0
  for (const name of await caches.keys()) files += (await (await caches.open(name)).keys()).length
  onDevice.value = { files, used: (await navigator.storage?.estimate?.())?.usage ?? 0 }
}
void measure()

async function clearDevice() {
  await forgetPictures()
  toast(t('Cleared the pictures kept on this device.'))
  await measure()
}

const LANGS: { value: LangChoice; label: string }[] = [
  { value: 'auto', label: msg('As the device') },
  { value: 'en', label: 'English' },
  { value: 'zh', label: '中文' },
]
</script>

<template>
  <main class="page">
    <header class="topbar"><h1>{{ t('Settings') }}</h1></header>

    <section v-if="me" class="group">
      <h2>{{ t('Account') }}</h2>
      <div class="row"><b>{{ me.name }}</b><button class="btn" @click="attempt(signOut)">{{ t('Sign out') }}</button></div>
      <button v-if="!changing" class="row link" @click="changing = true">{{ t('Change password') }}<AppIcon name="next" :size="18" /></button>
      <form v-else class="form" @submit.prevent="changePassword">
        <input :value="me.name" autocomplete="username" hidden />
        <input v-model="old" class="field" type="password" :placeholder="t('Current password')" :aria-label="t('Current password')" autocomplete="current-password" />
        <input v-model="next" class="field" type="password" :placeholder="t('New password, 8 characters or more')" :aria-label="t('New password, 8 characters or more')" autocomplete="new-password" />
        <p v-if="error" class="warn" role="alert">{{ error }}</p>
        <button class="btn btn--primary" :disabled="!old || [...next].length < 8">{{ t('Change password') }}</button>
      </form>
      <RouterLink v-if="me.admin" class="row link" to="/admin">{{ t('Friends and the collection') }}<AppIcon name="next" :size="18" /></RouterLink>
    </section>

    <section class="group">
      <h2>{{ t('Playing') }}</h2>
      <label class="row"><span>{{ t('Move on to the next one by itself') }}</span><input v-model="prefs.auto.value" type="checkbox" /></label>
      <label class="row"><span>{{ t('Start videos muted') }}</span><input v-model="prefs.muted.value" type="checkbox" /></label>
      <label class="row">
        <span>{{ t('Language') }}</span>
        <select v-model="prefs.lang.value" class="chip">
          <option v-for="l in LANGS" :key="l.value" :value="l.value">{{ l.value === 'auto' ? t(l.label) : l.label }}</option>
        </select>
      </label>
    </section>

    <section v-if="me?.nsfw" class="group">
      <h2>NSFW</h2>
      <label class="row"><span>{{ t('Show NSFW albums') }}</span><input type="checkbox" :checked="me.show_nsfw" @change="setNsfw" /></label>
      <p>{{ t('When on, the feed, albums and likes get a switch at the top, and the two never mix. The site always opens on the regular ones.') }}</p>
    </section>

    <section class="group">
      <h2>{{ t('Kept on this device') }}</h2>
      <div v-if="onDevice" class="row">
        <span>{{ t('{n} picture, {size}|{n} pictures, {size}', { n: onDevice.files, size: bytes(onDevice.used) }) }}</span>
        <button class="btn" :disabled="!onDevice.files" @click="clearDevice">{{ t('Clear') }}</button>
      </div>
      <p v-else>{{ t("Opened over HTTPS, the pictures you've seen stay on the device. For now the browser's own cache keeps them.") }}</p>
    </section>
  </main>
</template>

<style scoped>
h1 {
  font-size: var(--fs-lg);
  font-weight: 800;
}

.link {
  width: 100%;
}

.link svg {
  color: var(--muted);
}

.form {
  display: grid;
  gap: var(--sp-2);
  padding: var(--sp-2) 0;
}

.group p.warn {
  color: var(--danger);
}
</style>
