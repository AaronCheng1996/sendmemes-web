import { msg, t } from './i18n'

export interface Media {
  id: string
  kind: 'image' | 'video'
  name: string
  size: number
  /** Changes when the file's content does; part of every media URL. */
  v: string
  album_id: string
  album_name: string
}

export interface Album {
  id: string
  name: string
  folder: string
  /** The bot's send mode. */
  mode: string
  /** How to show the album: "grid", "reader", or the id of a renderer a
   *  plugin registers. Absent from a server older than it. */
  display?: string
  /** The album's free-form settings for renderers and plugins. */
  attributes?: Record<string, unknown>
  count: number
  likes: number
  nsfw: boolean
  updated_at: string
  cover: Media | null
}

/** A file an album's folder holds besides pictures and videos, such as an
 *  album.json, kept for plugins to read. */
export interface AlbumFile {
  name: string
  size: number
  updated_at: string
  /** Whether its text is kept, and so can be read. */
  has_content: boolean
  /** Why it is not, or why the library could not apply it. */
  error?: string
}

/** What an annotation worker found on one file: tags, a score, anything
 *  the worker chose. data is its own JSON. */
export interface Annotation {
  /** The file's id, as in AlbumDetail.media. */
  media: string
  kind: string
  data: Record<string, unknown>
  text?: string
}

export interface AlbumDetail extends Album {
  media: Media[]
  /** The album's sidecar files. Absent from a server older than them. */
  files?: AlbumFile[]
  /** Where this account left the album, or null. */
  progress: Progress | null
}

/** Where an account left an album, as the album is now. */
export interface Progress {
  /** The file it was on. */
  media: string
  /** That file's place in the album, from 0. */
  index: number
  /** The album's size. */
  count: number
  at: string
}

/** An album started and not finished. */
export interface Resume extends Album {
  progress: Progress
}

export interface FeedPage {
  date: string
  /** How many items at the start of the feed are today's picks. */
  daily: number
  items: Media[]
  next: string
}

/** A picture found by the text in it. */
export interface TextHit extends Media {
  /** The text read off the picture, a line to a line; cut short with … if long. */
  text: string
}

export interface TextPage {
  /** The newest first. */
  items: TextHit[]
  /** There were more than one search brings back: a longer query finds the rest. */
  more: boolean
}

export interface AlbumPage {
  items: Album[]
  total: number
  /** Only on the first page. */
  folders?: { path: string; count: number }[]
}

export interface CacheStats {
  name: string
  used: number
  cap: number
  files: number
  hits: number
  misses: number
  /** Files fetched ahead of being asked for. */
  prefetched: number
}

/** Fetching the day's picks and the covers ahead of need. */
export interface WarmStatus {
  enabled: boolean
  running: boolean
  /** What started the last run: sync, daily or manual. */
  reason: string
  started_at: string
  finished_at: string
  planned: number
  done: number
  fetched: number
  failed: number
  bytes: number
  error: string
}

/** Who is signed in. */
export interface Me {
  id: string
  name: string
  admin: boolean
  /** May see NSFW albums, and so has a switch for it. */
  nsfw: boolean
  /** That switch is on. */
  show_nsfw: boolean
  /** Ids of hearted files. */
  saved: string[]
}

export interface User {
  id: string
  name: string
  admin: boolean
  nsfw: boolean
  disabled: boolean
  created_at: string
  seen_at: string
}

export interface Invite {
  id: string
  note: string
  admin: boolean
  nsfw: boolean
  expires_at: string
  /** Only when it has just been made. */
  token?: string
}

/** A folder found in the plugins folder; error says why it is not loaded. */
export interface PluginStatus {
  id: string
  name: string
  version: string
  description?: string
  folder: string
  error?: string
  disabled?: boolean
}

export interface Status {
  source: string
  albums: number
  nsfw_albums: number
  media: number
  synced_at: string
  sync_error: string
  cache: CacheStats[]
  warm: WarmStatus
  push: PushStatus
  /** Absent from a server older than plugins. */
  plugins?: { dir: string; items: PluginStatus[] }
}

/** Notifications of new albums. */
export interface PushStatus {
  enabled: boolean
  /** Why it is not enabled, when push.json could not be read. */
  error?: string
  devices: number
  /** The last time news went out. */
  sent_at: string
  sent: number
  failed: number
  removed: number
  last_error?: string
}

