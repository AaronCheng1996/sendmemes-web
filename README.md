# sendmemes-web

A phone-first site for browsing the meme collection that
[`sendmemes-discord-bot`](https://github.com/AaronCheng1996/sendmemes-discord-bot)
posts from. Pulled into the bot repo as a git submodule under `web/`. The
dashboard, [`sendmemes-ui`](https://github.com/AaronCheng1996/sendmemes-ui),
manages the collection; this is for looking at it.

- **Feed** – today's picks, one per screen; swipe for the next. What you
  have not seen yet comes first
- **Albums** – search, sort, folders, a grid or a continuous reader. With the
  bot as the source, the search also finds pictures by the text in them, and
  each album's display (set on the bot's dashboard) picks grid or reader; an
  album left on auto reads as a comic when its send mode is Order
- **Carrying on** – each account's albums remember where it left them, and
  Albums starts with those it has not finished. Any album plays as a
  slideshow, full screen where the browser allows
- **Accounts** – friends join through an invitation link; each has their own
  hearts
- **NSFW apart** – those albums exist only for accounts you allow, and even then
  in a section of their own
- **Cache** – files are fetched from pCloud once, then served from local disk
  under a fixed size limit, and kept by the browser. The day's picks and the
  album covers are fetched ahead, so opening the site does not wait on pCloud
- **Notifications** – a device can ask, in Settings, to be told when a sync
  brings new albums or files: one notification per sync, NSFW only counted and
  only for those who see it. Needs HTTPS; on an iPhone, the site added to the
  Home Screen

The plan is in [docs/PLAN.md](docs/PLAN.md) (Chinese).

## Try it

Needs Go 1.26, Node 22, and Python with Pillow for the sample pictures.

```sh
python scripts/make_demo_media.py          # sample memes, in demo-media/
cd web && npm install && npm run build && cd ..
go run ./cmd/server                        # http://127.0.0.1:8095
```

The log shows a `/join#...` path: open it on the site to create the admin
account. Settings are in [.env.example](.env.example); a phone on the same
network can connect with `ADDR=:8095`.

To work on the app with hot reload, leave the server running and use
`npm run dev` in `web/` (http://localhost:5174).

```sh
go test ./...
```

## Running it for real

Use the bot's compose files, which run this next to the bot. It needs two
things:

1. `VIEWER_API_KEY` in the bot's `.env`: any long random string. The bot hands
   out its library only to whoever has it, and this site gets the same value.
2. **HTTPS.** Put a reverse proxy in front before inviting anyone. Passwords
   would otherwise travel in the clear, and installing to the home screen,
   sharing pictures and keeping them on the phone all need it. Have the proxy
   send `X-Forwarded-Proto` and not buffer responses:

   ```nginx
   location / {
       proxy_pass http://127.0.0.1:8092;
       proxy_set_header Host $host;
       proxy_set_header X-Forwarded-Proto $scheme;
       proxy_buffering off;
       proxy_read_timeout 600s;
   }
   ```

Then open the `/join#...` path from `docker compose logs web` to create the
admin account, and invite friends from Settings.

Only this site needs to be reachable from outside; the bot and the dashboard do
not.

## Accounts and NSFW

- There is no signing up: an admin makes a link, good for one account and seven
  days. Forgotten passwords are reset the same way.
- An album is NSFW if it is marked so in the dashboard (Albums → Config), or is
  in one of `NSFW_FOLDERS`. If the bot cannot say, it counts as NSFW.
- Seeing them takes permission from an admin **and** the account's own switch.
  For anyone else they do not exist: not in lists, counts, search, the feed or
  by address.
- A change made in the dashboard arrives within `EVENT_POLL_INTERVAL` (30 s):
  the site reads the bot's event feed and syncs as soon as something it shows
  has changed. Against a bot too old to have that feed it waits for the next
  sync, within `SYNC_INTERVAL`, and Sync on the admin page always works.

## Plugins

A plugin can show some albums in a way of its own, such as a format only you
use, without that code living here. Plugins are folders of JavaScript in
`PLUGINS_DIR` (by default `plugins` in `DATA_DIR`). An album uses one when it
names the plugin's renderer as its display in the bot's dashboard, or when the
renderer claims the album by its attributes. See [docs/plugins.md](docs/plugins.md)
and the example in `examples/plugins/spread`.

## How it fits together

```
phone ── sendmemes-web ─────────── sendmemes-discord-bot ── pCloud
         │  Vue app (web/)          GET /v1/viewer/*
         │  Go server (cmd/, internal/)
         └─ DATA_DIR: accounts.json, history.json, progress.json, push.json, cache (size-limited)
```

| Path | |
|---|---|
| `internal/account` | Accounts, invitations, sessions, hearts |
| `internal/cache` | Size-limited disk cache |
| `internal/history` | What each account has looked at lately |
| `internal/progress` | Where each account left each album |
| `internal/library` | The album list, held in memory; search; the daily feed; the NSFW split |
| `internal/warm` | Fetching what people are about to look at into the cache |
| `internal/push` | Web Push: the devices that opted in, and what each is told after a sync |
| `internal/source` | Where the library comes from: `local` folder or `bot` |
| `internal/media` | Thumbnails and screen-sized previews |
| `internal/httpapi` | The API, who may see what, and static files |
| `internal/plugins` | Finding and checking the installed plugins |
| `web/src` | The app |
