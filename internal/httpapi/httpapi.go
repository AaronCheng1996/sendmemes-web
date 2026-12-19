// Package httpapi serves the JSON API, the media and the web app.
package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/cache"
	"github.com/AaronCheng1996/sendmemes-web/internal/history"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
	"github.com/AaronCheng1996/sendmemes-web/internal/media"
	"github.com/AaronCheng1996/sendmemes-web/internal/plugins"
	"github.com/AaronCheng1996/sendmemes-web/internal/progress"
	"github.com/AaronCheng1996/sendmemes-web/internal/push"
	"github.com/AaronCheng1996/sendmemes-web/internal/warm"
)

// Server holds what the handlers need.
type Server struct {
	Accounts *account.Store
	Store    *library.Store
	Source   library.Source
	Media    *media.Service
	Feed     *library.Feed
	NSFWFeed *library.Feed
	History  *history.Store
	Progress *progress.Store
	Warm     *warm.Warmer  // nil when warming the cache is turned off
	Push     *push.Service // nil when notifications are turned off
	Plugins  *plugins.Registry
	App      fs.FS // the built web app

	appFiles sync.Map // name -> appFile
}

// contentPolicy allows nothing from anywhere else. Vue sets styles inline,
// pictures being shared pass through blobs, and so may the video and sound a
// plugin unpacks from a sidecar file.
const contentPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; media-src 'self' blob:; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Handler builds the router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	open := mux.HandleFunc
	user := func(pattern string, h userHandler) { mux.HandleFunc(pattern, s.signedIn(h)) }
	admin := func(pattern string, h userHandler) { mux.HandleFunc(pattern, s.admin(h)) }

	open("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	open("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "User-agent: *\nDisallow: /\n") })
	open("GET /api/session", s.session)
	open("POST /api/login", s.login)
	open("POST /api/logout", s.logout)
	open("POST /api/invite", s.invite)
	open("POST /api/join", s.join)

	user("PATCH /api/me", s.editMe)
	user("POST /api/me/password", s.changePassword)
	user("GET /api/saved", s.savedList)
	user("PUT /api/saved/{id}", s.save)
	user("DELETE /api/saved/{id}", s.unsave)
	user("GET /api/feed", s.feed)
	user("POST /api/seen", s.seen)
	user("GET /api/history", s.history)
	user("DELETE /api/history", s.forgetHistory)
	user("GET /api/albums", s.albums)
	user("GET /api/albums/random", s.randomAlbum)
	user("GET /api/albums/{id}", s.album)
	user("GET /api/albums/{id}/files/{name}", s.albumFile)
	user("GET /api/albums/{id}/files/{name}/raw", s.albumFileRaw)
	user("GET /api/albums/{id}/annotations", s.albumAnnotations)
	user("GET /api/search", s.search)
	user("GET /api/progress", s.resume)
	user("PUT /api/progress/{album}", s.setProgress)
	user("POST /api/progress/{album}", s.setProgress) // a beacon, sent as the page is hidden
	user("DELETE /api/progress/{album}", s.clearProgress)
	user("GET /media/{id}/{variant}", s.media)
	user("GET /api/push", s.pushKey)
	user("POST /api/push", s.subscribe)
	user("DELETE /api/push", s.unsubscribe)
	user("POST /api/push/test", s.testPush)
	user("GET /api/plugins", s.pluginList)
	user("GET /plugins/{id}/{file...}", s.pluginFile)

	admin("GET /api/admin/people", s.people)
	admin("POST /api/admin/invites", s.makeInvite)
	admin("DELETE /api/admin/invites/{id}", s.revokeInvite)
	admin("PATCH /api/admin/users/{id}", s.editUser)
	admin("DELETE /api/admin/users/{id}", s.deleteUser)
	admin("POST /api/admin/users/{id}/reset", s.resetPassword)
	admin("GET /api/admin/status", s.status)
	admin("POST /api/admin/sync", s.syncNow)
	admin("POST /api/admin/warm", s.warmNow)
	admin("PATCH /api/admin/plugins/{id}", s.setPluginEnabled)

	open("/api/", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound, "not found") })
	open("/", s.app)

	// Other sites must not be able to make a visitor's browser act here.
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Header().Set("Content-Security-Policy", contentPolicy)
		guarded.ServeHTTP(w, r)
	})
}

