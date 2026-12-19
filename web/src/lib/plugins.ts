// Plugins: ES modules installed on the server (PLUGINS_DIR) that show albums
// in their own way. Each one's default export is called once with the API
// below. A plugin that fails to load, or throws, costs only itself: the page
// carries on with what it has built in. docs/plugins.md describes the API.
import { ref } from 'vue'

import { api, mediaUrl, type Album, type AlbumDetail, type AlbumFile, type Annotation, type Media, type Progress, type Variant } from './api'
import { lang } from './i18n'
import { toast } from './ui'

/** What a renderer or a slot is given to work with. */
export interface AlbumContext {
  /** The album, its files in album order. */
  album: AlbumDetail
  /** Where this account left the album, or null. */
  resume: Progress | null
  /** A file's URL: 'thumb' is small, 'view' fits a screen, 'orig' is as stored. */
  mediaUrl(m: Media, variant: Variant): string
  /** Opens the page's own viewer at a file, by its place in album.media. */
  open(index: number): void
  /** Notes that the account has got to this file, for "Continue from". */
  progress(m: Media): void
  /** The album's sidecar files: what its folder holds besides pictures and
   *  videos, such as an album.json. Empty when it has none. */
  files: AlbumFile[]
  /** Reads one of files by name, as text. Rejects when the album has no such
   *  file, or its text is not kept. */
  readFile(name: string): Promise<string>
  /** Reads one of files by name and parses it as JSON. */
  readJSON<T = unknown>(name: string): Promise<T>
  /** The URL of one of files as stored, whatever its size or content. It
   *  answers Range requests, and serves as the src of an img, video or audio. */
  fileUrl(name: string): string
  /** Reads one of files by name as bytes: all of it, or length bytes from
   *  offset (to its end when length is left out). */
  readBytes(name: string, offset?: number, length?: number): Promise<ArrayBuffer>
  /** What annotation workers found on the album's files, of one kind or
   *  every kind. Each names its file by id, as in album.media. */
  annotations(kind?: string): Promise<Annotation[]>
  /** The page's language: 'en' or 'zh'. */
  lang: string
}

/** What mount returns: undefined, or what to do when the album goes away. */
export type Cleanup = void | (() => void)

/** Shows a whole album in place of the grid or the strip. */
export interface AlbumRenderer {
  /** The display an album names to be shown by it (Albums → Settings in the dashboard). */
  id: string
  /** Shown on the button that turns it back on. */
  label?: string
  /** Claims albums that name no renderer, by what they hold: their attributes, folder or name. */
  match?(album: Album): boolean
  mount(el: HTMLElement, ctx: AlbumContext): Cleanup
}

/** The places on the album page a plugin can add to. */
export const SLOTS = ['album-head', 'album-foot'] as const
export type SlotName = (typeof SLOTS)[number]

/** Adds to a place on the album page. */
export interface SlotRenderer {
  /** Only for the albums it returns true for; every album without it. */
  match?(album: Album): boolean
  mount(el: HTMLElement, ctx: AlbumContext): Cleanup
}

/** What an action, a badge or a page is given beyond its own subject. */
export interface PageContext {
  mediaUrl(m: Media, variant: Variant): string
  /** Shows a short message at the bottom of the screen. */
  toast(text: string): void
  lang: string
}

/** A button in the viewer's bottom bar, beside Like, Share and Download. */
export interface ViewerAction {
  id: string
  /** Its tooltip and accessible name. */
  label: string
  /** An SVG path for a 24×24 box, drawn with a 2px stroke like the site's own icons. */
  icon?: string
  /** Only for the files it returns true for; every file without it. */
  match?(m: Media): boolean
  run(m: Media, ctx: PageContext): void | Promise<void>
}

/** A short label on album cards, such as a format's name. */
export interface AlbumBadge {
  match?(album: Album): boolean
  /** The label; nothing is shown for an empty one. */
  text(album: Album): string | null | undefined
}

/** A page of the plugin's own, at /p/<plugin id>/<path>, linked from Settings. */
export interface PluginPage {
  /** Lower-case letters, digits and '-'. */
  path: string
  title: string
  mount(el: HTMLElement, ctx: PageContext): Cleanup
}

