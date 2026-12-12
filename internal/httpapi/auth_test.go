package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	userRoutes = []string{
		"PATCH /api/me", "POST /api/me/password", "GET /api/saved", "PUT /api/saved/x", "DELETE /api/saved/x", "GET /api/feed",
		"POST /api/seen", "GET /api/history", "DELETE /api/history",
		"GET /api/progress", "PUT /api/progress/x", "POST /api/progress/x", "DELETE /api/progress/x",
		"GET /api/push", "POST /api/push", "DELETE /api/push", "POST /api/push/test",
		"GET /api/albums", "GET /api/albums/random", "GET /api/albums/x", "GET /api/search", "GET /media/x/thumb", "GET /media/x/view", "GET /media/x/orig",
	}
	adminRoutes = []string{
		"GET /api/admin/people", "POST /api/admin/invites", "DELETE /api/admin/invites/x", "PATCH /api/admin/users/x",
		"DELETE /api/admin/users/x", "POST /api/admin/users/x/reset", "GET /api/admin/status", "POST /api/admin/sync", "POST /api/admin/warm",
	}
)

func TestNothingIsServedWithoutASession(t *testing.T) {
	s := site(t)
	for _, route := range append(slices.Clone(userRoutes), adminRoutes...) {
		method, path, _ := strings.Cut(route, " ")
		if w := do(s, method, path, "{}"); w.Code != 401 {
			t.Errorf("%s without a session: %d", route, w.Code)
		}
		if w := do(s, method, path, "{}", "Cookie", cookieName+"=made-up"); w.Code != 401 {
			t.Errorf("%s with a made-up session: %d", route, w.Code)
		}
	}
	if w := do(s, "GET", "/login", ""); w.Code != 200 {
		t.Errorf("the sign-in page itself: %d", w.Code)
	}
	if w := do(s, "GET", "/api/session", ""); w.Body.String() != "{\"user\":null}\n" {
		t.Errorf("session: %s", w.Body)
	}
}

func TestOnlyAdminsManage(t *testing.T) {
	s := site(t)
	for _, route := range adminRoutes {
		method, path, _ := strings.Cut(route, " ")
		if w := do(s.as("friend"), method, path, "{}"); w.Code != 403 {
			t.Errorf("%s as a friend: %d", route, w.Code)
		}
	}
}

func TestOtherSitesCannotAct(t *testing.T) {
	s := site(t)
	if w := do(s.as("admin"), "POST", "/api/admin/invites", "{}", "Sec-Fetch-Site", "cross-site"); w.Code != 403 {
		t.Errorf("from another site: %d", w.Code)
	}
	if w := do(s.as("admin"), "POST", "/api/admin/invites", "{}", "Origin", "https://evil.test"); w.Code != 403 {
		t.Errorf("from another origin: %d", w.Code)
	}
	if w := do(s.as("admin"), "POST", "/api/admin/invites", "{}", "Sec-Fetch-Site", "same-origin"); w.Code != 200 {
		t.Errorf("from this site: %d", w.Code)
	}
}

func TestInviteJoinAndSignIn(t *testing.T) {
	s := site(t)
	var made inviteJSON
	json.Unmarshal(do(s.as("admin"), "POST", "/api/admin/invites", `{"note":"小明","nsfw":true}`).Body.Bytes(), &made)
	if made.Token == "" || !made.NSFW {
		t.Fatalf("%+v", made)
	}
	if people := do(s.as("admin"), "GET", "/api/admin/people", "").Body.String(); !strings.Contains(people, "小明") || strings.Contains(people, made.Token) {
		t.Errorf("people: %s", people)
	}
	if w := do(s, "POST", "/api/invite", fmt.Sprintf(`{"token":%q}`, made.Token)); w.Code != 200 {
		t.Errorf("looking at the invitation: %d", w.Code)
	}
	w := do(s, "POST", "/api/join", fmt.Sprintf(`{"token":%q,"name":"ming","password":"long enough"}`, made.Token), "X-Forwarded-Proto", "https")
	if w.Code != 204 {
		t.Fatalf("join: %d %s", w.Code, w.Body)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie: %+v", c)
	}
	if w := do(s, "GET", "/api/session", "", "Cookie", c.Name+"="+c.Value); !strings.Contains(w.Body.String(), `"name":"ming"`) || strings.Contains(w.Body.String(), "argon2") {
		t.Errorf("session: %s", w.Body)
	}
	if w := do(s, "POST", "/api/login", `{"name":"ming","password":"wrong"}`); w.Code != 400 || len(w.Result().Cookies()) > 0 {
		t.Errorf("wrong password: %d", w.Code)
	}
	if w := do(s, "POST", "/api/login", `{"name":"ming","password":"long enough"}`); w.Code != 204 || len(w.Result().Cookies()) != 1 {
		t.Errorf("login: %d", w.Code)
	}
	do(s, "POST", "/api/logout", "", "Cookie", c.Name+"="+c.Value)
	if w := do(s, "GET", "/api/feed", "", "Cookie", c.Name+"="+c.Value); w.Code != 401 {
		t.Errorf("after signing out: %d", w.Code)
	}
}