// --- who sees what ------------------------------------------------------------

// room is the half of the library a page shows: the ordinary albums, or the
// NSFW ones. The two are never mixed.
type room struct {
	snap *library.Snapshot
	feed *library.Feed
}

// room picks the room asked for, or answers that there is no such thing if it
// is not for this user.
func (s *Server) room(w http.ResponseWriter, r *http.Request, u account.User) (room, bool) {
	snap := s.Store.Snapshot()
	switch name := r.URL.Query().Get("room"); {
	case name == "":
		return room{snap.Safe(), s.Feed}, true
	case name == "nsfw" && u.SeesNSFW():
		return room{snap.NSFW(), s.NSFWFeed}, true
	}
	fail(w, http.StatusNotFound, "not found")
	return room{}, false
}

// visible lists every part of the library u may see. All lookups by id go
// through it.
func (s *Server) visible(u account.User) []*library.Snapshot {
	snap := s.Store.Snapshot()
	if u.SeesNSFW() {
		return []*library.Snapshot{snap.Safe(), snap.NSFW()}
	}
	return []*library.Snapshot{snap.Safe()}
}

func (s *Server) findAlbum(u account.User, id string) (*library.Snapshot, *library.Album) {
	for _, snap := range s.visible(u) {
		if a := snap.Album(id); a != nil {
			return snap, a
		}
	}
	return nil, nil
}

func (s *Server) findMedia(u account.User, id string) (*library.Snapshot, *library.Media) {
	for _, snap := range s.visible(u) {
		if m := snap.Media(id); m != nil {
			return snap, m
		}
	}
	return nil, nil
}

// --- JSON -------------------------------------------------------------------

type mediaJSON struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Version   string `json:"v"`
	AlbumID   string `json:"album_id"`
	AlbumName string `json:"album_name"`
}

type albumJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folder string `json:"folder"`
	Mode   string `json:"mode"`
	// Display is how to show the album, always set: "grid", "reader" or a
	// plugin renderer's id. A page without that renderer uses grid, or
	// reader when Mode is Order.
	Display    string          `json:"display"`
	Attributes json.RawMessage `json:"attributes,omitempty"`
	Count      int             `json:"count"`
	Likes      int             `json:"likes"`
	NSFW       bool            `json:"nsfw"`
	UpdatedAt  time.Time       `json:"updated_at"`
	Cover      *mediaJSON      `json:"cover"`
}

func toMedia(snap *library.Snapshot, m *library.Media) mediaJSON {
	out := mediaJSON{ID: m.ID, Kind: m.Kind, Name: m.Name, Size: m.Size, Version: m.Version, AlbumID: m.AlbumID}
	if a := snap.Album(m.AlbumID); a != nil {
		out.AlbumName = a.Name
	}
	return out
}

func toAlbum(snap *library.Snapshot, a *library.Album) albumJSON {
	out := albumJSON{
		ID: a.ID, Name: a.Name, Folder: a.Folder(), Mode: a.Mode, Display: a.ShownAs(), Attributes: a.Attributes,
		Count: len(a.Media), Likes: a.Likes, NSFW: a.NSFW, UpdatedAt: a.UpdatedAt,
	}
	if m := snap.Media(a.CoverID); m != nil {
		c := toMedia(snap, m)
		out.Cover = &c
	}
	return out
}

func toMediaList(snap *library.Snapshot, list []*library.Media) []mediaJSON {
	out := make([]mediaJSON, 0, len(list))
	for _, m := range list {
		out = append(out, toMedia(snap, m))
	}
	return out
}

func (s *Server) feed(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	p := rm.feed.Page(rm.snap, r.URL.Query().Get("cursor"), intParam(r, "limit", 12, 200), s.History.Viewer(u.ID))
	reply(w, map[string]any{"date": p.Date, "daily": p.Daily, "items": toMediaList(rm.snap, p.Items), "next": p.Next})
}

