package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

// textSource is the test library with text read off its pictures, as the bot
// has: every search finds the hits it is given, from all over the library.
type textSource struct {
	*likeSource
	hits  []library.TextHit
	more  bool
	err   error
	asked []string
}

func (s *textSource) SearchText(_ context.Context, q string, _ int) ([]library.TextHit, bool, error) {
	s.asked = append(s.asked, q)
	return s.hits, s.more, s.err
}

// searching is the test site over a source that can search text.
func searching(t *testing.T) (*testSite, *textSource) {
	t.Helper()
	s := site(t)
	src := &textSource{likeSource: s.source}
	s.server.Source = src
	return s, src
}

type hitPage struct {
	Items []hitJSON
	More  bool
}

func (s *testSite) search(t *testing.T, as, path string) (int, hitPage, string) {
	t.Helper()
	w := do(s.as(as), "GET", path, "")
	var page hitPage
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, page, w.Body.String()
}

func names(items []hitJSON) []string {
	out := []string{}
	for _, m := range items {
		out = append(out, m.Name)
	}
	return out
}

// mediaID finds a file of the test library by name.
func mediaID(t *testing.T, s *testSite, name string) string {
	t.Helper()
	for _, a := range s.store.Snapshot().Albums {
		for _, m := range a.Media {
			if m.Name == name {
				return m.ID
			}
		}
	}
	t.Fatalf("no %s", name)
	return ""
}

func TestTextSearchKeepsToTheRoom(t *testing.T) {
	s, src := searching(t)
	id := func(name string) string { return mediaID(t, s, name) }
	src.hits = []library.TextHit{
		{MediaID: id("secret.jpg"), Text: "night words"},
		{MediaID: id("small.jpg"), Text: "small words"},
		{MediaID: "424242", Text: "not synced yet"},
		{MediaID: id("secret2.jpg"), Text: "night words again"},
		{MediaID: id("large.jpg"), Text: "large\nwords"},
	}
	src.more = true
	nsfw := s.store.Snapshot().NSFW().Albums[0]

	// The regular room has the regular pictures only, in the source's order,
	// whoever asks. Nor does it let on that anything was left out.
	for _, as := range []string{"friend", "shy", "admin", "bold"} {
		code, page, body := s.search(t, as, "/api/search?q=words")
		if code != 200 || !slices.Equal(names(page.Items), []string{"small.jpg", "large.jpg"}) || page.More {
			t.Fatalf("%s: %d %s", as, code, body)
		}
		if hit := page.Items[1]; hit.Text != "large\nwords" || hit.AlbumName != "Cats" || hit.Kind != "image" || hit.Version == "" {
			t.Errorf("%s: hit = %+v", as, hit)
		}
		for _, word := range []string{"night", "secret", "hush", "424242", nsfw.ID} {
			if strings.Contains(strings.ToLower(body), word) {
				t.Errorf("%s: %q in %s", as, word, body)
			}
		}
	}

	// The NSFW room exists only for those who may and want to see it.
	for _, as := range []string{"friend", "shy", "admin"} {
		if code, _, _ := s.search(t, as, "/api/search?q=words&room=nsfw"); code != 404 {
			t.Errorf("%s asking for the NSFW room: %d", as, code)
		}
	}
	code, page, body := s.search(t, "bold", "/api/search?q=words&room=nsfw")
	if code != 200 || !slices.Equal(names(page.Items), []string{"secret.jpg", "secret2.jpg"}) || strings.Contains(body, "Cats") {
		t.Errorf("bold in the NSFW room: %d %s", code, body)
	}

	// With nothing left out, there being more is worth saying.
	src.hits = src.hits[1:2]
	if _, page, body := s.search(t, "friend", "/api/search?q=words"); len(page.Items) != 1 || !page.More {
		t.Errorf("all hits kept: %s", body)
	}
}

func TestTextSearchQuery(t *testing.T) {
	s, src := searching(t)
	if code, page, body := s.search(t, "friend", "/api/search?q=%20%20"); code != 200 || len(page.Items) != 0 || !strings.Contains(body, `"items":[]`) {
		t.Errorf("a blank search: %d %s", code, body)
	}
	if len(src.asked) != 0 {
		t.Errorf("a blank search reached the source: %q", src.asked)
	}
	s.search(t, "friend", "/api/search?q="+url.QueryEscape(" 兔子 "))
	if !slices.Equal(src.asked, []string{"兔子"}) {
		t.Errorf("asked %q", src.asked)
	}
	if code, _, _ := s.search(t, "friend", "/api/search?q="+url.QueryEscape(strings.Repeat("字", maxQuery+1))); code != 400 {
		t.Errorf("an overlong search: %d", code)
	}
	src.err = errors.New("bot unreachable")
	if code, _, body := s.search(t, "friend", "/api/search?q=words"); code != 502 || !strings.Contains(body, "search failed") {
		t.Errorf("the source failing: %d %s", code, body)
	}
}

func TestTextSearchNeedsASourceThatCan(t *testing.T) {
	s := site(t) // a folder, which has no text read off its pictures
	if body := do(s.as("friend"), "GET", "/api/session", "").Body.String(); !strings.Contains(body, `"text_search":false`) {
		t.Errorf("session: %s", body)
	}
	if code, _, body := s.search(t, "friend", "/api/search?q=words"); code != 404 || !strings.Contains(body, "text search is not available") {
		t.Errorf("searching anyway: %d %s", code, body)
	}

	s, _ = searching(t)
	if body := do(s.as("friend"), "GET", "/api/session", "").Body.String(); !strings.Contains(body, `"text_search":true`) {
		t.Errorf("session with a source that searches: %s", body)
	}
}
