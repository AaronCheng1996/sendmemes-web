package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/cache"
	"github.com/AaronCheng1996/sendmemes-web/internal/history"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
	"github.com/AaronCheng1996/sendmemes-web/internal/media"
	"github.com/AaronCheng1996/sendmemes-web/internal/progress"
	"github.com/AaronCheng1996/sendmemes-web/internal/push"
	"github.com/AaronCheng1996/sendmemes-web/internal/source/local"
)

func picture(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x * y), 255})
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: 100})
	return b.Bytes()
}

var largePicture = sync.OnceValue(func() []byte { return picture(3000, 2000) })

// testSite is a server with a few accounts.
type testSite struct {
	http.Handler
	accounts *account.Store
	store    *library.Store
	source   *likeSource
	progress *progress.Store
	sessions map[string]string
	server   *Server
}

// tempDir is t.TempDir for files that are replaced often: on Windows a virus
// scanner may still be reading one of them when the test ends, which is no
// reason to fail it.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sendmemes")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// as is the site seen by one of the accounts.
func (s *testSite) as(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: s.sessions[name]})
		s.ServeHTTP(w, r)
	})
}

func (s *testSite) user(name string) account.User {
	u, _, _ := s.accounts.Session(s.sessions[name])
	return u
}

// likeSource is a folder that also takes likes, as the bot does.
type likeSource struct {
	*local.Source
	likes chan string
}

func (s *likeSource) Like(_ context.Context, albumID string) error {
	s.likes <- albumID
	return nil
}

