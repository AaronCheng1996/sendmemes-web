<script setup lang="ts">
import { ref, shallowRef } from 'vue'
import { useRouter } from 'vue-router'

import AppIcon from '../components/AppIcon.vue'
import { loadMe, me } from '../lib/account'
import { admin, type CacheStats, type Invite, type Status, type User } from '../lib/api'
import { ago, bytes, toast } from '../lib/ui'

const router = useRouter()
const users = shallowRef<User[]>([])
const invites = shallowRef<Invite[]>([])
const status = shallowRef<Status | null>(null)
const error = ref('')

async function load() {
  error.value = ''
  try {
    const [people, st] = await Promise.all([admin.people(), admin.status()])
    users.value = people.users
    invites.value = people.invites
    status.value = st
  } catch (err) {
    error.value = (err as Error).message
  }
}
void load()

async function attempt(action: () => Promise<unknown>) {
  try {
    await action()
  } catch (err) {
    toast((err as Error).message)
  }
  await load()
}

// --- links ----------------------------------------------------------------------

/** The link just made. It cannot be shown again. */
const link = ref<{ title: string; url: string } | null>(null)
const note = ref('')
const nsfw = ref(false)

function show(title: string, made: Invite) {
  link.value = { title, url: `${window.location.origin}/join#${made.token}` }
  window.scrollTo({ top: 0, behavior: 'smooth' })
}

const invite = () =>
  attempt(async () => {
    const who = note.value.trim()
    show(who ? `給 ${who} 的邀請連結` : '邀請連結', await admin.invite(who, nsfw.value))
    note.value = ''
    nsfw.value = false
  })

const reset = (u: User) => attempt(async () => show(`${u.name} 的重設密碼連結`, await admin.reset(u.id)))

async function copy() {
  try {
    await navigator.clipboard.writeText(link.value!.url)
    toast('已複製連結')
  } catch {
    toast('沒辦法自動複製，請長按連結')
  }
}

// --- people ---------------------------------------------------------------------

const edit = (u: User, change: Parameters<typeof admin.edit>[1]) =>
  attempt(async () => {
    await admin.edit(u.id, change)
    if (u.id === me.value?.id) await loadMe()
  })

function remove(u: User) {
  if (window.confirm(`刪除 ${u.name} 的帳號？按過的喜歡也會一起刪掉。`)) void attempt(() => admin.remove(u.id))
}

const seen = (u: User) => (u.disabled ? '已停用' : `${ago(u.seen_at)}登入`)

// --- the collection ---------------------------------------------------------------

const POOLS: Record<string, string> = { thumbs: '縮圖', media: '原圖與影片' }
const hitRate = (c: CacheStats) => (c.hits + c.misses ? `${Math.round((c.hits / (c.hits + c.misses)) * 100)}%` : '–')
const syncing = ref(false)

async function sync() {
  syncing.value = true
  await attempt(async () => {
    await admin.sync()
    toast('同步完成')
  })
  syncing.value = false
}
</script>