func TestAdminsCannotLockThemselvesOut(t *testing.T) {
	s := site(t)
	me := "/api/admin/users/" + s.user("admin").ID
	for _, body := range []string{`{"admin":false}`, `{"disabled":true}`} {
		if w := do(s.as("admin"), "PATCH", me, body); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if w := do(s.as("admin"), "DELETE", me, ""); w.Code != 400 {
		t.Errorf("delete: %d", w.Code)
	}
	if w := do(s.as("admin"), "PATCH", "/api/admin/users/"+s.user("friend").ID, `{"disabled":true}`); w.Code != 204 {
		t.Errorf("disabling a friend: %d", w.Code)
	}
	if w := do(s.as("friend"), "GET", "/api/feed", ""); w.Code != 401 {
		t.Errorf("a disabled friend: %d", w.Code)
	}
}

// --- NSFW ---------------------------------------------------------------------

// leaks asks for everything there is and reports whatever mentions the NSFW
// album.
func leaks(t *testing.T, s *testSite, as, room string) (found []string) {
	t.Helper()
	nsfw := s.store.Snapshot().NSFW().Albums[0]
	media := nsfw.Media[0]
	get := func(path string) {
		if room != "" {
			path += map[bool]string{true: "&", false: "?"}[strings.Contains(path, "?")] + "room=" + room
		}
		w := do(s.as(as), "GET", path, "")
		body := strings.ToLower(w.Body.String())
		hit := strings.HasPrefix(path, "/media/") && w.Code == 200
		for _, word := range []string{"secret", "night", "hush", nsfw.ID, media.ID} {
			hit = hit || strings.Contains(body, word)
		}
		if hit {
			found = append(found, path)
		}
	}
	get("/api/session")
	get("/api/saved")
	get("/api/history")
	get("/api/progress")
	get("/api/feed?limit=200")
	get("/api/feed?limit=200&cursor=2026-01-01.1.0")
	for _, sort := range []string{"recent", "popular", "name", "size"} {
		get("/api/albums?sort=" + sort)
	}
	get("/api/albums?q=night")
	get("/api/albums?folder=Hush")
	for range 8 {
		get("/api/albums/random")
	}
	get("/api/albums/" + nsfw.ID)
	for _, v := range []string{"thumb", "view", "orig"} {
		get("/media/" + media.ID + "/" + v + "?v=" + media.Version)
	}
	return found
}

func TestNSFWDoesNotExistForThoseWhoMayNotSeeIt(t *testing.T) {
	s := site(t)
	album := s.store.Snapshot().NSFW().Albums[0]
	for _, as := range []string{"friend", "shy", "admin"} {
		for _, room := range []string{"", "nsfw", "NSFW", "all"} {
			if found := leaks(t, s, as, room); len(found) > 0 {
				t.Errorf("%s can see it through %v", as, found)
			}
		}
		if w := do(s.as(as), "PUT", "/api/saved/"+album.Media[0].ID, ""); w.Code != 404 {
			t.Errorf("%s hearting it: %d", as, w.Code)
		}
		if w := do(s.as(as), "GET", "/api/feed?room=nsfw", ""); w.Code != 404 {
			t.Errorf("%s asking for the room: %d", as, w.Code)
		}
	}
}

func TestNSFWIsKeptApartForThoseWhoMay(t *testing.T) {
	s := site(t)
	bold := s.as("bold")
	album := s.store.Snapshot().NSFW().Albums[0]
	media := album.Media[0]

	if w := do(bold, "PUT", "/api/saved/"+media.ID, ""); w.Code != 204 {
		t.Fatalf("hearting it: %d", w.Code)
	}
	if w := do(bold, "GET", "/media/"+media.ID+"/view?v="+media.Version, ""); w.Code != 200 {
		t.Errorf("opening it: %d", w.Code)
	}
	if w := do(bold, "GET", "/api/albums/"+album.ID, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"nsfw":true`) {
		t.Errorf("its album: %d", w.Code)
	}
	for _, path := range []string{"/api/feed?limit=200", "/api/albums?", "/api/saved?"} {
		if body := do(bold, "GET", path, "").Body.String(); strings.Contains(body, album.ID) {
			t.Errorf("%s mixes it in", path)
		}
		body := do(bold, "GET", path+"&room=nsfw", "").Body.String()
		if !strings.Contains(body, album.ID) || strings.Contains(body, "Cats") {
			t.Errorf("%s in its own room: %s", path, body)
		}
	}

	// Taking the permission away works at once, hearts included.
	if w := do(s.as("admin"), "PATCH", "/api/admin/users/"+s.user("bold").ID, `{"nsfw":false}`); w.Code != 204 {
		t.Fatalf("%d", w.Code)
	}
	if found := leaks(t, s, "bold", ""); len(found) > 0 {
		t.Errorf("after losing permission: %v", found)
	}
	// And giving it back does not turn the owner's switch on.
	do(s.as("admin"), "PATCH", "/api/admin/users/"+s.user("bold").ID, `{"nsfw":true}`)
	if found := leaks(t, s, "bold", "nsfw"); len(found) > 0 {
		t.Errorf("after getting it back: %v", found)
	}
}

func TestOnlyTheAllowedCanTurnNSFWOn(t *testing.T) {
	s := site(t)
	for _, as := range []string{"friend", "shy"} {
		do(s.as(as), "PATCH", "/api/me", `{"show_nsfw":true,"nsfw":true,"admin":true}`)
	}
	if u := s.user("friend"); u.SeesNSFW() || u.NSFW || u.Admin {
		t.Errorf("friend: %+v", u)
	}
	if u := s.user("shy"); !u.SeesNSFW() {
		t.Errorf("shy: %+v", u)
	}
	if w := do(s.as("shy"), "PATCH", "/api/me", `{"show_nsfw":false}`); w.Header().Get("Clear-Site-Data") != `"cache"` {
		t.Error("turning it off leaves the pictures in the browser")
	}
}

// --- hearts -------------------------------------------------------------------

func TestHeartsBelongToTheAccount(t *testing.T) {
	s := site(t)
	album := s.store.Snapshot().Safe().Albums[0]
	for _, m := range album.Media[:2] {
		if w := do(s.as("friend"), "PUT", "/api/saved/"+m.ID, ""); w.Code != 204 {
			t.Fatalf("%d", w.Code)
		}
	}
	if got := <-s.source.likes; got != album.ID {
		t.Errorf("liked %s", got)
	}
	var page struct{ Items []mediaJSON }
	json.Unmarshal(do(s.as("friend"), "GET", "/api/saved", "").Body.Bytes(), &page)
	if len(page.Items) != 2 || page.Items[0].ID != album.Media[1].ID {
		t.Errorf("saved: %+v", page.Items)
	}
	if w := do(s.as("shy"), "GET", "/api/saved", ""); w.Body.String() != "{\"items\":[]}\n" {
		t.Errorf("someone else's: %s", w.Body)
	}
	do(s.as("friend"), "DELETE", "/api/saved/"+album.Media[1].ID, "")
	if u := s.user("friend"); len(u.Saved) != 1 || len(u.Liked) != 1 || len(s.source.likes) != 0 {
		t.Errorf("%v %v, %d more likes", u.Saved, u.Liked, len(s.source.likes))
	}
}

// --- history ------------------------------------------------------------------

func TestHistoryKeepsToWhatTheAccountMaySee(t *testing.T) {
	s := site(t)
	safe := s.store.Snapshot().Safe().Albums[0].Media
	secret := s.store.Snapshot().NSFW().Albums[0].Media[0]
	body := fmt.Sprintf(`{"ids":[%q,%q,%q,"made-up"]}`, safe[0].ID, secret.ID, safe[1].ID)
	for _, as := range []string{"friend", "bold"} {
		if w := do(s.as(as), "POST", "/api/seen", body); w.Code != 204 {
			t.Fatalf("%s: %d", as, w.Code)
		}
	}
	var page struct {
		Items []struct {
			ID     string    `json:"id"`
			SeenAt time.Time `json:"seen_at"`
		}
		Total int
	}
	json.Unmarshal(do(s.as("friend"), "GET", "/api/history", "").Body.Bytes(), &page)
	if page.Total != 2 || page.Items[0].ID != safe[1].ID || page.Items[1].ID != safe[0].ID || page.Items[0].SeenAt.IsZero() {
		t.Errorf("friend's history: %+v", page)
	}
	if found := leaks(t, s, "friend", ""); len(found) > 0 {
		t.Errorf("it leaks through %v", found)
	}
	// Someone allowed sees the NSFW file in its own room only.
	if body := do(s.as("bold"), "GET", "/api/history", "").Body.String(); strings.Contains(body, secret.ID) {
		t.Error("NSFW mixed into the regular history")
	}
	if body := do(s.as("bold"), "GET", "/api/history?room=nsfw", "").Body.String(); !strings.Contains(body, secret.ID) {
		t.Error("NSFW history missing from its room")
	}
	do(s.as("friend"), "DELETE", "/api/history", "")
	if body := do(s.as("friend"), "GET", "/api/history", "").Body.String(); !strings.Contains(body, `"total":0`) {
		t.Errorf("after clearing: %s", body)
	}
}
