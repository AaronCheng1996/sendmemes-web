<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'

import AppIcon from '../components/AppIcon.vue'
import { loadMe, me } from '../lib/account'
import { admin, type CacheStats, type Invite, type Status, type User } from '../lib/api'
import { ago, exact, locale, msg, t } from '../lib/i18n'
import { bytes, toast } from '../lib/ui'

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
    show(who ? t('Invitation for {name}', { name: who }) : t('Invitation link'), await admin.invite(who, nsfw.value))
    note.value = ''
    nsfw.value = false
  })

const reset = (u: User) => attempt(async () => show(t('New password link for {name}', { name: u.name }), await admin.reset(u.id)))

async function copy() {
  try {
    await navigator.clipboard.writeText(link.value!.url)
    toast(t('Link copied'))
  } catch {
    toast(t("Couldn't copy it. Long-press the link instead."))
  }
}

// --- people ---------------------------------------------------------------------

const edit = (u: User, change: Parameters<typeof admin.edit>[1]) =>
  attempt(async () => {
    await admin.edit(u.id, change)
    if (u.id === me.value?.id) await loadMe()
  })

function remove(u: User) {
  if (window.confirm(t("Delete {name}'s account? Their likes go with it.", { name: u.name }))) void attempt(() => admin.remove(u.id))
}

const seen = (u: User) => (u.disabled ? t('disabled') : t('seen {ago}', { ago: ago(u.seen_at) }))

// --- the collection ---------------------------------------------------------------

const POOLS: Record<string, string> = { thumbs: msg('Thumbnails'), media: msg('Pictures and videos') }
/** How many files a pool holds, and how often what was asked for was there. */
function poolLine(c: CacheStats) {
  const asked = c.hits + c.misses
  if (!asked) return t('{n} file|{n} files', { n: c.files })
  const rate = `${Math.round((c.hits / asked) * 100)}%`
  return t('{n} file, {rate} found in the cache|{n} files, {rate} found in the cache', { n: c.files, rate })
}
const syncing = ref(false)

// While a warm-up runs, its progress is fetched every couple of seconds.
const warm = computed(() => status.value?.warm)
let polling = 0
watch(
  () => warm.value?.running,
  (running) => {
    window.clearTimeout(polling)
    if (running) polling = window.setTimeout(refreshStatus, 2000)
  },
)
async function refreshStatus() {
  try {
    status.value = await admin.status()
  } catch {
    // The next look at the page will say what is wrong.
  }
  if (status.value?.warm.running) polling = window.setTimeout(refreshStatus, 2000)
}
onBeforeUnmount(() => window.clearTimeout(polling))

async function warmNow() {
  try {
    await admin.warm()
  } catch (err) {
    toast((err as Error).message)
  }
  window.setTimeout(refreshStatus, 300)
}

/** The plugin being switched, while the request is out. */
const switching = ref('')

async function setPlugin(id: string, on: boolean) {
  switching.value = id
  try {
    await admin.setPlugin(id, on)
    status.value = await admin.status()
    toast(on ? t('Turned on; it loads on the next page load.') : t('Turned off from the next page load.'))
  } catch (err) {
    toast((err as Error).message)
  } finally {
    switching.value = ''
  }
}

async function sync() {
  syncing.value = true
  await attempt(async () => {
    await admin.sync()
    toast(t('Synced'))
  })
  syncing.value = false
}
</script>