<template>
  <main class="page">
    <header class="topbar">
      <button class="iconbtn" aria-label="返回" @click="router.push('/settings')"><AppIcon name="back" /></button>
      <h1>管理</h1>
    </header>
    <div v-if="error" class="state">
      <strong>載入失敗</strong>{{ error }}
      <button class="btn" @click="load"><AppIcon name="refresh" :size="18" />再試一次</button>
    </div>

    <section v-if="link" class="group link">
      <h2>{{ link.title }}</h2>
      <code>{{ link.url }}</code>
      <button class="btn btn--primary" @click="copy"><AppIcon name="copy" :size="18" />複製連結</button>
      <p>只能用一次，7 天內有效。離開這一頁就看不到了。</p>
    </section>

    <section class="group">
      <h2>邀請朋友</h2>
      <form @submit.prevent="invite">
        <input v-model="note" class="field" placeholder="給誰的？（自己看的備註）" aria-label="給誰的" maxlength="60" />
        <label class="row"><span>可以看 NSFW</span><input v-model="nsfw" type="checkbox" /></label>
        <button class="btn btn--primary"><AppIcon name="people" :size="18" />產生邀請連結</button>
      </form>
      <div v-for="i in invites" :key="i.id" class="row invite">
        <span>
          {{ i.note || (i.admin ? '管理員' : '未命名的邀請') }}
          <small>{{ i.nsfw ? 'NSFW　' : '' }}{{ new Date(i.expires_at).toLocaleDateString('zh-TW') }} 到期</small>
        </span>
        <button class="btn" @click="attempt(() => admin.revoke(i.id))">收回</button>
      </div>
    </section>

    <section class="group">
      <h2>帳號</h2>
      <details v-for="u in users" :key="u.id" class="user" :class="{ 'user--off': u.disabled }">
        <summary class="row">
          <span>
            <b>{{ u.name }}</b> <small>{{ u.id === me?.id ? '你' : seen(u) }}</small>
          </span>
          <span class="tags">
            <i v-if="u.admin">管理員</i>
            <i v-if="u.nsfw" class="tags__nsfw">NSFW</i>
            <AppIcon name="down" :size="18" />
          </span>
        </summary>
        <label class="row"><span>可以看 NSFW</span><input type="checkbox" :checked="u.nsfw" @change="edit(u, { nsfw: !u.nsfw })" /></label>
        <template v-if="u.id !== me?.id">
          <label class="row"><span>管理員</span><input type="checkbox" :checked="u.admin" @change="edit(u, { admin: !u.admin })" /></label>
          <div class="actions">
            <button class="btn" @click="reset(u)">重設密碼</button>
            <button class="btn" @click="edit(u, { disabled: !u.disabled })">{{ u.disabled ? '重新啟用' : '停用' }}</button>
            <button class="btn btn--danger" @click="remove(u)">刪除</button>
          </div>
        </template>
      </details>
    </section>

    <section v-if="status" class="group">
      <h2>收藏</h2>
      <div class="row"><span>相簿</span><b>{{ status.albums }}</b></div>
      <div class="row"><span>其中 NSFW</span><b>{{ status.nsfw_albums }}</b></div>
      <div class="row"><span>圖片與影片</span><b>{{ status.media }}</b></div>
      <div class="row">
        <span>上次同步 <small>{{ new Date(status.synced_at).getFullYear() > 2000 ? ago(status.synced_at) : '尚未同步' }}</small></span>
        <button class="btn" :disabled="syncing" @click="sync"><AppIcon name="refresh" :size="18" />{{ syncing ? '同步中' : '立即同步' }}</button>
      </div>
      <p v-if="status.sync_error" class="warn">同步失敗，目前顯示的是上次的內容：{{ status.sync_error }}</p>
    </section>

    <section v-if="status" class="group">
      <h2>伺服器快取</h2>
      <div v-for="c in status.cache" :key="c.name" class="pool">
        <div class="row"><span>{{ POOLS[c.name] ?? c.name }}</span><b>{{ bytes(c.used) }} / {{ bytes(c.cap) }}</b></div>
        <div class="meter"><i :style="{ width: `${Math.max(0.5, (c.used / c.cap) * 100)}%` }" /></div>
        <small>{{ c.files }} 個檔案，命中率 {{ hitRate(c) }}</small>
      </div>
    </section>
  </main>
</template>

<style scoped>
h1 {
  font-size: var(--fs-lg);
  font-weight: 800;
}

form,
.link {
  display: grid;
  gap: var(--sp-2);
}

.link {
  border: 1px solid var(--accent);
}

code {
  overflow-wrap: anywhere;
  font-size: var(--fs-sm);
  user-select: all;
}

.invite {
  margin-top: var(--sp-3);
  padding-top: var(--sp-3);
  border-top: 1px solid var(--line);
}

.invite small {
  display: block;
}

.user + .user {
  border-top: 1px solid var(--line);
}

.user--off b {
  opacity: 0.5;
  text-decoration: line-through;
}

.user[open] {
  padding-bottom: var(--sp-3);
}

summary {
  list-style: none;
  cursor: pointer;
}

summary::-webkit-details-marker {
  display: none;
}

.user[open] summary svg {
  transform: rotate(180deg);
}

.tags {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  color: var(--muted);
}

.tags i {
  padding: 1px 8px;
  border-radius: var(--r-pill);
  background: var(--surface-2);
  color: var(--text-soft);
  font-size: var(--fs-xs);
  font-style: normal;
  font-weight: 700;
}

.tags .tags__nsfw {
  background: var(--like);
  color: var(--black);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-2);
  padding-top: var(--sp-2);
}

.pool + .pool {
  margin-top: var(--sp-3);
}

.meter {
  height: 8px;
  border-radius: var(--r-pill);
  overflow: hidden;
  background: var(--surface-2);
}

.meter i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--accent);
}

.group p.warn {
  color: var(--danger);
}
</style>
