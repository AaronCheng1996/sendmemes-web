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
	"github.com/AaronCheng1996/sendmemes-web/internal/source/bot"
	"github.com/AaronCheng1996/sendmemes-web/internal/source/local"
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
		src = bot.New(cfg.BotURL, cfg.BotKey)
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
	go store.Run(ctx, cfg.SyncInterval)
	seen := history.Open(filepath.Join(cfg.DataDir, "history.json"), cfg.Location)
	historySaved := make(chan struct{})
	go func() {
		seen.Run(ctx)
		close(historySaved)
	}()

	app, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	api := &httpapi.Server{
		Accounts: accounts, Store: store, Source: src, Media: media.New(src, thumbs, files),
		Feed: library.NewFeed(cfg.DailyCount, cfg.Location), NSFWFeed: library.NewFeed(cfg.DailyCount, cfg.Location),
		History: seen, App: app,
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
	return nil
}
