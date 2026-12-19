# Plugins

A plugin changes how the site shows albums. It is a folder of JavaScript and
CSS on the server, so a format only you use can have its own view without
that view living in this repository.

A plugin can:

- **Render an album**: take over the album page from the grid and the strip.
- **Add to the album page**: put something above or below the files, such as
  notes, a chapter list or credits.
- **Add a button to the viewer**: beside Like, Share and Download, for one
  file at a time.
- **Label album cards**: a short badge on the cover in album lists.
- **Add a page of its own**: at `/p/<plugin id>/<path>`, linked from Settings.

Plugins run in every signed-in person's browser with that person's session,
the same as the site's own code. Install only what you wrote or have read.

## Installing

Plugins live in `PLUGINS_DIR`, which defaults to `plugins` inside `DATA_DIR`
(`/data/plugins` in the Docker image). Each plugin is a folder there that holds
a `plugin.json`:

```
/data/plugins/
  spread/
    plugin.json
    index.js
    spread.css
```

The site looks at the folder again every few seconds. A plugin that is added,
changed or removed takes effect the next time a page is loaded. Nothing needs
a restart.

With Docker, the simplest way to keep plugins outside the data volume is to
mount a folder and point `PLUGINS_DIR` at it:

```yaml
    environment:
      PLUGINS_DIR: /plugins
    volumes:
      - ./web-plugins:/plugins:ro
```

You can also copy a plugin into the data volume. The image has no shell, but
`docker cp` still works. The first time, copy the parent folder so the layout
comes out right:

```sh
docker cp ./plugins sendmemes-web:/data/plugins          # first time: makes /data/plugins/<each plugin>
docker cp ./plugins/spread sendmemes-web:/data/plugins/  # later: one plugin
```

The admin page (Admin → Plugins) lists every folder it found. A broken plugin
is listed with the reason it was not loaded. Each working plugin there can be
turned off and on again. That is remembered in `DATA_DIR/plugins.json`, outside
the plugins folder, and takes effect on the next page load.

## plugin.json

```json
{
  "id": "spread",
  "name": "Two-page spread",
  "version": "1.0.0",
  "description": "Shows a comic two pages at a time.",
  "entry": "index.js",
  "styles": ["spread.css"],
  "api": 1
}
```

| Field | |
|---|---|
| `id` | Lower-case letters, digits, `.`, `_`, `-`; up to 64 characters. It must be unique among the installed plugins. It becomes part of the URL `/plugins/<id>/…`. |
| `entry` | The ES module to import, relative to the folder; `.js` or `.mjs`. It may import other files in the folder with relative paths. |
| `styles` | Stylesheets to add to every page, relative to the folder. Optional. |
| `api` | The plugin API version it was written for. A plugin that asks for a newer version than the site offers is not loaded. Optional; the default is 1. |
| `name`, `version`, `description` | Shown on the admin page. |

Files are served only to signed-in people, and only from inside the plugin's
own folder. Hidden files (names that start with `.`) are never served.

## The module

The entry module's default export is called once, when the site starts, with
the plugin API:

```js
export default function setup(api) {
  api.registerAlbumRenderer({ id: 'spread', mount(el, ctx) { /* … */ } })
}
```

It may be `async`. A plugin that throws while loading is skipped, and the
reason is logged to the browser console. Plugins get at most a few seconds to
load before an album page opens without them.

### The API (version 1)

```ts
interface PluginAPI {
  version: 1
  id: string                      // this plugin's id
  lang: 'en' | 'zh'               // the page's language when it loaded
  registerAlbumRenderer(r: AlbumRenderer): void
  registerSlot(slot: 'album-head' | 'album-foot', s: SlotRenderer): void
  registerViewerAction(a: ViewerAction): void
  registerAlbumBadge(b: AlbumBadge): void
  registerPage(p: PluginPage): void
  mediaUrl(m: Media, variant: 'thumb' | 'view' | 'orig'): string
}

interface AlbumRenderer {
  id: string                      // the display an album names to use it
  label?: string                  // the tooltip on the button that turns it on and off
  match?(album: Album): boolean   // claims albums that name no renderer
  mount(el: HTMLElement, ctx: AlbumContext): void | (() => void)
}

interface SlotRenderer {
  match?(album: Album): boolean   // only these albums; without it, every album
  mount(el: HTMLElement, ctx: AlbumContext): void | (() => void)
}

interface AlbumContext {
  album: AlbumDetail              // see below; files in album order
  resume: Progress | null         // where this person left the album
  mediaUrl(m: Media, variant: 'thumb' | 'view' | 'orig'): string
  open(index: number): void       // the site's own viewer, at album.media[index]
  progress(m: Media): void        // "got this far", for Continue from…
  files: AlbumFile[]              // the album's sidecar files; see below
  readFile(name: string): Promise<string>   // one of files, as text
  readJSON(name: string): Promise<unknown>  // one of files, parsed
  fileUrl(name: string): string             // one of files as stored; see below
  readBytes(name: string, offset?: number, length?: number): Promise<ArrayBuffer>
  annotations(kind?: string): Promise<Annotation[]>  // what workers found; see below
  lang: 'en' | 'zh'
}
```

