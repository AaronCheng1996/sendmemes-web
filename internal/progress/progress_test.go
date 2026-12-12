package progress

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tempDir is t.TempDir for files that are replaced often: on Windows a virus
// scanner may still be reading one of them when the test ends, which is no
// reason to fail it.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "progress")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// clock is a store whose time is set by the test.
func clock(t *testing.T, path string) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := Open(path)
	s.now = func() time.Time { return now }
	return s, &now
}

func albums(entries []Entry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Album)
	}
	return strings.Join(out, " ")
}

func TestOneEntryPerAlbumMostRecentFirst(t *testing.T) {
	s, now := clock(t, filepath.Join(tempDir(t), "p.json"))
	s.Set("u", Entry{Album: "a", Media: "a1", Index: 0, Count: 3})
	*now = now.Add(time.Second)
	s.Set("u", Entry{Album: "b", Media: "b5", Index: 4, Count: 9})
	*now = now.Add(time.Second)
	s.Set("u", Entry{Album: "a", Media: "a2", Index: 1, Count: 3})
	s.Set("u", Entry{Album: "", Media: "x"})
	s.Set("u", Entry{Album: "c", Media: ""})

	if got := albums(s.Recent("u")); got != "a b" {
		t.Fatalf("recent = %q", got)
	}
	if e, ok := s.Get("u", "a"); !ok || e.Media != "a2" || e.Index != 1 || e.Count != 3 || !e.At.Equal(*now) {
		t.Errorf("a: %+v %v", e, ok)
	}
	if _, ok := s.Get("v", "a"); ok || len(s.Recent("v")) != 0 {
		t.Error("progress is shared between accounts")
	}
	s.Clear("u", "a")
	if got := albums(s.Recent("u")); got != "b" {
		t.Errorf("after clearing a: %q", got)
	}
}

func TestOldestAlbumsAreForgotten(t *testing.T) {
	s, now := clock(t, filepath.Join(tempDir(t), "p.json"))
	for i := range Limit + 10 {
		*now = now.Add(time.Second)
		s.Set("u", Entry{Album: fmt.Sprint(i), Media: "m"})
	}
	got := s.Recent("u")
	if len(got) != Limit || got[0].Album != fmt.Sprint(Limit+9) || got[Limit-1].Album != "10" {
		t.Fatalf("%d kept, from %s to %s", len(got), got[0].Album, got[len(got)-1].Album)
	}
	// Coming back to an old album keeps it, and the next oldest goes instead.
	*now = now.Add(time.Second)
	s.Set("u", Entry{Album: "10", Media: "m"})
	*now = now.Add(time.Second)
	s.Set("u", Entry{Album: "new", Media: "m"})
	if _, ok := s.Get("u", "10"); !ok {
		t.Error("an album just looked at was forgotten")
	}
	if _, ok := s.Get("u", "11"); ok {
		t.Error("the oldest album was kept past the limit")
	}
	if n := len(s.Recent("u")); n != Limit {
		t.Errorf("%d kept", n)
	}
}

func TestSurvivesARestart(t *testing.T) {
	path := filepath.Join(tempDir(t), "p.json")
	s, now := clock(t, path)
	s.Set("u", Entry{Album: "a", Media: "a7", Index: 6, Count: 10})
	*now = now.Add(1500 * time.Millisecond)
	s.Set("u", Entry{Album: "b", Media: "b1", Index: 0, Count: 2})
	s.Set("v", Entry{Album: "a", Media: "a1", Index: 0, Count: 10})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	back := Open(path)
	if got := albums(back.Recent("u")); got != "b a" {
		t.Fatalf("after a restart: %q", got)
	}
	if e, _ := back.Get("u", "a"); e.Media != "a7" || e.Index != 6 || e.Count != 10 || !e.At.Equal(now.Add(-1500*time.Millisecond)) {
		t.Errorf("not kept as it was: %+v", e)
	}
	back.Forget("u")
	if err := back.Save(); err != nil {
		t.Fatal(err)
	}
	if again := Open(path); len(again.Recent("u")) != 0 || albums(again.Recent("v")) != "a" {
		t.Error("forgetting one account was not saved, or forgot another")
	}
}

func TestAMissingOrBrokenFileIsNoProgress(t *testing.T) {
	dir := tempDir(t)
	if s := Open(filepath.Join(dir, "none.json")); len(s.Recent("u")) != 0 {
		t.Error("progress from nowhere")
	}
	for name, body := range map[string]string{
		"junk.json":   `not json`,
		"format.json": `{"format":99,"users":{"u":{"a":{"media":"m"}}}}`,
		"empty.json":  `{"format":1,"users":{"u":{"a":{"media":""}}}}`,
	} {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte(body), 0o600)
		if s := Open(path); len(s.Recent("u")) != 0 {
			t.Errorf("%s was read", name)
		}
		if _, err := os.Stat(path + ".bad"); err != nil {
			t.Errorf("%s was not set aside", name)
		}
	}
}
