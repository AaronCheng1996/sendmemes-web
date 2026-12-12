package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

const cookieName = "sendmemes"

// userHandler is a handler for someone who is signed in.
type userHandler func(w http.ResponseWriter, r *http.Request, u account.User)

// signedIn rejects requests without a session. The session is a cookie rather
// than a header because <img> and <video> send cookies on their own.
func (s *Server) signedIn(next userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.user(w, r)
		if !ok {
			fail(w, http.StatusUnauthorized, "sign in first")
			return
		}
		next(w, r, u)
	}
}

// admin rejects requests from anyone who does not manage the site.
func (s *Server) admin(next userHandler) http.HandlerFunc {
	return s.signedIn(func(w http.ResponseWriter, r *http.Request, u account.User) {
		if !u.Admin {
			fail(w, http.StatusForbidden, "admins only")
			return
		}
		next(w, r, u)
	})
}

func (s *Server) user(w http.ResponseWriter, r *http.Request) (account.User, bool) {
	token := sessionToken(r)
	if token == "" {
		return account.User{}, false
	}
	u, renewed, ok := s.Accounts.Session(token)
	if renewed {
		setSession(w, r, token)
	}
	return u, ok
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

// setSession stores the session on the device; an empty token removes it.
func setSession(w http.ResponseWriter, r *http.Request, token string) {
	maxAge := int(account.SessionFor.Seconds())
	if token == "" {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

// forgetPictures has the browser drop what it has cached, which is right when
// whoever is using the device may no longer see all of it.
func forgetPictures(w http.ResponseWriter) { w.Header().Set("Clear-Site-Data", `"cache"`) }

// accountError reports what went wrong with an account.
func accountError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, account.ErrWrongLogin), errors.Is(err, account.ErrBadName), errors.Is(err, account.ErrBadPassword):
		status = http.StatusBadRequest
	case errors.Is(err, account.ErrTooMany):
		status = http.StatusTooManyRequests
	case errors.Is(err, account.ErrNameTaken):
		status = http.StatusConflict
	case errors.Is(err, account.ErrBadInvite), errors.Is(err, account.ErrNotFound):
		status = http.StatusNotFound
	default:
		slog.Error("accounts", "err", err)
		fail(w, status, "could not save")
		return
	}
	fail(w, status, err.Error())
}

func done(w http.ResponseWriter, err error) {
	if err != nil {
		accountError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// read decodes a JSON request, answering for itself when it cannot.
func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(into); err != nil {
		fail(w, http.StatusBadRequest, "invalid request")
		return false
	}
	return true
}

// --- signing in -----------------------------------------------------------------

type meJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	// NSFW is whether the switch for seeing NSFW albums is there at all, and
	// ShowNSFW whether it is on.
	NSFW     bool     `json:"nsfw"`
	ShowNSFW bool     `json:"show_nsfw"`
	Saved    []string `json:"saved"`
}

// session says who is signed in, if anyone.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	u, ok := s.user(w, r)
	if !ok {
		reply(w, map[string]any{"user": nil})
		return
	}
	me := meJSON{ID: u.ID, Name: u.Name, Admin: u.Admin, NSFW: u.NSFW, ShowNSFW: u.SeesNSFW(), Saved: []string{}}
	for _, m := range s.saved(u) {
		me.Saved = append(me.Saved, m.ID)
	}
	_, textSearch := s.Source.(library.Searcher)
	reply(w, map[string]any{"user": me, "text_search": textSearch})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Password string }
	if !read(w, r, &in) {
		return
	}
	token, err := s.Accounts.Login(in.Name, in.Password)
	if err == nil {
		setSession(w, r, token)
	}
	done(w, err)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if s.Push != nil {
		s.Push.ForgetSession(account.SessionKey(sessionToken(r))) // this device is someone else's now
	}
	err := s.Accounts.Logout(sessionToken(r))
	setSession(w, r, "")
	forgetPictures(w)
	done(w, err)
}

// invite describes an invitation to whoever has opened its link.
func (s *Server) invite(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token string }
	if !read(w, r, &in) {
		return
	}
	name, err := s.Accounts.CheckInvite(in.Token)
	if err != nil {
		accountError(w, err)
		return
	}
	reply(w, map[string]string{"name": name})
}

func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token, Name, Password string }
	if !read(w, r, &in) {
		return
	}
	token, err := s.Accounts.Join(in.Token, in.Name, in.Password)
	if err == nil {
		setSession(w, r, token)
	}
	done(w, err)
}

// --- one's own account ------------------------------------------------------------

func (s *Server) editMe(w http.ResponseWriter, r *http.Request, u account.User) {
	var in struct {
		ShowNSFW *bool `json:"show_nsfw"`
	}
	if !read(w, r, &in) {
		return
	}
	_, err := s.Accounts.Edit(u.ID, func(u *account.User) {
		if in.ShowNSFW != nil {
			u.ShowNSFW = *in.ShowNSFW && u.NSFW
		}
	})
	if in.ShowNSFW != nil && !*in.ShowNSFW {
		forgetPictures(w)
	}
	done(w, err)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u account.User) {
	var in struct{ Old, New string }
	if !read(w, r, &in) {
		return
	}
	done(w, s.Accounts.ChangePassword(u.ID, sessionToken(r), in.Old, in.New))
}

// --- hearts -------------------------------------------------------------------