// seen records files that have been on u's screen, the most recent last.
func (s *Server) seen(w http.ResponseWriter, r *http.Request, u account.User) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !read(w, r, &in) {
		return
	}
	ids := make([]string, 0, len(in.IDs))
	for _, id := range in.IDs[:min(len(in.IDs), 200)] {
		if _, m := s.findMedia(u, id); m != nil {
			ids = append(ids, m.ID)
		}
	}
	s.History.Add(u.ID, ids)
	w.WriteHeader(http.StatusNoContent)
}

// history lists what u has looked at lately, in one room, most recent first.
func (s *Server) history(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	entries := s.History.Recent(u.ID, func(id string) bool { return rm.snap.Media(id) != nil })
	offset := min(intParam(r, "offset", 0, 1<<30), len(entries))
	limit := max(1, intParam(r, "limit", 60, 200))
	type item struct {
		mediaJSON
		SeenAt time.Time `json:"seen_at"`
	}
	items := make([]item, 0, limit)
	for _, e := range entries[offset:min(offset+limit, len(entries))] {
		items = append(items, item{toMedia(rm.snap, rm.snap.Media(e.ID)), e.At})
	}
	reply(w, map[string]any{"items": items, "total": len(entries)})
}

func (s *Server) forgetHistory(w http.ResponseWriter, _ *http.Request, u account.User) {
	s.History.Forget(u.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) albums(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	q, snap := r.URL.Query(), rm.snap
	found := snap.Find(q.Get("q"), q.Get("folder"), q.Get("sort"))
	offset := min(intParam(r, "offset", 0, 1<<30), len(found))
	limit := max(1, intParam(r, "limit", 40, 200))

	items := make([]albumJSON, 0, limit)
	for _, a := range found[offset:min(offset+limit, len(found))] {
		items = append(items, toAlbum(snap, a))
	}
	out := map[string]any{"items": items, "total": len(found)}
	if offset == 0 {
		out["folders"] = snap.Folders()
	}
	reply(w, out)
}

func (s *Server) album(w http.ResponseWriter, r *http.Request, u account.User) {
	snap, a := s.findAlbum(u, r.PathValue("id"))
	if a == nil {
		fail(w, http.StatusNotFound, "album not found")
		return
	}
	list := make([]mediaJSON, 0, len(a.Media))
	for i := range a.Media {
		list = append(list, toMedia(snap, &a.Media[i]))
	}
	var left *progressJSON
	if e, ok := s.Progress.Get(u.ID, a.ID); ok {
		if p, ok := whereLeft(a, e); ok {
			left = &p
		}
	}
	files := a.Files
	if files == nil {
		files = []library.File{}
	}
	reply(w, struct {
		albumJSON
		Media    []mediaJSON    `json:"media"`
		Files    []library.File `json:"files"`
		Progress *progressJSON  `json:"progress"`
	}{toAlbum(snap, a), list, files, left})
}

// albumFile sends the text of one of an album's sidecar files, for plugins.
// What it holds is up to the library, so it goes out as JSON or plain text
// only, never sniffed, and in a sandbox should a browser open it.
func (s *Server) albumFile(w http.ResponseWriter, r *http.Request, u account.User) {
	_, a := s.findAlbum(u, r.PathValue("id"))
	name := r.PathValue("name")
	reader, ok := s.Source.(library.FileReader)
	if a == nil || !ok {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	if f := a.File(name); f == nil || !f.HasContent {
		fail(w, http.StatusNotFound, "no such file")
		return
	}
	body, err := reader.ReadFile(r.Context(), a.ID, name)
	if errors.Is(err, library.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such file")
		return
	}
	if err != nil {
		slog.Warn("cannot read album file", "album", a.ID, "file", name, "err", err)
		fail(w, http.StatusBadGateway, "the library could not be read")
		return
	}
	h := w.Header()
	h.Set("Content-Type", sidecarType(name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Cache-Control", "private, no-cache")
	w.Write(body)
}

// albumFileRaw sends one of an album's sidecar files as stored, whatever its
// size or content, honouring Range: how a plugin reads a large or binary
// file, such as an archive a range at a time. Like albumFile it is never
// sniffed, and sandboxed should a browser open it.
//
// The whole file comes from the cache once it is there. Until then each
// request is passed to the source as it came, range included, while the
// cache fetches the file in the background.
func (s *Server) albumFileRaw(w http.ResponseWriter, r *http.Request, u account.User) {
	_, a := s.findAlbum(u, r.PathValue("id"))
	name := r.PathValue("name")
	var f *library.File
	if a != nil {
		f = a.File(name)
	}
	if f == nil {
		fail(w, http.StatusNotFound, "no such file")
		return
	}

	h := w.Header()
	h.Set("Content-Type", rawFileType(name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Cache-Control", "private, no-cache")
	etag := strconv.Quote(f.Version())
	h.Set("ETag", etag)

	if !s.Media.StreamsFiles() {
		s.keptFile(w, r, a, f)
		return
	}
	if c, ok := s.Media.CachedFile(r.Context(), a.ID, *f); ok {
		defer c.Close()
		http.ServeContent(w, r, "", time.Time{}, c)
		return
	}
	if r.Header.Get("Range") == "" && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	st, err := s.Media.DirectFile(r.Context(), a.ID, name, r.Header.Get("Range"))
	switch {
	case r.Context().Err() != nil:
		return // the browser has moved on
	case errors.Is(err, library.ErrRange):
		h.Set("Content-Range", "bytes */"+strconv.FormatInt(f.Size, 10))
		fail(w, http.StatusRequestedRangeNotSatisfiable, "range not satisfiable")
		return
	case errors.Is(err, library.ErrNotFound):
		fail(w, http.StatusNotFound, "no such file")
		return
	case err != nil:
		slog.Warn("cannot stream album file", "album", a.ID, "file", name, "err", err)
		fail(w, http.StatusBadGateway, "the library could not be read")
		return
	}
	defer st.Body.Close()
	if st.Size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(st.Size, 10))
	}
	if st.ContentRange != "" {
		h.Set("Content-Range", st.ContentRange)
		h.Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(st.Status)
	if r.Method != http.MethodHead {
		io.Copy(w, st.Body)
	}
}

// keptFile answers albumFileRaw from the file's kept text, for a source that
// cannot stream files: all a folder source has is its album.json.
func (s *Server) keptFile(w http.ResponseWriter, r *http.Request, a *library.Album, f *library.File) {
	reader, ok := s.Source.(library.FileReader)
	if !ok || !f.HasContent {
		fail(w, http.StatusNotFound, "no such file")
		return
	}
	body, err := reader.ReadFile(r.Context(), a.ID, f.Name)
	if err != nil {
		fail(w, http.StatusNotFound, "no such file")
		return
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// rawFileType is what a sidecar file's bytes are served as: a picture or a
// video by its extension, JSON or text for those, and otherwise opaque bytes.
func rawFileType(name string) string {
	if t := media.ContentType(name); t != "application/octet-stream" {
		return t
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".json":
		return "application/json; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

// etagMatches reports whether an If-None-Match header names etag.
func etagMatches(header, etag string) bool {
	for _, tag := range strings.Split(header, ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if tag == "*" || tag == etag {
			return true
		}
	}
	return false
}

// albumAnnotations lists what annotation workers found on an album's files,
// of ?kind= or every kind, for plugins.
func (s *Server) albumAnnotations(w http.ResponseWriter, r *http.Request, u account.User) {
	_, a := s.findAlbum(u, r.PathValue("id"))
	if a == nil {
		fail(w, http.StatusNotFound, "album not found")
		return
	}
	items := []library.Annotation{}
	if src, ok := s.Source.(library.Annotator); ok {
		got, err := src.Annotations(r.Context(), a.ID, r.URL.Query().Get("kind"))
		if err != nil {
			slog.Warn("cannot read annotations", "album", a.ID, "err", err)
			fail(w, http.StatusBadGateway, "the library could not be read")
			return
		}
		items = got
	}
	reply(w, map[string]any{"items": items})
}

// sidecarType is what a sidecar file is sent as.
func sidecarType(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		return "application/json; charset=utf-8"
	}
	return "text/plain; charset=utf-8"
}

// --- where each album was left ------------------------------------------------

type progressJSON struct {
	Media string    `json:"media"`
	Index int       `json:"index"` // from 0
	Count int       `json:"count"`
	At    time.Time `json:"at"`
}

// whereLeft is e as the album is now, since files may have come or gone
// since it was recorded. It is not there if the file it names is gone.
func whereLeft(a *library.Album, e progress.Entry) (progressJSON, bool) {
	i := indexOf(a, e.Media)
	if i < 0 {
		return progressJSON{}, false
	}
	return progressJSON{Media: e.Media, Index: i, Count: len(a.Media), At: e.At}, true
}

func indexOf(a *library.Album, media string) int {
	return slices.IndexFunc(a.Media, func(m library.Media) bool { return m.ID == media })
}

// setProgress records the file u is on in an album. As the page is hidden,
// the app sends it with a beacon, which is a POST with a plain text body.
func (s *Server) setProgress(w http.ResponseWriter, r *http.Request, u account.User) {
	_, a := s.findAlbum(u, r.PathValue("album"))
	if a == nil {
		fail(w, http.StatusNotFound, "album not found")
		return
	}
	var in struct {
		Media string `json:"media"`
	}
	if !read(w, r, &in) {
		return
	}
	i := indexOf(a, in.Media)
	if i < 0 {
		fail(w, http.StatusBadRequest, "not in this album")
		return
	}
	s.Progress.Set(u.ID, progress.Entry{Album: a.ID, Media: in.Media, Index: i, Count: len(a.Media)})
	w.WriteHeader(http.StatusNoContent)
}

// clearProgress forgets where u left an album: starting over.
func (s *Server) clearProgress(w http.ResponseWriter, r *http.Request, u account.User) {
	s.Progress.Clear(u.ID, r.PathValue("album"))
	w.WriteHeader(http.StatusNoContent)
}

// resume lists the albums u has started and not finished, in one room, the
// most recently looked at first.
func (s *Server) resume(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	limit := max(1, intParam(r, "limit", 20, progress.Limit))
	type item struct {
		albumJSON
		Progress progressJSON `json:"progress"`
	}
	items := make([]item, 0, limit)
	for _, e := range s.Progress.Recent(u.ID) {
		a := rm.snap.Album(e.Album)
		if a == nil {
			continue // in the other room, or gone
		}
		p, ok := whereLeft(a, e)
		if !ok || p.Index >= p.Count-1 {
			continue // the file is gone, or the album was seen to the end
		}
		if items = append(items, item{toAlbum(rm.snap, a), p}); len(items) == limit {
			break
		}
	}
	reply(w, map[string]any{"items": items})
}

func (s *Server) randomAlbum(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	albums := rm.snap.Albums
	if len(albums) == 0 {
		fail(w, http.StatusNotFound, "the library is empty")
		return
	}
	reply(w, map[string]string{"id": albums[rand.IntN(len(albums))].ID})
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request, _ account.User) {
	snap := s.Store.Snapshot()
	reply(w, map[string]any{
		"source": s.Source.Name(), "albums": len(snap.Albums), "nsfw_albums": len(snap.NSFW().Albums), "media": snap.MediaCount(),
		"synced_at": snap.SyncedAt, "sync_error": s.Store.LastError(), "cache": s.Media.Stats(), "warm": s.warmStatus(),
		"push": s.pushStatus(), "plugins": s.pluginStatus(),
	})
}

func (s *Server) warmStatus() warm.Status {
	if s.Warm == nil {
		return warm.Status{}
	}
	return s.Warm.Status()
}

// warmNow starts fetching the day's picks and the covers ahead of need. It
// answers at once; the status shows how it goes.
func (s *Server) warmNow(w http.ResponseWriter, _ *http.Request, _ account.User) {
	if s.Warm == nil {
		fail(w, http.StatusConflict, "warming the cache is turned off")
		return
	}
	s.Warm.Kick("manual")
	w.WriteHeader(http.StatusAccepted)
}

// --- media --------------------------------------------------------------------

func (s *Server) media(w http.ResponseWriter, r *http.Request, u account.User) {
	_, m := s.findMedia(u, r.PathValue("id"))
	if m == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	variant := r.PathValue("variant")
	h, err := s.Media.Open(r.Context(), *m, variant)
	if err != nil {
		s.mediaError(w, r, m, err)
		return
	}
	defer h.Close()

	head := w.Header()
	if r.URL.Query().Get("v") == m.Version {
		// The URL names this exact content, so it can be kept for good.
		head.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		head.Set("Cache-Control", "private, no-cache")
	}
	head.Set("ETag", strconv.Quote(m.Version+"-"+variant))
	if variant == media.Orig {
		head.Set("Content-Type", media.ContentType(m.Name))
	} // other renditions may be re-encoded, so ServeContent sniffs them
	http.ServeContent(w, r, "", time.Time{}, h)
}

func (s *Server) mediaError(w http.ResponseWriter, r *http.Request, m *library.Media, err error) {
	switch {
	case r.Context().Err() != nil: // the browser has moved on
	case errors.Is(err, cache.ErrTooLarge):
		s.direct(w, r, m)
	case errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrNoThumb):
		w.Header().Set("Cache-Control", "private, max-age=60")
		http.NotFound(w, r)
	default:
		slog.Warn("cannot serve media", "id", m.ID, "name", m.Name, "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "upstream error", http.StatusBadGateway)
	}
}

func (s *Server) direct(w http.ResponseWriter, r *http.Request, m *library.Media) {
	st, err := s.Media.Direct(r.Context(), *m, r.Header.Get("Range"))
	if err != nil {
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	defer st.Body.Close()
	head := w.Header()
	head.Set("Content-Type", media.ContentType(m.Name))
	head.Set("Cache-Control", "private, no-store")
	if st.Size >= 0 {
		head.Set("Content-Length", strconv.FormatInt(st.Size, 10))
	}
	if st.ContentRange != "" {
		head.Set("Content-Range", st.ContentRange)
		head.Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(st.Status)
	if r.Method != http.MethodHead {
		io.Copy(w, st.Body)
	}
}

// --- web app --------------------------------------------------------------------

// app serves the built web app. Any path that is not a file gets index.html,
// which routes it in the browser.
func (s *Server) app(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	info, err := fs.Stat(s.App, name)
	isFile := err == nil && !info.IsDir()
	if !isFile && strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r) // an asset of an older build; not a page
		return
	}
	if !isFile {
		name = "index.html"
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	body, tag, err := s.appFile(name)
	if err != nil {
		http.Error(w, "The web app has not been built yet. Run: cd web && npm install && npm run build", http.StatusServiceUnavailable)
		return
	}
	if strings.HasSuffix(name, ".webmanifest") {
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	// The ETag lets a phone revalidate index.html and sw.js, which are never
	// cached for good, with a 304 instead of fetching them again.
	w.Header().Set("ETag", tag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
}

// appFile reads a file of the built app, with an ETag made from its content.
// The app is embedded and never changes while the server runs, so both are
// worked out once.
func (s *Server) appFile(name string) ([]byte, string, error) {
	if f, ok := s.appFiles.Load(name); ok {
		f := f.(appFile)
		return f.body, f.tag, nil
	}
	body, err := fs.ReadFile(s.App, name)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	f := appFile{body, `"` + hex.EncodeToString(sum[:8]) + `"`}
	s.appFiles.Store(name, f)
	return f.body, f.tag, nil
}

type appFile struct {
	body []byte
	tag  string
}

// --- helpers --------------------------------------------------------------------

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("reply failed", "err", err)
	}
}

func fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func intParam(r *http.Request, key string, def, limit int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil || n < 0 {
		return def
	}
	return min(n, limit)
}