// site runs a server over a small library: an ordinary picture, a large one,
// a long strip, a broken one, a video too big for the cache, and an NSFW
// album of two. Its accounts are an admin, a friend, one who may see NSFW but does
// not want to ("shy"), and one who does ("bold").
func site(t *testing.T) *testSite {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string][]byte{
		"Crawler/Cats/small.jpg": picture(200, 100), "Crawler/Cats/large.jpg": largePicture(), "Crawler/Cats/strip.jpg": picture(400, 4000),
		"Crawler/Cats/broken.jpg": []byte("not a picture"), "Crawler/Cats/clip.mp4": bytes.Repeat([]byte("0123456789"), 1000),
		"Crawler/Cats/huge.mp4": make([]byte, 11<<20), "Hush/Night/secret.jpg": picture(50, 50), "Hush/Night/secret2.jpg": picture(50, 50),
		"Crawler/Cats/album.json": []byte(`{"display":"spread","attributes":{"spread":{"rtl":true}}}`),
		"Hush/Night/album.json":   []byte(`{}`),
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := &likeSource{local.New(root, 0), make(chan string, 10)}
	thumbs, err := cache.Open("thumbs", t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	files, err := cache.Open("media", t.TempDir(), 20<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := library.NewStore(src, filepath.Join(t.TempDir(), "library.json"), []string{"hush"})
	if err := store.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	accounts, err := account.Open(filepath.Join(tempDir(t), "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Accounts: accounts, Store: store, Source: src, Media: media.New(src, thumbs, files),
		Feed: library.NewFeed(3, time.UTC), NSFWFeed: library.NewFeed(3, time.UTC), History: history.Open(filepath.Join(tempDir(t), "history.json"), time.UTC),
		Progress: progress.Open(filepath.Join(tempDir(t), "progress.json")), Push: push.Open(filepath.Join(tempDir(t), "push.json"), accounts, ""),
		App: fstest.MapFS{"index.html": {Data: []byte("<app>")}, "assets/a.js": {Data: []byte("js")}},
	}
	out := &testSite{s.Handler(), accounts, store, src, s.Progress, map[string]string{}, s}
	for name, in := range map[string]account.Invite{"admin": {Admin: true}, "friend": {}, "shy": {NSFW: true}, "bold": {NSFW: true}} {
		_, invite, _ := accounts.Invite(in)
		if out.sessions[name], err = accounts.Join(invite, name, "password"); err != nil {
			t.Fatal(err)
		}
	}
	accounts.Edit(out.user("bold").ID, func(u *account.User) { u.ShowNSFW = true })
	return out
}

func do(h http.Handler, method, url, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// urls maps file names to their media URL, without the variant.
func urls(t *testing.T, h http.Handler) map[string]func(variant string) string {
	t.Helper()
	var page struct{ Items []mediaJSON }
	if err := json.Unmarshal(do(h, "GET", "/api/feed?limit=6", "").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	out := map[string]func(string) string{}
	for _, m := range page.Items {
		out[m.Name] = func(v string) string { return "/media/" + m.ID + "/" + v + "?v=" + m.Version }
	}
	return out
}

func size(t *testing.T, w *httptest.ResponseRecorder) (int, int) {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	cfg, _, err := image.DecodeConfig(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Width, cfg.Height
}

func TestRenditions(t *testing.T) {
	h := site(t).as("friend")
	u := urls(t, h)
	if w, hh := size(t, do(h, "GET", u["large.jpg"]("thumb"), "")); w != 540 || hh != 360 {
		t.Errorf("thumb is %dx%d", w, hh)
	}
	if w, hh := size(t, do(h, "GET", u["large.jpg"]("view"), "")); w != 2048 || hh != 1365 {
		t.Errorf("view is %dx%d", w, hh)
	}
	if w, hh := size(t, do(h, "GET", u["large.jpg"]("orig"), "")); w != 3000 || hh != 2000 {
		t.Errorf("orig is %dx%d", w, hh)
	}
	if w, hh := size(t, do(h, "GET", u["strip.jpg"]("thumb"), "")); w != 360 || hh != 720 {
		t.Errorf("thumb of a strip is %dx%d", w, hh)
	}
	if w, hh := size(t, do(h, "GET", u["strip.jpg"]("view"), "")); w != 400 || hh != 4000 {
		t.Errorf("view of a strip is %dx%d, should stay full size", w, hh)
	}
	if w := do(h, "GET", u["broken.jpg"]("thumb"), ""); w.Code != 404 {
		t.Errorf("thumb of a broken file: %d", w.Code)
	}
	if w := do(h, "GET", u["small.jpg"]("../etc"), ""); w.Code == 200 && !strings.Contains(w.Body.String(), "<app>") {
		t.Errorf("odd variant: %d", w.Code)
	}
}

func TestMediaCachesForeverAndHonorsRanges(t *testing.T) {
	h := site(t).as("friend")
	u := urls(t, h)
	w := do(h, "GET", u["clip.mp4"]("orig"), "", "Range", "bytes=10-14")
	if w.Code != 206 || w.Body.String() != "01234" || w.Header().Get("Content-Range") != "bytes 10-14/10000" {
		t.Fatalf("range: %d %q %s", w.Code, w.Body, w.Header().Get("Content-Range"))
	}
	if ct := w.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Errorf("content type %q", ct)
	}
	w = do(h, "GET", u["small.jpg"]("view"), "")
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("cache-control %q", cc)
	}
	if w := do(h, "GET", u["small.jpg"]("view"), "", "If-None-Match", w.Header().Get("ETag")); w.Code != 304 {
		t.Errorf("revalidation: %d", w.Code)
	}
	stale := strings.Split(u["small.jpg"]("view"), "?")[0]
	if cc := do(h, "GET", stale, "").Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Errorf("a URL without the version must not be cached forever: %q", cc)
	}
}

func TestFileTooBigForCacheIsStreamed(t *testing.T) {
	h := site(t).as("friend")
	w := do(h, "GET", urls(t, h)["huge.mp4"]("orig"), "")
	if w.Code != 200 || w.Body.Len() != 11<<20 {
		t.Fatalf("%d, %d bytes", w.Code, w.Body.Len())
	}
}

func TestAppRoutes(t *testing.T) {
	h := site(t).as("friend")
	if w := do(h, "GET", "/album/123", ""); w.Code != 200 || w.Body.String() != "<app>" {
		t.Errorf("deep link: %d", w.Code)
	}
	if w := do(h, "GET", "/assets/gone.js", ""); w.Code != 404 {
		t.Errorf("missing asset: %d", w.Code)
	}
	if w := do(h, "GET", "/api/nope", ""); w.Code != 404 {
		t.Errorf("unknown API route: %d", w.Code)
	}
	w := do(h, "GET", "/", "")
	if tag := w.Header().Get("ETag"); tag == "" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("index: etag %q, cache-control %q", tag, w.Header().Get("Cache-Control"))
	}
	if w := do(h, "GET", "/", "", "If-None-Match", w.Header().Get("ETag")); w.Code != 304 {
		t.Errorf("revalidating the app: %d", w.Code)
	}
}

// albumID finds an album's id by name, as h lists it.
func albumID(t *testing.T, h http.Handler, room, name string) string {
	t.Helper()
	var page struct{ Items []albumJSON }
	if err := json.Unmarshal(do(h, "GET", "/api/albums?room="+room, "").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, a := range page.Items {
		if a.Name == name {
			return a.ID
		}
	}
	t.Fatalf("no album %q", name)
	return ""
}

// An album lists its sidecar files, and each is served as text that no
// browser sniffs or runs, to those who may see the album only.
func TestAlbumFiles(t *testing.T) {
	s := site(t)
	friend := s.as("friend")
	cats := albumID(t, friend, "", "Cats")

	var detail struct {
		Display    string
		Attributes map[string]any
		Files      []struct {
			Name       string
			HasContent bool `json:"has_content"`
		}
	}
	if err := json.Unmarshal(do(friend, "GET", "/api/albums/"+cats, "").Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Display != "spread" || detail.Attributes["spread"] == nil {
		t.Errorf("album.json was not applied: %+v", detail)
	}
	if len(detail.Files) != 1 || detail.Files[0].Name != "album.json" || !detail.Files[0].HasContent {
		t.Errorf("files = %+v", detail.Files)
	}

	w := do(friend, "GET", "/api/albums/"+cats+"/files/album.json", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"rtl":true`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for header, want := range map[string]string{
		"Content-Type": "application/json; charset=utf-8", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": "sandbox",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}

	if w := do(friend, "GET", "/api/albums/"+cats+"/annotations?kind=tags", ""); w.Code != http.StatusOK || w.Body.String() != `{"items":[]}`+"\n" {
		t.Errorf("annotations from a source without them: %d %q", w.Code, w.Body)
	}
	if w := do(friend, "GET", "/api/albums/"+cats+"/files/notes.txt", ""); w.Code != http.StatusNotFound {
		t.Errorf("a file the album does not have: %d", w.Code)
	}
	night := albumID(t, s.as("bold"), "nsfw", "Night")
	if w := do(friend, "GET", "/api/albums/"+night+"/files/album.json", ""); w.Code != http.StatusNotFound {
		t.Errorf("an NSFW album's file to one who may not see it: %d", w.Code)
	}
	if w := do(s.as("bold"), "GET", "/api/albums/"+night+"/files/album.json", ""); w.Code != http.StatusOK || w.Body.String() != "{}" {
		t.Errorf("an NSFW album's file to one who may: %d %s", w.Code, w.Body)
	}
}