/** A device's subscription as the browser gives it, and what it asked for. */
export interface PushSubscriptionJSON {
  endpoint: string
  keys: { p256dh: string; auth: string }
  nsfw: boolean
  lang: string
}

/** A file someone has looked at. */
export interface Seen extends Media {
  seen_at: string
}

export type Sort = 'recent' | 'popular' | 'name' | 'size'
export type Variant = 'thumb' | 'view' | 'orig'
/** Which half of the library: the ordinary albums, or the NSFW ones. */
export type Room = '' | 'nsfw'

/** What to do when the session has run out. main.ts points it at the login page. */
export const session = { expired: () => {} }

/** The server's errors, put into words. */
const MESSAGES: Record<string, string> = {
  'wrong name or password': msg('Wrong name or password.'),
  'too many attempts': msg('Too many tries. Wait 15 minutes and try again.'),
  'invitation not valid': msg('This link has been used or has expired.'),
  'name not allowed': msg('Use up to 24 letters or digits for a name, without spaces.'),
  'name taken': msg('That name is taken.'),
  'password too short': msg('The password needs at least 8 characters.'),
  'sign in first': msg('Please sign in first.'),
  'album not found': msg('That album does not exist.'),
  'not found': msg('That does not exist (any more).'),
  'no such file': msg('The album has no such file, or its text is not kept.'),
  'the library could not be read': msg('The library could not be read.'),
  'text search is not available': msg('Searching the text in pictures is not available here.'),
  'search failed': msg('The search failed.'),
  'the library is empty': msg('There are no albums here yet.'),
  'sync failed': msg('The sync failed.'),
  'could not save': msg('The server could not save that.'),
  'invalid request': msg('The server did not understand that.'),
  'admins only': msg('Only admins can do that.'),
  'not your own account': msg('Not on your own account.'),
  'warming the cache is turned off': msg('Fetching ahead is turned off.'),
  'notifications are turned off': msg('Notifications are turned off on this server.'),
  'push service not allowed': msg("This browser's push service is not one the site knows."),
  'invalid subscription keys': msg('The browser gave an unusable subscription. Try again.'),
  'this device is not subscribed': msg('This device is not subscribed any more. Turn notifications on again.'),
  'the push service refused the notification': msg("The browser's push service did not take the notification."),
}

/** Fetches path, turning a failure into an Error in the app's language. */
async function request(path: string, init?: RequestInit): Promise<Response> {
  let res: Response
  try {
    res = await fetch(path, init)
  } catch {
    throw new Error(t("Can't reach the server."))
  }
  if (res.status === 401) session.expired()
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as { error?: string }
    const known = MESSAGES[body.error ?? '']
    // Anything unforeseen is still said in the app's language, with the
    // server's own words after it for whoever has to look into it.
    throw new Error(known ? t(known) : t('Something went wrong ({detail}).', { detail: body.error ?? res.status }))
  }
  return res
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await request(path, init)
  return (res.status === 204 ? undefined : await res.json()) as T
}

function send<T = void>(method: string, path: string, body?: unknown) {
  return call<T>(path, { method, body: body === undefined ? undefined : JSON.stringify(body) })
}

const query = (q: Record<string, string | number>) =>
  new URLSearchParams(Object.entries(q).map(([k, v]) => [k, String(v)])).toString()