// saved lists the files u has hearted and may see, newest first.
func (s *Server) saved(u account.User) []*library.Media {
	var out []*library.Media
	for _, id := range u.Saved {
		if _, m := s.findMedia(u, id); m != nil {
			out = append(out, m)
		}
	}
	return out
}

func (s *Server) savedList(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	var list []*library.Media
	for _, id := range u.Saved {
		if m := rm.snap.Media(id); m != nil {
			list = append(list, m)
		}
	}
	reply(w, map[string]any{"items": toMediaList(rm.snap, list)})
}

// save hearts a file. The first heart from an album also counts as a like for
// it, the same rating a reaction on Discord raises.
func (s *Server) save(w http.ResponseWriter, r *http.Request, u account.User) {
	_, m := s.findMedia(u, r.PathValue("id"))
	if m == nil {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	album := m.AlbumID
	firstLike, err := s.Accounts.Save(u.ID, m.ID, album)
	if liker, ok := s.Source.(library.Liker); ok && err == nil && firstLike {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := liker.Like(ctx, album); err != nil {
				slog.Warn("like not passed on", "album", album, "err", err)
				s.Accounts.Unlike(u.ID, album)
			}
		}()
	}
	done(w, err)
}

func (s *Server) unsave(w http.ResponseWriter, r *http.Request, u account.User) {
	done(w, s.Accounts.Unsave(u.ID, r.PathValue("id")))
}

// --- managing -----------------------------------------------------------------

type userJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Admin     bool      `json:"admin"`
	NSFW      bool      `json:"nsfw"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
	SeenAt    time.Time `json:"seen_at"`
}

type inviteJSON struct {
	ID        string    `json:"id"`
	Note      string    `json:"note"`
	Admin     bool      `json:"admin"`
	NSFW      bool      `json:"nsfw"`
	ExpiresAt time.Time `json:"expires_at"`
	Token     string    `json:"token,omitempty"` // only when it has just been made
}

func (s *Server) people(w http.ResponseWriter, _ *http.Request, _ account.User) {
	all, pending := s.Accounts.List()
	users, invites := make([]userJSON, 0, len(all)), make([]inviteJSON, 0, len(pending))
	for _, u := range all {
		users = append(users, userJSON{u.ID, u.Name, u.Admin, u.NSFW, u.Disabled, u.CreatedAt, u.SeenAt})
	}
	for _, in := range slices.Backward(pending) {
		invites = append(invites, inviteJSON{in.ID, in.Note, in.Admin, in.NSFW, in.ExpiresAt, ""})
	}
	reply(w, map[string]any{"users": users, "invites": invites})
}

func (s *Server) makeInvite(w http.ResponseWriter, r *http.Request, _ account.User) {
	var in struct {
		Note        string
		Admin, NSFW bool
	}
	if !read(w, r, &in) {
		return
	}
	note := []rune(in.Note)
	s.newInvite(w, account.Invite{Note: string(note[:min(len(note), 60)]), Admin: in.Admin, NSFW: in.NSFW})
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request, _ account.User) {
	s.newInvite(w, account.Invite{UserID: r.PathValue("id")})
}

func (s *Server) newInvite(w http.ResponseWriter, in account.Invite) {
	in, token, err := s.Accounts.Invite(in)
	if err != nil {
		accountError(w, err)
		return
	}
	reply(w, inviteJSON{in.ID, in.Note, in.Admin, in.NSFW, in.ExpiresAt, token})
}

func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request, _ account.User) {
	done(w, s.Accounts.Revoke(r.PathValue("id")))
}

func (s *Server) editUser(w http.ResponseWriter, r *http.Request, me account.User) {
	id := r.PathValue("id")
	var in struct{ Admin, NSFW, Disabled *bool }
	if !read(w, r, &in) {
		return
	}
	if id == me.ID && (in.Admin != nil || in.Disabled != nil) {
		// Which also means there is always an admin left.
		fail(w, http.StatusBadRequest, "not your own account")
		return
	}
	_, err := s.Accounts.Edit(id, func(u *account.User) {
		set := func(field, to *bool) {
			if to != nil {
				*field = *to
			}
		}
		set(&u.Admin, in.Admin)
		set(&u.NSFW, in.NSFW)
		set(&u.Disabled, in.Disabled)
		// Being allowed again later should not bring it straight back.
		u.ShowNSFW = u.ShowNSFW && u.NSFW
	})
	done(w, err)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, me account.User) {
	if r.PathValue("id") == me.ID {
		fail(w, http.StatusBadRequest, "not your own account")
		return
	}
	err := s.Accounts.Delete(r.PathValue("id"))
	if err == nil {
		s.History.Forget(r.PathValue("id"))
		s.Progress.Forget(r.PathValue("id"))
		if s.Push != nil {
			s.Push.ForgetUser(r.PathValue("id"))
		}
	}
	done(w, err)
}

// syncNow looks for changes without waiting for the next time it is due, such
// as an album that has just been marked NSFW.
func (s *Server) syncNow(w http.ResponseWriter, r *http.Request, _ account.User) {
	// Not the request's context: closing the page should not stop it halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
	defer cancel()
	if err := s.Store.Sync(ctx); err != nil {
		slog.Warn("sync failed", "err", err)
		fail(w, http.StatusBadGateway, "sync failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
