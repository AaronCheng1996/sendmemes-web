// Plugins: ES modules installed on the server (PLUGINS_DIR) that show albums
// in their own way. Each one's default export is called once with the API
// below. A plugin that fails to load, or throws, costs only itself: the page
// carries on with what it has built in. docs/plugins.md describes the API.
import { api, mediaUrl, type Album, type AlbumDetail, type Media, type Progress, type Variant } from './api'
import { lang } from './i18n'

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

/** What a plugin's default export is called with. */
export interface PluginAPI {
  /** The API version; a plugin written for a newer one is not loaded. */
  version: 1
  /** The plugin's own id, from its plugin.json. */
  id: string
  /** The page's language when the plugin loaded: 'en' or 'zh'. */
  lang: string
  registerAlbumRenderer(r: AlbumRenderer): void
  registerSlot(slot: SlotName, s: SlotRenderer): void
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
}

function registerSlot(plugin: string, slot: SlotName, s: SlotRenderer) {
  if (!SLOTS.includes(slot) || typeof s?.mount !== 'function') {
    console.error(`plugin ${plugin}: no slot ${String(slot)}, or no mount function; slots are ${SLOTS.join(', ')}`)
    return
  }
  slots.set(slot, [...(slots.get(slot) ?? []), { ...s, plugin }])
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
