package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-web/internal/progress"
)

type albumWithProgress struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Count    int           `json:"count"`
	Progress *progressJSON `json:"progress"`
}

func whereLeftIn(t *testing.T, s *testSite, as, album string) *progressJSON {
	t.Helper()
	w := do(s.as(as), "GET", "/api/albums/"+album, "")
	var a albumWithProgress
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != 200 {
		t.Fatalf("album: %d %s", w.Code, w.Body)
	}
	return a.Progress
}

func continueList(t *testing.T, s *testSite, as, room string) []albumWithProgress {
	t.Helper()
	w := do(s.as(as), "GET", "/api/progress?room="+room, "")
	var page struct{ Items []albumWithProgress }
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 {
		t.Fatalf("progress: %d %s", w.Code, w.Body)
	}
	return page.Items
}

func TestProgressIsPinnedToTheAlbum(t *testing.T) {
	s := site(t)
	cats := s.store.Snapshot().Safe().Albums[0]
	night := s.store.Snapshot().NSFW().Albums[0]
	put := func(as, album, body string, header ...string) int {
		return do(s.as(as), "PUT", "/api/progress/"+album, body, header...).Code
	}
	media := func(id string) string { return fmt.Sprintf(`{"media":%q}`, id) }

	if p := whereLeftIn(t, s, "friend", cats.ID); p != nil {
		t.Fatalf("progress before any: %+v", p)
	}
	if code := put("friend", cats.ID, media(cats.Media[2].ID)); code != 204 {
		t.Fatalf("put: %d", code)
	}
	if p := whereLeftIn(t, s, "friend", cats.ID); p == nil || p.Media != cats.Media[2].ID || p.Index != 2 || p.Count != len(cats.Media) || p.At.IsZero() {
		t.Errorf("after put: %+v", p)
	}
	if p := whereLeftIn(t, s, "shy", cats.ID); p != nil {
		t.Errorf("someone else's progress: %+v", p)
	}

	// Only a file of that album, and only an album the account may see.
	for _, c := range []struct {
		as, album, body string
		want            int
	}{
		{"bold", cats.ID, media(night.Media[0].ID), 400},
		{"friend", cats.ID, media("made-up"), 400},
		{"friend", cats.ID, `{"media":`, 400},
		{"friend", night.ID, media(night.Media[0].ID), 404},
		{"friend", "made-up", media(cats.Media[0].ID), 404},
	} {
		if code := put(c.as, c.album, c.body); code != c.want {
			t.Errorf("%s putting %s in %s: %d, want %d", c.as, c.body, c.album, code, c.want)
		}
	}
	if p := whereLeftIn(t, s, "friend", cats.ID); p == nil || p.Index != 2 {
		t.Errorf("a refused put changed it: %+v", p)
	}

	// A beacon: POST, with a plain text body.
	if w := do(s.as("friend"), "POST", "/api/progress/"+cats.ID, media(cats.Media[3].ID), "Content-Type", "text/plain;charset=UTF-8", "Sec-Fetch-Site", "same-origin"); w.Code != 204 {
		t.Fatalf("beacon: %d %s", w.Code, w.Body)
	}
	if p := whereLeftIn(t, s, "friend", cats.ID); p == nil || p.Index != 3 {
		t.Errorf("after the beacon: %+v", p)
	}

	if w := do(s.as("friend"), "DELETE", "/api/progress/"+cats.ID, ""); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	if p := whereLeftIn(t, s, "friend", cats.ID); p != nil {
		t.Errorf("after starting over: %+v", p)
	}

	// A file that has gone since is no place to carry on from.
	s.progress.Set(s.user("friend").ID, progress.Entry{Album: cats.ID, Media: "gone"})
	if p := whereLeftIn(t, s, "friend", cats.ID); p != nil {
		t.Errorf("progress at a file that is gone: %+v", p)
	}

	// Deleting an account forgets where it was.
	put("friend", cats.ID, media(cats.Media[1].ID))
	if w := do(s.as("admin"), "DELETE", "/api/admin/users/"+s.user("friend").ID, ""); w.Code != 204 {
		t.Fatalf("deleting friend: %d", w.Code)
	}
	if len(s.progress.Recent(s.user("friend").ID)) != 0 {
		t.Error("a deleted account's progress was kept")
	}
}

func TestContinueWatchingKeepsToItsRoom(t *testing.T) {
	s := site(t)
	cats := s.store.Snapshot().Safe().Albums[0]
	night := s.store.Snapshot().NSFW().Albums[0]
	put := func(album, media string) {
		t.Helper()
		if w := do(s.as("bold"), "PUT", "/api/progress/"+album, fmt.Sprintf(`{"media":%q}`, media)); w.Code != 204 {
			t.Fatalf("put: %d", w.Code)
		}
	}
	put(night.ID, night.Media[0].ID)
	put(cats.ID, cats.Media[1].ID)

	safe := continueList(t, s, "bold", "")
	if len(safe) != 1 || safe[0].ID != cats.ID || safe[0].Name != "Cats" || safe[0].Count != len(cats.Media) || safe[0].Progress == nil || safe[0].Progress.Index != 1 {
		t.Errorf("regular room: %+v", safe)
	}
	if body := do(s.as("bold"), "GET", "/api/progress", "").Body.String(); strings.Contains(body, night.ID) || strings.Contains(body, "Night") {
		t.Errorf("NSFW mixed into the regular room: %s", body)
	}
	nsfw := continueList(t, s, "bold", "nsfw")
	if len(nsfw) != 1 || nsfw[0].ID != night.ID || nsfw[0].Progress.Index != 0 || nsfw[0].Progress.Count != 2 {
		t.Errorf("NSFW room: %+v", nsfw)
	}
	if body := do(s.as("bold"), "GET", "/api/progress?room=nsfw", "").Body.String(); strings.Contains(body, cats.ID) {
		t.Errorf("the regular album in the NSFW room: %s", body)
	}

	// Others have their own, and the NSFW room only if it is theirs.
	if got := continueList(t, s, "friend", ""); len(got) != 0 {
		t.Errorf("friend sees bold's: %+v", got)
	}
	for _, as := range []string{"friend", "shy"} {
		if w := do(s.as(as), "GET", "/api/progress?room=nsfw", ""); w.Code != 404 {
			t.Errorf("%s asking for the NSFW room: %d", as, w.Code)
		}
	}

	// An album seen to its last file is finished, and drops out.
	put(cats.ID, cats.Media[len(cats.Media)-1].ID)
	if got := continueList(t, s, "bold", ""); len(got) != 0 {
		t.Errorf("a finished album is still listed: %+v", got)
	}
	if p := whereLeftIn(t, s, "bold", cats.ID); p == nil || p.Index != len(cats.Media)-1 {
		t.Errorf("the album itself still says where: %+v", p)
	}

	// Losing the permission takes the NSFW album out of every list at once.
	do(s.as("admin"), "PATCH", "/api/admin/users/"+s.user("bold").ID, `{"nsfw":false}`)
	if w := do(s.as("bold"), "GET", "/api/progress?room=nsfw", ""); w.Code != 404 {
		t.Errorf("NSFW room after losing permission: %d", w.Code)
	}
	if w := do(s.as("bold"), "PUT", "/api/progress/"+night.ID, fmt.Sprintf(`{"media":%q}`, night.Media[1].ID)); w.Code != 404 {
		t.Errorf("recording progress in it after losing permission: %d", w.Code)
	}
}