`mount` is given an empty element and owns everything inside it. If it returns
a function, the site calls that function when the album goes away, which
happens when the person leaves the page, opens another album, or switches the
view. Use it to remove listeners and timers.

An album, as `album` and `match` see it:

```ts
interface Album {
  id: string
  name: string
  folder: string                  // the folder holding it, e.g. "Media/Comics"
  mode: string                    // the bot's send mode
  display: string                 // "grid", "reader", or a renderer id
  attributes?: Record<string, unknown>   // free-form, set in the bot's dashboard
  count: number
  likes: number
  nsfw: boolean
  updated_at: string
  cover: Media | null
}

interface AlbumDetail extends Album {
  media: Media[]
  files?: AlbumFile[]             // absent from a site older than them
}

interface AlbumFile {
  name: string                    // e.g. "album.json"
  size: number
  updated_at: string
  has_content: boolean            // false: too large, or not text; readFile rejects, readBytes still reads it
  error?: string                  // why not, or why the bot could not apply it
}

interface Media {
  id: string
  kind: 'image' | 'video'
  name: string                    // the file name
  size: number
  album_id: string
  album_name: string
}
```

`mediaUrl` variants: `thumb` is a small square-ish preview, `view` fits a
screen, and `orig` is the file as stored. Use `orig` for video.

### Viewer buttons, badges and pages

```ts
interface ViewerAction {
  id: string
  label: string                   // the tooltip and accessible name
  icon?: string                   // an SVG path in a 24×24 box, stroked like the site's icons
  match?(m: Media): boolean       // only these files; without it, every file
  run(m: Media, ctx: PageContext): void | Promise<void>
}

interface AlbumBadge {
  match?(album: Album): boolean
  text(album: Album): string | null | undefined   // nothing is shown for an empty one
}

interface PluginPage {
  path: string                    // a-z, 0-9 and '-'; the page is /p/<plugin id>/<path>
  title: string                   // its heading, and its link in Settings
  mount(el: HTMLElement, ctx: PageContext): void | (() => void)
}

interface PageContext {
  mediaUrl(m: Media, variant: 'thumb' | 'view' | 'orig'): string
  toast(text: string): void       // a short message at the bottom of the screen
  lang: 'en' | 'zh'
}
```

A viewer button that throws, or whose promise fails, shows its error as a
toast. A badge is plain text, never HTML.

```js
api.registerViewerAction({
  id: 'copy-name',
  label: 'Copy the file name',
  icon: 'M9 9h11v11H9zM15 9V4H4v11h5',
  run: async (m, ctx) => {
    await navigator.clipboard.writeText(m.name)
    ctx.toast('Copied')
  },
})

api.registerAlbumBadge({
  match: (album) => album.attributes?.layout === 'spread',
  text: () => 'Spread',
})
```

## Which albums a renderer shows

The site checks these in order:

1. **The album names the renderer.** In the bot's dashboard, go to Albums →
   Settings → Viewer display → *Plugin renderer…* and enter the renderer's id.
2. **A renderer claims it.** Each renderer's `match` is asked, in the order the
   plugins loaded. The first that returns `true` shows the album. Matching on
   attributes keeps the choice with the album, for example
   `album.attributes?.layout === 'spread'`. Attributes are set in the same
   dashboard dialog, or in bulk with the batch editor.
3. **Otherwise** the album is shown as a grid or a strip, as it would be
   without plugins.

An album that names a renderer the site does not have falls back to step 3.
A renderer whose `mount` throws does too, and the person sees a short notice.
On an album a renderer shows, the ✦ button in the top bar switches between
the renderer and the ordinary view.

## Sidecar files

An album's folder can hold more than pictures and videos: a page list, notes,
a translation. The bot keeps the files its `sidecar_files` option names
(Settings → Folders and sidecar files; `album.json` alone by default) with
their album, and the site hands them to plugins as `ctx.files`. Their text is
kept when it is UTF-8 and at most 64 KiB; read it with `readFile` or
`readJSON`. A plugin that needs more than attributes can hold should put it in
a file like this rather than in attributes, which travel with every album
card.