<template>
  <main class="page">
    <header class="topbar">
      <button class="iconbtn" :aria-label="t('Back')" @click="router.push('/settings')"><AppIcon name="back" /></button>
      <h1>{{ t('Friends and the collection') }}</h1>
    </header>
    <div v-if="error" class="state">
      <strong>{{ t("Couldn't load") }}</strong>{{ error }}
      <button class="btn" @click="load"><AppIcon name="refresh" :size="18" />{{ t('Try again') }}</button>
    </div>

    <section v-if="link" class="group link">
      <h2>{{ link.title }}</h2>
      <code>{{ link.url }}</code>
      <button class="btn btn--primary" @click="copy"><AppIcon name="copy" :size="18" />{{ t('Copy link') }}</button>
      <p>{{ t("It works once, for 7 days. Once you leave this page it can't be shown again.") }}</p>
    </section>

    <section class="group">
      <h2>{{ t('Invite a friend') }}</h2>
      <form @submit.prevent="invite">
        <input v-model="note" class="field" :placeholder="t('Who is it for? (a note for you)')" :aria-label="t('Who is it for?')" maxlength="60" />
        <label class="row"><span>{{ t('May see NSFW') }}</span><input v-model="nsfw" type="checkbox" /></label>
        <button class="btn btn--primary"><AppIcon name="people" :size="18" />{{ t('Make an invitation link') }}</button>
      </form>
      <div v-for="i in invites" :key="i.id" class="row invite">
        <span>
          {{ i.note || (i.admin ? t('Admin') : t('Unnamed invitation')) }}
          <small>{{ i.nsfw ? 'NSFW · ' : '' }}{{ t('expires {date}', { date: new Date(i.expires_at).toLocaleDateString(locale) }) }}</small>
        </span>
        <button class="btn" @click="attempt(() => admin.revoke(i.id))">{{ t('Withdraw') }}</button>
      </div>
    </section>

    <section class="group">
      <h2>{{ t('Accounts') }}</h2>
      <details v-for="u in users" :key="u.id" class="user" :class="{ 'user--off': u.disabled }">
        <summary class="row">
          <span>
            <b>{{ u.name }}</b> <small>{{ u.id === me?.id ? t('you') : seen(u) }}</small>
          </span>
          <span class="tags">
            <i v-if="u.admin">{{ t('Admin') }}</i>
            <i v-if="u.nsfw" class="tags__nsfw">NSFW</i>
            <AppIcon name="down" :size="18" />
          </span>
        </summary>
        <label class="row"><span>{{ t('May see NSFW') }}</span><input type="checkbox" :checked="u.nsfw" @change="edit(u, { nsfw: !u.nsfw })" /></label>
        <template v-if="u.id !== me?.id">
          <label class="row"><span>{{ t('Admin') }}</span><input type="checkbox" :checked="u.admin" @change="edit(u, { admin: !u.admin })" /></label>
          <div class="actions">
            <button class="btn" @click="reset(u)">{{ t('New password link') }}</button>
            <button class="btn" @click="edit(u, { disabled: !u.disabled })">{{ u.disabled ? t('Enable') : t('Disable') }}</button>
            <button class="btn btn--danger" @click="remove(u)">{{ t('Delete') }}</button>
          </div>
        </template>
      </details>
    </section>

    <section v-if="status" class="group">
      <h2>{{ t('Collection') }}</h2>
      <div class="row"><span>{{ t('Albums') }}</span><b>{{ status.albums }}</b></div>
      <div class="row"><span>{{ t('of which NSFW') }}</span><b>{{ status.nsfw_albums }}</b></div>
      <div class="row"><span>{{ t('Pictures and videos') }}</span><b>{{ status.media }}</b></div>
      <div class="row">
        <span>{{ t('Last sync') }} <small>{{ new Date(status.synced_at).getFullYear() > 2000 ? ago(status.synced_at) : t('not yet') }}</small></span>
        <button class="btn" :disabled="syncing" @click="sync"><AppIcon name="refresh" :size="18" />{{ syncing ? t('Syncing') : t('Sync now') }}</button>
      </div>
      <p v-if="status.sync_error" class="warn">{{ t('The last sync failed, so this is the library as it was: {error}', { error: status.sync_error }) }}</p>
    </section>

    <section v-if="status" class="group">
      <h2>{{ t('Cache on the server') }}</h2>
      <div v-for="c in status.cache" :key="c.name" class="pool">
        <div class="row"><span>{{ POOLS[c.name] ? t(POOLS[c.name]!) : c.name }}</span><b>{{ bytes(c.used) }} / {{ bytes(c.cap) }}</b></div>
        <div class="meter"><i :style="{ width: `${Math.max(0.5, (c.used / c.cap) * 100)}%` }" /></div>
        <small>{{ poolLine(c) }}</small>
      </div>

      <div v-if="warm" class="pool warm">
        <div class="row">
          <span>{{ t('Fetched ahead') }}</span>
          <button v-if="warm.enabled" class="btn" :disabled="warm.running" @click="warmNow">
            <AppIcon name="download" :size="18" />{{ warm.running ? t('Fetching') : t('Fetch now') }}
          </button>
        </div>
        <template v-if="!warm.enabled">
          <small>{{ t('Turned off with CACHE_WARM.') }}</small>
        </template>
        <template v-else-if="warm.running">
          <div class="meter"><i :style="{ width: `${Math.max(0.5, (warm.done / Math.max(1, warm.planned)) * 100)}%` }" /></div>
          <small>{{ t("Today's picks, the covers and each album's first screen: {done} of {planned}", { done: warm.done, planned: warm.planned }) }}</small>
        </template>
        <template v-else-if="warm.finished_at && new Date(warm.finished_at).getFullYear() > 2000">
          <small>
            {{ t('{fetched} fetched ({size}), {cached} already here, {failed} failed', {
              fetched: warm.fetched, size: bytes(warm.bytes), cached: warm.done - warm.fetched - warm.failed, failed: warm.failed,
            }) }}
            · <span :title="exact(warm.finished_at)">{{ ago(warm.finished_at) }}</span>
          </small>
          <p v-if="warm.error" class="warn">{{ warm.error }}</p>
        </template>
        <small v-else>{{ t("Today's picks, the covers and each album's first screen are fetched after each sync and at midnight.") }}</small>
      </div>
    </section>

    <section v-if="status?.push" class="group">
      <h2>{{ t('Notifications') }}</h2>
      <template v-if="status.push.enabled">
        <div class="row"><span>{{ t('Devices that asked for them') }}</span><b>{{ status.push.devices }}</b></div>
        <div v-if="new Date(status.push.sent_at).getFullYear() > 2000" class="row">
          <span>{{ t('Last news') }} <small :title="exact(status.push.sent_at)">{{ ago(status.push.sent_at) }}</small></span>
          <small>{{ t('{sent} sent, {failed} failed', { sent: status.push.sent, failed: status.push.failed }) }}</small>
        </div>
        <p v-if="status.push.last_error" class="warn">{{ status.push.last_error }}</p>
      </template>
      <p v-else-if="status.push.error" class="warn">{{ t('Notifications are off: {error}', { error: status.push.error }) }}</p>
      <p v-else>{{ t('Notifications are turned off on this server.') }}</p>
    </section>

    <section v-if="status?.plugins" class="group">
      <h2>{{ t('Plugins') }}</h2>
      <div v-for="p in status.plugins.items" :key="p.folder" class="pool">
        <div class="row">
          <span>{{ p.name || p.folder }} <small v-if="p.version">{{ p.version }}</small></span>
          <button v-if="!p.error" class="btn" :disabled="switching === p.id" @click="setPlugin(p.id, !!p.disabled)">
            {{ p.disabled ? t('Turn on') : t('Turn off') }}
          </button>
        </div>
        <small>{{ p.id || p.folder }}<template v-if="p.description"> · {{ p.description }}</template></small>
        <p v-if="p.disabled">{{ t('Turned off: nobody loads it until it is turned on again.') }}</p>
        <p v-if="p.error" class="warn">{{ t('Not loaded: {error}', { error: p.error }) }}</p>
      </div>
      <p v-if="!status.plugins.items.length">{{ t('None installed. A plugin is a folder with a plugin.json in {dir}.', { dir: status.plugins.dir }) }}</p>
      <small v-else>{{ t('Installed in {dir}; changes there show up within seconds, on the next page load.', { dir: status.plugins.dir }) }}</small>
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
