// Command server runs sendmemes-web: the media cache, the API and the app.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/cache"
	"github.com/AaronCheng1996/sendmemes-web/internal/config"
	"github.com/AaronCheng1996/sendmemes-web/internal/history"
	"github.com/AaronCheng1996/sendmemes-web/internal/httpapi"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
	"github.com/AaronCheng1996/sendmemes-web/internal/media"
	"github.com/AaronCheng1996/sendmemes-web/internal/plugins"
	"github.com/AaronCheng1996/sendmemes-web/internal/progress"
	"github.com/AaronCheng1996/sendmemes-web/internal/push"
	"github.com/AaronCheng1996/sendmemes-web/internal/source/bot"
	"github.com/AaronCheng1996/sendmemes-web/internal/source/local"
	"github.com/AaronCheng1996/sendmemes-web/internal/warm"
	"github.com/AaronCheng1996/sendmemes-web/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var src library.Source
	if cfg.Source == "bot" {
		b := bot.New(cfg.BotURL, cfg.BotKey)
		b.SetEventPoll(cfg.EventPoll)
		src = b
	} else {
		src = local.New(cfg.LocalRoot, cfg.DemoLatency)
	}

	thumbs, err := cache.Open("thumbs", cfg.CacheDir("thumbs"), cfg.ThumbCap)
	if err != nil {
		return err
	}
	files, err := cache.Open("media", cfg.CacheDir("media"), cfg.MediaCap)
	if err != nil {
		return err
	}
	accounts, err := account.Open(filepath.Join(cfg.DataDir, "accounts.json"))
	if err != nil {
		return err
	}
	store := library.NewStore(src, filepath.Join(cfg.DataDir, "library.json"), cfg.NSFWFolders)
	seen := history.Open(filepath.Join(cfg.DataDir, "history.json"), cfg.Location)
	historySaved := make(chan struct{})
	go func() {
		seen.Run(ctx)
		close(historySaved)
	}()
	left := progress.Open(filepath.Join(cfg.DataDir, "progress.json"))
	progressSaved := make(chan struct{})
	go func() {
		left.Run(ctx)
		close(progressSaved)
	}()
	mediaService := media.New(src, thumbs, files)
	feed, nsfwFeed := library.NewFeed(cfg.DailyCount, cfg.Location), library.NewFeed(cfg.DailyCount, cfg.Location)

	var warmer *warm.Warmer
	if cfg.Warm {
		warmer = warm.New(mediaService, func() []warm.Room { return warmRooms(store, accounts, seen, feed, nsfwFeed) }, cfg.Location)
		store.AfterSync(warmer.AfterSync())
		go warmer.Run(ctx)
	}
	var notify *push.Service
	if cfg.Push {
		notify = push.Open(filepath.Join(cfg.DataDir, "push.json"), accounts, cfg.PushContact)
		store.AfterSync(notify.AfterSync)
		go notify.Run(ctx)
	}
	go store.Run(ctx, cfg.SyncInterval)

	app, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	api := &httpapi.Server{
		Accounts: accounts, Store: store, Source: src, Media: mediaService,
		Feed: feed, NSFWFeed: nsfwFeed, History: seen, Progress: left, Warm: warmer, Push: notify, App: app,
		Plugins: plugins.New(cfg.PluginsDir, filepath.Join(cfg.DataDir, "plugins.json")),
	}
	// No write timeout: a paused video may legitimately take hours to send.
	srv := &http.Server{Handler: api.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", ln.Addr().String(), "source", src.Name())
	if cfg.AdminLink || !accounts.HasAdmin() {
		_, token, err := accounts.Invite(account.Invite{Admin: true, NSFW: true})
		if err != nil {
			return err
		}
		slog.Info("open this path on the site to create the admin account; it works once", "path", "/join#"+token)
	}

	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			srv.Close()
		}
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-historySaved
	<-progressSaved
	return nil
}

// activeFor is how recently someone must have used the site for their own
// picks to be fetched ahead.
const activeFor = 14 * 24 * time.Hour

// warmRooms is what warming the cache covers: each half of the library with
// the picks of the people who use it. Anyone without a history gets the
// shared picks, so those are warmed too; the NSFW half only if someone sees it.
func warmRooms(store *library.Store, accounts *account.Store, seen *history.Store, feed, nsfwFeed *library.Feed) []warm.Room {
	snap := store.Snapshot()
	users, _ := accounts.List()
	safe := []*library.Viewer{nil}
	var nsfw []*library.Viewer
	for _, u := range users {
		if u.Disabled || time.Since(u.SeenAt) > activeFor {
			continue
		}
		v := seen.Viewer(u.ID)
		safe = append(safe, v)
		if u.SeesNSFW() {
			nsfw = append(nsfw, v)
		}
	}
	rooms := []warm.Room{{Snap: snap.Safe(), Feed: feed, Viewers: safe}}
	if len(nsfw) > 0 {
		rooms = append(rooms, warm.Room{Snap: snap.NSFW(), Feed: nsfwFeed, Viewers: nsfw})
	}
	return rooms
}