export const api = {
  /** text_search: the library can be searched by the text in the pictures. */
  session: () => call<{ user: Me | null; text_search?: boolean }>('/api/session'),
  login: (name: string, password: string) => send('POST', '/api/login', { name, password }),
  logout: () => send('POST', '/api/logout'),
  /** The name is whose password the link resets, or empty for a new account. */
  invite: (token: string) => send<{ name: string }>('POST', '/api/invite', { token }),
  join: (token: string, name: string, password: string) => send('POST', '/api/join', { token, name, password }),
  showNsfw: (on: boolean) => send('PATCH', '/api/me', { show_nsfw: on }),
  changePassword: (old: string, next: string) => send('POST', '/api/me/password', { old, new: next }),

  saved: (room: Room) => call<{ items: Media[] }>(`/api/saved?${query({ room })}`),
  save: (id: string) => send('PUT', `/api/saved/${id}`),
  unsave: (id: string) => send('DELETE', `/api/saved/${id}`),
  feed: (room: Room, cursor: string, limit: number) => call<FeedPage>(`/api/feed?${query({ room, cursor, limit })}`),
  /** Files that have been on screen, the most recent last. */
  seen: (ids: string[]) => send('POST', '/api/seen', { ids }),
  history: (room: Room, offset: number, limit: number) => call<{ items: Seen[]; total: number }>(`/api/history?${query({ room, offset, limit })}`),
  forgetHistory: () => send('DELETE', '/api/history'),
  albums: (q: { room: Room; q: string; folder: string; sort: Sort; offset: number; limit: number }) =>
    call<AlbumPage>(`/api/albums?${query(q)}`),
  album: (id: string) => call<AlbumDetail>(`/api/albums/${id}`),
  /** What annotation workers found on an album's files, of one kind or all. */
  albumAnnotations: (id: string, kind = '') =>
    call<{ items: Annotation[] }>(`/api/albums/${encodeURIComponent(id)}/annotations?${query({ kind })}`),
  /** The text of one of an album's sidecar files. */
  albumFile: async (id: string, name: string) =>
    (await request(`/api/albums/${encodeURIComponent(id)}/files/${encodeURIComponent(name)}`)).text(),
  /** Bytes of one of an album's sidecar files: all of it, or length bytes
   *  from offset (to its end without a length). */
  albumFileBytes: async (id: string, name: string, offset = 0, length?: number): Promise<ArrayBuffer> => {
    if (offset < 0 || (length !== undefined && length < 0)) throw new RangeError('offset and length cannot be negative')
    if (length === 0) return new ArrayBuffer(0)
    const ranged = offset > 0 || length !== undefined
    const end = length === undefined ? '' : String(offset + length - 1)
    const res = await request(albumFileUrl(id, name), ranged ? { headers: { Range: `bytes=${offset}-${end}` } } : undefined)
    const body = await res.arrayBuffer()
    // A server may answer a range with the whole file.
    return ranged && res.status === 200 ? body.slice(offset, length === undefined ? undefined : offset + length) : body
  },
  randomAlbum: (room: Room) => call<{ id: string }>(`/api/albums/random?${query({ room })}`),
  /** Pictures by the text in them. The server does the matching, so q goes as typed. */
  searchText: (room: Room, q: string, signal?: AbortSignal) => call<TextPage>(`/api/search?${query({ room, q })}`, { signal }),
  /** Albums started and not finished, the most recently looked at first. */
  progress: (room: Room) => call<{ items: Resume[] }>(`/api/progress?${query({ room })}`),
  setProgress: (album: string, media: string) => send('PUT', progressPath(album), { media }),
  clearProgress: (album: string) => send('DELETE', progressPath(album)),
  /** The plugins to load, with where their files are. */
  plugins: () => call<{ items: { id: string; name: string; version: string; entry: string; styles: string[] }[]; api: number }>('/api/plugins'),

  /** The key to subscribe with; empty when the server has notifications off. */
  pushKey: () => call<{ key: string }>('/api/push'),
  subscribe: (sub: PushSubscriptionJSON) => send('POST', '/api/push', sub),
  unsubscribe: (endpoint: string) => send('DELETE', '/api/push', { endpoint }),
  testPush: (endpoint: string) => send('POST', '/api/push/test', { endpoint }),
}

export const admin = {
  people: () => call<{ users: User[]; invites: Invite[] }>('/api/admin/people'),
  invite: (note: string, nsfw: boolean) => send<Invite>('POST', '/api/admin/invites', { note, nsfw }),
  revoke: (id: string) => send('DELETE', `/api/admin/invites/${id}`),
  edit: (id: string, change: Partial<Pick<User, 'admin' | 'nsfw' | 'disabled'>>) => send('PATCH', `/api/admin/users/${id}`, change),
  remove: (id: string) => send('DELETE', `/api/admin/users/${id}`),
  reset: (id: string) => send<Invite>('POST', `/api/admin/users/${id}/reset`),
  status: () => call<Status>('/api/admin/status'),
  sync: () => send('POST', '/api/admin/sync'),
  warm: () => send('POST', '/api/admin/warm'),
  setPlugin: (id: string, enabled: boolean) => send('PATCH', `/api/admin/plugins/${encodeURIComponent(id)}`, { enabled }),
}

export const progressPath = (album: string) => `/api/progress/${encodeURIComponent(album)}`

/** Where one of an album's sidecar files is served as stored. */
export function albumFileUrl(albumID: string, name: string): string {
  return `/api/albums/${encodeURIComponent(albumID)}/files/${encodeURIComponent(name)}/raw`
}

export function mediaUrl(m: Media, variant: Variant): string {
  return `/media/${m.id}/${variant}?v=${m.v}`
}