/** What a plugin's default export is called with. Later versions only add to it. */
export interface PluginAPI {
  /** The API version; a plugin written for a newer one is not loaded. */
  version: 1
  /** The plugin's own id, from its plugin.json. */
  id: string
  /** The page's language when the plugin loaded: 'en' or 'zh'. */
  lang: string
  registerAlbumRenderer(r: AlbumRenderer): void
  registerSlot(slot: SlotName, s: SlotRenderer): void
  registerViewerAction(a: ViewerAction): void
  registerAlbumBadge(b: AlbumBadge): void
  registerPage(p: PluginPage): void
  mediaUrl(m: Media, variant: Variant): string
}

interface PluginInfo {
  id: string
  name: string
  version: string
  entry: string
  styles: string[]
}

const renderers = new Map<string, AlbumRenderer & { plugin: string }>()
const slots = new Map<SlotName, (SlotRenderer & { plugin: string })[]>()
const actions: (ViewerAction & { plugin: string })[] = []
const badges: (AlbumBadge & { plugin: string })[] = []
const pages: (PluginPage & { plugin: string })[] = []

/**
 * Goes up with every registration. Plugins load after the first screen has
 * rendered, so what lists them (the viewer's buttons, album cards) reads this
 * to render again once they are in.
 */
export const registered = ref(0)

/** What actions, badges and pages are handed. */
export const pageContext: PageContext = {
  mediaUrl,
  toast,
  get lang() {
    return lang.value
  },
}

function registerAlbumRenderer(plugin: string, r: AlbumRenderer) {
  if (!r || typeof r.id !== 'string' || typeof r.mount !== 'function') {
    console.error(`plugin ${plugin}: a renderer needs an id and a mount function`)
    return
  }
  if (renderers.has(r.id)) {
    console.error(`plugin ${plugin}: the renderer ${r.id} is already registered by ${renderers.get(r.id)?.plugin}`)
    return
  }
  renderers.set(r.id, { ...r, plugin })
  registered.value++
}

function registerViewerAction(plugin: string, a: ViewerAction) {
  if (!a || typeof a.label !== 'string' || typeof a.run !== 'function') {
    console.error(`plugin ${plugin}: a viewer action needs a label and a run function`)
    return
  }
  actions.push({ ...a, plugin })
  registered.value++
}

function registerAlbumBadge(plugin: string, b: AlbumBadge) {
  if (typeof b?.text !== 'function') {
    console.error(`plugin ${plugin}: an album badge needs a text function`)
    return
  }
  badges.push({ ...b, plugin })
  registered.value++
}

const PAGE_PATH = /^[a-z0-9][a-z0-9-]{0,63}$/

function registerPage(plugin: string, p: PluginPage) {
  if (!p || !PAGE_PATH.test(p.path) || typeof p.mount !== 'function') {
    console.error(`plugin ${plugin}: a page needs a path of a-z, 0-9 and '-', and a mount function`)
    return
  }
  if (pages.some((x) => x.plugin === plugin && x.path === p.path)) {
    console.error(`plugin ${plugin}: the page ${p.path} is already registered`)
    return
  }
  pages.push({ ...p, title: p.title || p.path, plugin })
  registered.value++
}

/** The viewer actions for a file. */
export function actionsFor(m: Media): (ViewerAction & { plugin: string })[] {
  void registered.value
  return actions.filter((a) => !a.match || matchesMedia(a, m))
}

/** The badges an album card shows. */
export function badgesFor(album: Album): string[] {
  void registered.value
  const out: string[] = []
  for (const b of badges) {
    if (b.match && !matches(b, album)) continue
    try {
      const text = b.text(album)
      if (text) out.push(String(text))
    } catch (err) {
      console.error(`plugin ${b.plugin}: badge failed`, err)
    }
  }
  return out
}

/** Every page plugins added, for Settings to link to. */
export function pluginPages(): (PluginPage & { plugin: string })[] {
  void registered.value
  return [...pages]
}

