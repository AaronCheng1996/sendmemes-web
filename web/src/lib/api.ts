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
  /** The bot's send mode. "Order" marks a comic. */
  mode: string
  count: number
  likes: number
  nsfw: boolean
  updated_at: string
  cover: Media | null
}

export interface AlbumDetail extends Album {
  media: Media[]
}

export interface FeedPage {
  date: string
  /** How many items at the start of the feed are today's picks. */
  daily: number
  items: Media[]
  next: string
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

export interface Status {
  source: string
  albums: number
  nsfw_albums: number
  media: number
  synced_at: string
  sync_error: string
  cache: CacheStats[]
}

export type Sort = 'recent' | 'popular' | 'name' | 'size'
export type Variant = 'thumb' | 'view' | 'orig'
/** Which half of the library: the ordinary albums, or the NSFW ones. */
export type Room = '' | 'nsfw'

/** What to do when the session has run out. main.ts points it at the login page. */
export const session = { expired: () => {} }

const MESSAGES: Record<string, string> = {
  'wrong name or password': '名稱或密碼不對',
  'too many attempts': '錯太多次了，過 15 分鐘再試',
  'invitation not valid': '這個連結已經用過或過期了',
  'name not allowed': '名稱請用 24 個字以內的文字或數字，不能有空格',
  'name taken': '這個名稱有人用了',
  'password too short': '密碼至少要 8 個字',
  'sign in first': '請先登入',
  'album not found': '找不到這本相簿',
  'the library is empty': '這裡還沒有相簿',
  'sync failed': '同步失敗',
  'could not save': '伺服器存不了資料',
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, init)
  } catch {
    throw new Error('連不上伺服器')
  }
  if (res.status === 401) session.expired()
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as { error?: string }
    throw new Error(MESSAGES[body.error ?? ''] ?? body.error ?? `伺服器回應 ${res.status}`)
  }
  return (res.status === 204 ? undefined : await res.json()) as T
}

function send<T = void>(method: string, path: string, body?: unknown) {
  return call<T>(path, { method, body: body === undefined ? undefined : JSON.stringify(body) })
}

const query = (q: Record<string, string | number>) =>
  new URLSearchParams(Object.entries(q).map(([k, v]) => [k, String(v)])).toString()

export const api = {
  session: () => call<{ user: Me | null }>('/api/session'),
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
  albums: (q: { room: Room; q: string; folder: string; sort: Sort; offset: number; limit: number }) =>
    call<AlbumPage>(`/api/albums?${query(q)}`),
  album: (id: string) => call<AlbumDetail>(`/api/albums/${id}`),
  randomAlbum: (room: Room) => call<{ id: string }>(`/api/albums/random?${query({ room })}`),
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
}

export function mediaUrl(m: Media, variant: Variant): string {
  return `/media/${m.id}/${variant}?v=${m.v}`
}
