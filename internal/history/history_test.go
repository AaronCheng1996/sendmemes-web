package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var taipei = time.FixedZone("Taipei", 8*3600)

// tempDir is t.TempDir for files that are replaced often: on Windows a virus
// scanner may still be reading one of them when the test ends, which is no
// reason to fail it.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "history")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// clock is a store whose time is set by the test.
func clock(t *testing.T, path string) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, taipei)
	s := Open(path, taipei)
	s.now = func() time.Time { return now }
	return s, &now
}

func ids(entries []Entry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return strings.Join(out, " ")
}

var all = func(string) bool { return true }

func TestMostRecentFirstWithoutRepeats(t *testing.T) {
	s, now := clock(t, filepath.Join(tempDir(t), "h.json"))
	s.Add("u", []string{"a", "b", "c"})
	*now = now.Add(time.Minute)
	s.Add("u", []string{"a", "d", "d", ""})
	if got := ids(s.Recent("u", all)); got != "d a c b" {
		t.Fatalf("history = %q", got)
	}
	if got := ids(s.Recent("u", func(id string) bool { return id != "a" })); got != "d c b" {
		t.Fatalf("filtered = %q", got)
	}
	if s.Recent("someone else", all) != nil {
		t.Fatal("histories are shared")
	}
}

func TestOldestAreForgotten(t *testing.T) {
	s, _ := clock(t, filepath.Join(tempDir(t), "h.json"))
	var many []string
	for i := range Limit + 10 {
		many = append(many, fmt.Sprint(i))
	}
	s.Add("u", many)
	got := s.Recent("u", all)
	if len(got) != Limit || got[0].ID != fmt.Sprint(Limit+9) || got[Limit-1].ID != "10" {
		t.Fatalf("%d kept, from %s to %s", len(got), got[0].ID, got[len(got)-1].ID)
	}
}

func TestSeenBeforeIgnoresToday(t *testing.T) {
	s, now := clock(t, filepath.Join(tempDir(t), "h.json"))
	yesterday := *now
	s.Add("u", []string{"old", "again"})
	*now = now.Add(24 * time.Hour)
	s.Add("u", []string{"again", "new"})

	midnight := time.Date(2026, 12, 11, 0, 0, 0, 0, taipei)
	seen := s.SeenBefore("u", midnight)
	if !seen("old").Equal(yesterday) {
		t.Errorf("old: %v", seen("old"))
	}
	if !seen("again").Equal(yesterday) {
		t.Errorf("seen yesterday and today: %v, want yesterday", seen("again"))
	}
	if !seen("new").IsZero() || !seen("never").IsZero() {
		t.Error("what was first seen today counts as seen before it")
	}
	// Looking again the same day keeps the earlier day's sighting.
	*now = now.Add(time.Hour)
	s.Add("u", []string{"again"})
	if got := s.SeenBefore("u", midnight)("again"); !got.Equal(yesterday) {
		t.Errorf("after a second look today: %v", got)
	}
	if s.SeenBefore("nobody", midnight) != nil {
		t.Error("someone with no history has seen something")
	}
}

func TestSurvivesARestart(t *testing.T) {
	path := filepath.Join(tempDir(t), "h.json")
	s, now := clock(t, path)
	s.Add("u", []string{"a", "b"})
	*now = now.Add(48 * time.Hour)
	s.Add("u", []string{"a"})
	s.Add("v", []string{"c"})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	back := Open(path, taipei)
	if got := ids(back.Recent("u", all)); got != "a b" {
		t.Fatalf("after a restart: %q", got)
	}
	if e := back.Recent("u", all)[0]; !e.At.Equal(*now) || e.Before.IsZero() {
		t.Errorf("times not kept: %+v", e)
	}
	back.Forget("u")
	if err := back.Save(); err != nil {
		t.Fatal(err)
	}
	if again := Open(path, taipei); again.Recent("u", all) != nil || ids(again.Recent("v", all)) != "c" {
		t.Error("forgetting one account was not saved, or forgot another")
	}
}

func TestAMissingOrBrokenFileIsAnEmptyHistory(t *testing.T) {
	dir := tempDir(t)
	if s := Open(filepath.Join(dir, "none.json"), taipei); s.Recent("u", all) != nil {
		t.Error("history from nowhere")
	}
	broken := filepath.Join(dir, "broken.json")
	os.WriteFile(broken, []byte(`{"format":1,"users":{"u":{"ids":["a"],"at":[]}}}`), 0o600)
	if s := Open(broken, taipei); s.Recent("u", all) != nil {
		t.Error("an uneven file was read")
	}
	if _, err := os.Stat(broken + ".bad"); err != nil {
		t.Error("the broken file was not set aside")
	}
}