/** The page at /p/<plugin>/<path>, if one is registered. */
export function findPage(plugin: string, path: string) {
  return pages.find((p) => p.plugin === plugin && p.path === path) ?? null
}

/** Runs a viewer action, reporting a failure rather than throwing it. */
export async function runAction(a: ViewerAction & { plugin: string }, m: Media) {
  try {
    await a.run(m, pageContext)
  } catch (err) {
    console.error(`plugin ${a.plugin}: action ${a.id} failed`, err)
    toast(String((err as Error)?.message ?? err))
  }
}

function matchesMedia(a: ViewerAction & { plugin: string }, m: Media): boolean {
  try {
    return Boolean(a.match?.(m))
  } catch (err) {
    console.error(`plugin ${a.plugin}: match failed`, err)
    return false
  }
}

function registerSlot(plugin: string, slot: SlotName, s: SlotRenderer) {
  if (!SLOTS.includes(slot) || typeof s?.mount !== 'function') {
    console.error(`plugin ${plugin}: no slot ${String(slot)}, or no mount function; slots are ${SLOTS.join(', ')}`)
    return
  }
  slots.set(slot, [...(slots.get(slot) ?? []), { ...s, plugin }])
  registered.value++
}

/** Asks a plugin's match, taking a throw as no. */
function matches(x: { match?(a: Album): boolean; plugin: string }, album: Album): boolean {
  try {
    return Boolean(x.match?.(album))
  } catch (err) {
    console.error(`plugin ${x.plugin}: match failed`, err)
    return false
  }
}

/**
 * The renderer for an album: the one it names, else the first that claims
 * it, else none, and the page shows it as a grid or a strip.
 */
export function rendererFor(album: Album): (AlbumRenderer & { plugin: string }) | null {
  const named = album.display ? renderers.get(album.display) : undefined
  if (named) return named
  for (const r of renderers.values()) {
    if (r.match && matches(r, album)) return r
  }
  return null
}

/** What plugins add to a place on the page for this album. */
export function slotsFor(slot: SlotName, album: Album): (SlotRenderer & { plugin: string })[] {
  return (slots.get(slot) ?? []).filter((s) => !s.match || matches(s, album))
}

async function load(p: PluginInfo) {
  for (const href of p.styles) {
    const link = document.createElement('link')
    link.rel = 'stylesheet'
    link.href = href
    link.dataset.plugin = p.id
    document.head.append(link)
  }
  try {
    const mod = (await import(/* @vite-ignore */ p.entry)) as { default?: unknown; setup?: unknown }
    const setup = mod.default ?? mod.setup
    if (typeof setup !== 'function') throw new Error('its module has no default export to call')
    const pluginApi: PluginAPI = {
      version: 1,
      id: p.id,
      lang: lang.value,
      registerAlbumRenderer: (r) => registerAlbumRenderer(p.id, r),
      registerSlot: (slot, s) => registerSlot(p.id, slot, s),
      registerViewerAction: (a) => registerViewerAction(p.id, a),
      registerAlbumBadge: (b) => registerAlbumBadge(p.id, b),
      registerPage: (pg) => registerPage(p.id, pg),
      mediaUrl,
    }
    await (setup as (api: PluginAPI) => unknown)(pluginApi)
  } catch (err) {
    console.error(`plugin ${p.id} ${p.version} did not load`, err)
  }
}

let ready: Promise<void> | null = null

/**
 * Loads the server's plugins, once. Signed-in pages only: the list and the
 * files are not given to anyone else. A server too old to have plugins, or
 * one that cannot be reached, leaves the page as it is; the next call tries
 * again.
 */
export function loadPlugins(): Promise<void> {
  ready ??= api.plugins().then(
    (list) => Promise.all(list.items.map(load)).then(() => undefined),
    () => {
      ready = null
    },
  )
  return ready
}

/** loadPlugins, but never waiting longer than ms: a plugin must not hold up the page. */
export function pluginsReady(ms = 4000): Promise<void> {
  return Promise.race([loadPlugins(), new Promise<void>((resolve) => window.setTimeout(resolve, ms))])
}
