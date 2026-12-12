package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/push"
)

// pushKey is the key a device subscribes with; "" means notifications are
// turned off on this server.
func (s *Server) pushKey(w http.ResponseWriter, _ *http.Request, _ account.User) {
	key := ""
	if s.Push != nil {
		key = s.Push.PublicKey()
	}
	reply(w, map[string]string{"key": key})
}

func (s *Server) pushStatus() push.Status {
	if s.Push == nil {
		return push.Status{}
	}
	return s.Push.Status()
}

// subscribe adds this device, or updates what it asked for. The device belongs
// to the session it subscribed with.
func (s *Server) subscribe(w http.ResponseWriter, r *http.Request, u account.User) {
	if s.Push == nil {
		fail(w, http.StatusConflict, push.ErrOff.Error())
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		NSFW *bool  `json:"nsfw"`
		Lang string `json:"lang"`
		// Replaces is the subscription the browser has just swapped for this
		// one; the service worker cannot know what the device asked for.
		Replaces string `json:"replaces"`
	}
	if !read(w, r, &in) {
		return
	}
	sub := push.Subscription{
		Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth, Lang: in.Lang,
		UserID: u.ID, Session: account.SessionKey(sessionToken(r)), Site: siteAddress(r),
	}
	if in.NSFW != nil {
		sub.NSFW = *in.NSFW
	}
	if old, ok := s.Push.Settings(u.ID, in.Replaces); ok && in.Replaces != in.Endpoint {
		if in.NSFW == nil {
			sub.NSFW = old.NSFW
		}
		if in.Lang == "" {
			sub.Lang = old.Lang
		}
		s.Push.Unsubscribe(u.ID, in.Replaces)
	}
	pushDone(w, s.Push.Subscribe(sub))
}

func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request, u account.User) {
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if !read(w, r, &in) {
		return
	}
	if s.Push == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	pushDone(w, s.Push.Unsubscribe(u.ID, in.Endpoint))
}

// testPush sends this device the test notification and says whether the push
// service took it.
func (s *Server) testPush(w http.ResponseWriter, r *http.Request, u account.User) {
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if !read(w, r, &in) {
		return
	}
	if s.Push == nil {
		fail(w, http.StatusConflict, push.ErrOff.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	pushDone(w, s.Push.Test(ctx, u.ID, in.Endpoint))
}

func pushDone(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, push.ErrEndpoint), errors.Is(err, push.ErrKeys):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, push.ErrOff):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, push.ErrNoDevice):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, push.ErrRefused):
		slog.Warn("test notification", "err", err)
		fail(w, http.StatusBadGateway, push.ErrRefused.Error())
	default:
		slog.Error("notifications", "err", err)
		fail(w, http.StatusInternalServerError, "could not save")
	}
}

// siteAddress is the site's address as the browser sees it.
func siteAddress(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
