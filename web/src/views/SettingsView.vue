<script setup lang="ts">
import { ref } from 'vue'

import AppIcon from '../components/AppIcon.vue'
import { forgetPictures, loadMe, me, signOut } from '../lib/account'
import { api } from '../lib/api'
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
    toast('密碼已更新，其他裝置都登出了')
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
  toast('已清除這台裝置的圖片快取')
  await measure()
}
</script>

<template>
  <main class="page">
    <header class="topbar"><h1>設定</h1></header>

    <section v-if="me" class="group">
      <h2>帳號</h2>
      <div class="row"><b>{{ me.name }}</b><button class="btn" @click="attempt(signOut)">登出</button></div>
      <button v-if="!changing" class="row link" @click="changing = true">變更密碼<AppIcon name="next" :size="18" /></button>
      <form v-else class="form" @submit.prevent="changePassword">
        <input :value="me.name" autocomplete="username" hidden />
        <input v-model="old" class="field" type="password" placeholder="目前的密碼" aria-label="目前的密碼" autocomplete="current-password" />
        <input v-model="next" class="field" type="password" placeholder="新密碼，至少 8 個字" aria-label="新密碼，至少 8 個字" autocomplete="new-password" />
        <p v-if="error" class="warn" role="alert">{{ error }}</p>
        <button class="btn btn--primary" :disabled="!old || [...next].length < 8">更新密碼</button>
      </form>
      <RouterLink v-if="me.admin" class="row link" to="/admin">管理朋友與收藏<AppIcon name="next" :size="18" /></RouterLink>
    </section>

    <section class="group">
      <h2>播放</h2>
      <label class="row"><span>自動播放下一張</span><input v-model="prefs.auto.value" type="checkbox" /></label>
      <label class="row"><span>影片預設靜音</span><input v-model="prefs.muted.value" type="checkbox" /></label>
    </section>

    <section v-if="me?.nsfw" class="group">
      <h2>NSFW</h2>
      <label class="row"><span>顯示 NSFW 內容</span><input type="checkbox" :checked="me.show_nsfw" @change="setNsfw" /></label>
      <p>打開後，推薦、相簿和喜歡的上方會有切換鈕，兩邊不會混在一起。每次打開網站都從一般內容開始。</p>
    </section>

    <section class="group">
      <h2>這台裝置的快取</h2>
      <div v-if="onDevice" class="row">
        <span>{{ onDevice.files }} 張圖，{{ bytes(onDevice.used) }}</span>
        <button class="btn" :disabled="!onDevice.files" @click="clearDevice">清除</button>
      </div>
      <p v-else>用 https 開啟時，看過的圖會留在裝置上。目前使用瀏覽器的一般快取。</p>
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