A file too large or not text enough for its text to be kept can still be
read as stored. `ctx.readBytes(name)` reads all of it, and
`ctx.readBytes(name, offset, length)` reads `length` bytes from `offset` (to
the end without `length`), so a plugin can take one entry out of a large
archive without downloading the rest. `ctx.fileUrl(name)` is the file's own
URL: it answers `Range` requests, and serves as the `src` of an `<img>`,
`<video>` or `<audio>` when the file is one. Pictures and video are served as
their type, `.json` as JSON, `.txt` as text, and anything else as
`application/octet-stream`.

The first reads of a file go to the bot a range at a time while the site
fetches the whole file into its cache; later ones come from the cache. A bot
too old to stream files answers not found, so `readBytes` rejects. With the
site's own folder source, only `album.json` can be read this way.

```js
// The header of a store-only ZIP's first entry, then its data.
const head = new DataView(await ctx.readBytes('pack.zip', 0, 30))
const nameLength = head.getUint16(26, true)
const extraLength = head.getUint16(28, true)
const size = head.getUint32(18, true)
const data = await ctx.readBytes('pack.zip', 30 + nameLength + extraLength, size)
const url = URL.createObjectURL(new Blob([data], { type: 'image/webp' }))
```

`album.json` is also applied to its album by the bot (and by the site's own
folder source): its `display` sets the album's display, and its `attributes`
are merged into the album's. Anything else in it is left for plugins:

```json
{
  "display": "spread",
  "attributes": { "spread": { "direction": "rtl" } },
  "spreads": [[1, 2], [3], [4, 5]]
}
```

`mount` itself must not be `async`: what it returns is its cleanup, and a
promise is not one. Start the read inside it, and have the cleanup stop a late
answer from landing on an album that has gone:

```js
api.registerAlbumRenderer({
  id: 'spread',
  mount(el, ctx) {
    let gone = false
    const kept = ctx.files.some((f) => f.name === 'album.json' && f.has_content)
    const manifest = kept ? ctx.readJSON('album.json') : Promise.resolve({})
    manifest.then((m) => {
      if (!gone) layOut(el, ctx, m.spreads) // your own function
    })
    return () => {
      gone = true
    }
  },
})
```

## Annotations

Annotation workers run outside the bot and report what they find on each
file under a kind of their choosing (`tags`, `nsfw`, `characters`): see
"Annotation workers" in the bot's README. `ctx.annotations(kind)` lists the
results of one kind on the album's files, or of every kind when it is left
out. `data` is the worker's own JSON; `media` is the file's id, as in
`album.media`.

```ts
interface Annotation {
  media: string                   // a file id from album.media
  kind: string
  data: Record<string, unknown>
  text?: string                   // what the site's text search matches
}
```

```js
ctx.annotations('tags').then((found) => {
  const tags = new Map(found.map((a) => [a.media, a.data.tags]))
  // … show tags.get(m.id) beside each file m
})
```

## Slots

| Slot | Where |
|---|---|
| `album-head` | Under the album's title and details, above the files |
| `album-foot` | Below the files |

Slots are added in every view, the renderer's included.

```js
api.registerSlot('album-head', {
  match: (album) => typeof album.attributes?.notes === 'string',
  mount(el, ctx) {
    const p = document.createElement('p')
    p.textContent = ctx.album.attributes.notes
    el.append(p)
  },
})
```

## What a plugin can reach

The page's content security policy applies to plugins as well:

- Scripts, styles, fonts and `fetch` must come from this site. A plugin cannot
  load code or data from another host. Put what it needs in its folder, where
  it is served at `/plugins/<id>/…`.
- Images can come from this site, `blob:` or `data:` URLs; video and sound
  from this site or `blob:` URLs, so a plugin can play what it took out of a
  sidecar file.
- The site's own API (`/api/…`) answers as the signed-in person. A plugin sees
  exactly what that person sees, and nothing more.

The page's CSS variables can be used for a look that matches the site:
`--sp-1` … `--sp-6` for spacing, `--fs-xs` … `--fs-xl` for type sizes, and
`--accent`, `--muted`, `--line` for colours. Scope your own class names, for
example with your id as a prefix, so two plugins do not collide.

## Compatibility

`api.version` is the plugin API's version. Within a version, the API only
grows: new functions, new slots and new fields on what a plugin is handed.
Nothing a plugin can rely on is renamed or removed, so a plugin written for
version 1 keeps working on every site that offers version 1. A change that
would break one becomes version 2. A plugin whose `api` is newer than what
the site offers is listed on the admin page and not loaded.

## An example

[`examples/plugins/spread`](../examples/plugins/spread) shows a comic two
pages at a time, right to left when the album's attributes say
`{"direction": "rtl"}`. To try it, copy the folder into `PLUGINS_DIR`. Then
either set an album's display to `spread`, or give the album the attributes
`{"layout": "spread"}`.
