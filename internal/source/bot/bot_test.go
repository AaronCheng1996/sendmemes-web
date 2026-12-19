package bot

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

// fakeBot answers like the bot's /v1/viewer API: two albums, with media URLs
// signed by sig.
type fakeBot struct {
	sig     string
	updated string // album 1's updated_at
	thumb   []byte
	details int    // album detail requests served
	nsfw    string // album 2's, as JSON
	likes   int
	search  url.Values // the last search asked for
	filesAt string     // album 1's files_updated_at; empty for a bot too old to say
}

func (f *fakeBot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/v1/viewer/media/") {
		if r.URL.Query().Get("sig") != f.sig {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/thumb") {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(f.thumb)
			return
		}
		http.ServeContent(w, r, "x.jpg", time.Time{}, strings.NewReader("0123456789"))
		return
	}
	if r.Header.Get("X-Viewer-Key") != "key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	album := func(id int, updated string) string {
		flag := `"nsfw":false,`
		if id == 2 {
			flag = f.nsfw
		}
		if id == 1 && f.filesAt != "" {
			flag += fmt.Sprintf(`"files_updated_at":%q,`, f.filesAt)
		}
		return fmt.Sprintf(`"id":%d,"name":"Album %d","path":"Media/Album %d","mode":"Order","media_count":1,"likes":%d,"updated_at":%q,%s"cover_url":"/v1/viewer/media/%d0/thumb?exp=1&sig=x"`,
			id, id, id, f.likes, updated, flag, id)
	}
	detail := func(id int, updated string) {
		f.details++
		url := func(v string) string {
			return fmt.Sprintf("/v1/viewer/media/%d0/%s?exp=%d&sig=%s", id, v, time.Now().Add(time.Hour).Unix(), f.sig)
		}
		files := "[]"
		if id == 1 && f.filesAt != "" {
			files = fmt.Sprintf(`[{"name":"Ch1 - notes.txt","size":5,"updated_at":%q,"has_content":true}]`, f.filesAt)
		}
		fmt.Fprintf(w, `{%s,"media":[{"id":%d0,"kind":"image","name":"x.jpg","size":10,"thumb_url":%q,"url":%q}],"files":%s}`,
			album(id, updated), id, url("thumb"), url("original"), files)
	}
	const day = "2026-01-01T00:00:00Z"
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/viewer/albums":
		items := []string{"{" + album(1, f.updated) + "}", "{" + album(2, day) + "}"}
		if r.URL.Query().Get("offset") != "0" {
			items = nil
		}
		fmt.Fprintf(w, `{"items":[%s],"total":2}`, strings.Join(items, ","))
	case "GET /v1/viewer/albums/1":
		detail(1, f.updated)
	case "GET /v1/viewer/albums/2":
		detail(2, day)
	case "GET /v1/viewer/albums/1/annotations":
		if r.URL.Query().Get("kind") != "tags" {
			io.WriteString(w, `{"items":[]}`)
			return
		}
		io.WriteString(w, `{"items":[{"image_id":10,"kind":"tags","data":{"tags":["cat"]},"text":"cat"}]}`)
	case "GET /v1/viewer/albums/1/files/Ch1 - notes.txt":
		io.WriteString(w, "notes")
	case "GET /v1/viewer/albums/1/files/cg.data.cgz/raw":
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader("0123456789"))
	case "POST /v1/viewer/albums/1/like":
		f.likes++
		w.WriteHeader(http.StatusNoContent)
	case "GET /v1/viewer/search":
		f.search = r.URL.Query()
		if f.search.Get("q") == "broken" {
			io.WriteString(w, "{not json")
			return
		}
		fmt.Fprint(w, `{"items":[{"id":20,"album_id":2,"text":"兔子\n跑了"},{"id":10,"album_id":1,"text":"this is fine"}],"total":3,"offset":0,"limit":200}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func setup(t *testing.T) (*fakeBot, *Source, *library.Store) {
	t.Helper()
	f := &fakeBot{sig: "one", updated: "2026-01-01T00:00:00Z", nsfw: `"nsfw":false,`, thumb: []byte("thumb")}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	src := New(srv.URL+"/", "key")
	// Not t.TempDir: on Windows a virus scanner may still be reading the
	// library file, rewritten on every sync, when the test ends.
	dir, err := os.MkdirTemp("", "sendmemes-bot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	store := library.NewStore(src, filepath.Join(dir, "library.json"), nil)
	if err := store.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	return f, src, store
}

func read(t *testing.T, src *Source, m library.Media, v library.Variant, rng string) (string, error) {
	t.Helper()
	st, err := src.Open(t.Context(), m, v, rng)
	if err != nil {
		return "", err
	}
	defer st.Body.Close()
	b, err := io.ReadAll(st.Body)
	return string(b), err
}

func TestLoad(t *testing.T) {
	f, src, store := setup(t)
	a := store.Snapshot().Album("1")
	if a == nil || a.Name != "Album 1" || a.Mode != "Order" || a.CoverID != "10" || len(a.Media) != 1 || a.Media[0].ID != "10" {
		t.Fatalf("album = %+v", a)
	}

	// Only what changed is fetched again.
	f.details = 0
	f.updated = "2026-02-02T00:00:00Z"
	if err := src.Like(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.details != 1 {
		t.Fatalf("fetched %d albums, want 1", f.details)
	}
	if got := store.Snapshot().Album("1").Likes; got != 1 {
		t.Fatalf("likes = %d", got)
	}
}

func TestOpen(t *testing.T) {
	f, src, store := setup(t)
	m := *store.Snapshot().Media("10")

	if got, err := read(t, src, m, library.Original, ""); err != nil || got != "0123456789" {
		t.Fatalf("original = %q, %v", got, err)
	}
	if got, err := read(t, src, m, library.Original, "bytes=2-4"); err != nil || got != "234" {
		t.Fatalf("range = %q, %v", got, err)
	}
	if got, err := read(t, src, m, library.Thumb, ""); err != nil || got != "thumb" {
		t.Fatalf("thumb = %q, %v", got, err)
	}

	f.sig = "two" // the bot's key was rotated: the URLs we hold are dead
	if got, err := read(t, src, m, library.Original, ""); err != nil || got != "0123456789" {
		t.Fatalf("after rotation = %q, %v", got, err)
	}
	f.thumb = make([]byte, maxThumb+1) // a bot with no resizer
	if _, err := read(t, src, m, library.Thumb, ""); !errors.Is(err, library.ErrNoThumb) {
		t.Fatalf("oversized thumb: %v", err)
	}
	if _, err := read(t, src, library.Media{ID: "999", AlbumID: "1"}, library.Original, ""); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("unknown file: %v", err)
	}
}

func TestErrorsDoNotLeakSignatures(t *testing.T) {
	_, src, store := setup(t)
	m := *store.Snapshot().Media("10")
	src.base = "http://127.0.0.1:1"
	_, err := src.Open(t.Context(), m, library.Original, "")
	if err == nil || strings.Contains(err.Error(), "sig=") {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchText(t *testing.T) {
	f, src, _ := setup(t)
	var _ library.Searcher = src

	hits, more, err := src.SearchText(t.Context(), " 兔子 & co ", 500)
	if err != nil {
		t.Fatal(err)
	}
	// The query goes as typed: the bot does its own folding.
	if q, limit := f.search.Get("q"), f.search.Get("limit"); q != " 兔子 & co " || limit != "200" {
		t.Errorf("asked the bot for q=%q limit=%s", q, limit)
	}
	want := []library.TextHit{{MediaID: "20", Text: "兔子\n跑了"}, {MediaID: "10", Text: "this is fine"}}
	if !slices.Equal(hits, want) || !more {
		t.Errorf("hits = %+v, more = %v", hits, more)
	}

	// What someone searched for is nobody else's business, the log's included.
	if _, _, err := src.SearchText(t.Context(), "broken", 10); err == nil || strings.Contains(err.Error(), "broken") {
		t.Errorf("err = %v", err)
	}
	src.base = "http://127.0.0.1:1"
	if _, _, err := src.SearchText(t.Context(), "private words", 10); err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("err = %v", err)
	}
}

func TestNSFWFollowsTheBot(t *testing.T) {
	f, _, store := setup(t)
	if n := len(store.Snapshot().NSFW().Albums); n != 0 {
		t.Fatalf("%d albums are NSFW to begin with", n)
	}
	// Marking an album touches nothing else about it. An older bot, which does
	// not say, is taken to mean yes.
	for _, says := range []string{`"nsfw":true,`, ""} {
		f.nsfw = says
		if err := store.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		if snap := store.Snapshot(); snap.Safe().Album("2") != nil || snap.NSFW().Album("2") == nil || snap.Safe().Album("1") == nil {
			t.Errorf("bot says %q: album 2 is not hidden", says)
		}
	}
	f.nsfw = `"nsfw":false,`
	if store.Sync(t.Context()); store.Snapshot().Safe().Album("2") == nil {
		t.Error("unmarking it does not bring it back")
	}
}

// An album's sidecar files come with its detail, are fetched again when the
// bot dates them anew, and are read by name.
func TestAlbumFiles(t *testing.T) {
	f, src, store := setup(t)
	if a := store.Snapshot().Album("1"); len(a.Files) != 0 {
		t.Fatalf("files from a bot that has none: %+v", a.Files)
	}

	f.details = 0
	f.filesAt = "2026-03-03T00:00:00Z"
	if err := store.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := store.Snapshot().Album("1")
	if f.details != 1 || len(a.Files) != 1 || a.Files[0].Name != "Ch1 - notes.txt" || !a.Files[0].HasContent {
		t.Fatalf("after the files changed: %d fetched, files %+v", f.details, a.Files)
	}

	// Unchanged, they are kept without asking.
	f.details = 0
	if err := store.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.details != 0 || len(store.Snapshot().Album("1").Files) != 1 {
		t.Fatalf("fetched %d albums with nothing changed", f.details)
	}

	body, err := src.ReadFile(t.Context(), "1", "Ch1 - notes.txt")
	if err != nil || string(body) != "notes" {
		t.Fatalf("ReadFile = %q, %v", body, err)
	}
	if _, err := src.ReadFile(t.Context(), "1", "other.txt"); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("a file the bot does not have: %v", err)
	}
}

// A sidecar file streams from the bot as stored, the range passed on, and a
// range outside the file is told apart from a file that is not there.
func TestOpenFile(t *testing.T) {
	_, src, _ := setup(t)
	st, err := src.OpenFile(t.Context(), "1", "cg.data.cgz", "bytes=2-4")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(st.Body)
	st.Body.Close()
	if err != nil || string(body) != "234" || st.Status != http.StatusPartialContent || st.ContentRange != "bytes 2-4/10" || st.Size != 3 {
		t.Fatalf("ranged: %q %v, %+v", body, err, st)
	}
	if _, err := src.OpenFile(t.Context(), "1", "cg.data.cgz", "bytes=99-"); !errors.Is(err, library.ErrRange) {
		t.Fatalf("a range past the end: %v", err)
	}
	if _, err := src.OpenFile(t.Context(), "1", "other.bin", ""); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("a file the bot does not have: %v", err)
	}
}

// Annotations come through with the site's own media ids; a bot without the
// route has none.
func TestAnnotations(t *testing.T) {
	_, src, _ := setup(t)
	got, err := src.Annotations(t.Context(), "1", "tags")
	if err != nil || len(got) != 1 || got[0].MediaID != "10" || string(got[0].Data) != `{"tags":["cat"]}` || got[0].Text != "cat" {
		t.Fatalf("Annotations = %+v, %v", got, err)
	}
	if got, err := src.Annotations(t.Context(), "2", ""); err != nil || len(got) != 0 {
		t.Fatalf("from a bot without them: %+v, %v", got, err)
	}
}
