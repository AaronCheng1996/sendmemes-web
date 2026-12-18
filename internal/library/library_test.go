package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sample(albums, each int) *Snapshot {
	var list []Album
	for a := range albums {
		al := Album{ID: fmt.Sprint("a", a), Name: fmt.Sprint("Album ", a), Path: "root/Album"}
		for m := range each {
			al.Media = append(al.Media, Media{ID: fmt.Sprintf("a%d-%d", a, m), AlbumID: al.ID, Kind: Image, Name: "x.jpg"})
		}
		list = append(list, al)
	}
	return newSnapshot("test", time.Now(), list)
}

func fixedFeed(daily int, day string) *Feed {
	f := NewFeed(daily, time.UTC)
	t, _ := time.Parse(time.DateOnly, day)
	f.now = func() time.Time { return t.Add(10 * time.Hour) }
	return f
}

func ids(p FeedPage) []string {
	var out []string
	for _, m := range p.Items {
		out = append(out, m.ID)
	}
	return out
}

func TestFeedIsStableWithinADayAndChangesBetweenDays(t *testing.T) {
	snap := sample(40, 5)
	a := ids(fixedFeed(30, "2026-12-11").Page(snap, "", 30, nil))
	b := ids(fixedFeed(30, "2026-12-11").Page(snap, "", 30, nil)) // another process, same day
	c := ids(fixedFeed(30, "2026-12-12").Page(snap, "", 30, nil))
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatal("same day gave different picks")
	}
	if fmt.Sprint(a) == fmt.Sprint(c) {
		t.Fatal("the next day gave the same picks")
	}
}

func TestDailyPicksComeFromDifferentAlbums(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range fixedFeed(30, "2026-12-11").Page(sample(40, 50), "", 30, nil).Items {
		if seen[m.AlbumID] {
			t.Fatalf("album %s picked twice", m.AlbumID)
		}
		seen[m.AlbumID] = true
	}
}

func TestFeedCoversEverythingOnceThenLoops(t *testing.T) {
	snap := sample(3, 7) // 21 files, fewer albums than daily picks
	f := fixedFeed(10, "2026-12-11")
	seen, cursor := map[string]int{}, ""
	for range 3 {
		p := f.Page(snap, cursor, 7, nil)
		for _, id := range ids(p) {
			seen[id]++
		}
		cursor = p.Next
	}
	if len(seen) != 21 {
		t.Fatalf("one round showed %d distinct files, want 21", len(seen))
	}
	if p := f.Page(snap, cursor, 5, nil); len(p.Items) != 5 || p.Daily != 10 {
		t.Fatalf("second round = %d items, daily %d", len(p.Items), p.Daily)
	}
}

func TestFeedSurvivesEmptyLibraryAndRemovedFiles(t *testing.T) {
	f := fixedFeed(10, "2026-12-11")
	if p := f.Page(sample(0, 0), "", 10, nil); len(p.Items) != 0 || p.Next != "" {
		t.Fatalf("empty library gave %+v", p)
	}
	f.Page(sample(5, 5), "", 10, nil) // freezes the day's order
	if p := f.Page(sample(1, 1), "", 10, nil); len(p.Items) == 0 || p.Items[0].ID != "a0-0" {
		t.Fatalf("after removals: %v", ids(p))
	}
	if p := f.Page(sample(0, 0), "", 10, nil); len(p.Items) != 0 {
		t.Fatal("removed files are still served")
	}
}

func TestFindFiltersByFolderSubtree(t *testing.T) {
	s := newSnapshot("t", time.Now(), []Album{
		{ID: "1", Name: "B10", Path: "Media/Crawler/B10"},
		{ID: "2", Name: "B2", Path: "Media/Crawler/B2"},
		{ID: "3", Name: "C", Path: "Media/CrawlerOld/C"},
		{ID: "4", Name: "D", Path: "Media/D"},
	})
	got := ""
	for _, a := range s.Find("", "media/crawler", SortName) {
		got += a.Name + " "
	}
	if got != "B2 B10 " {
		t.Fatalf("got %q", got)
	}
}

type fakeSource struct {
	albums []Album
	err    error
}

func (f *fakeSource) Name() string { return "fake" }
func (f *fakeSource) Load(context.Context, *Snapshot) ([]Album, error) {
	return f.albums, f.err
}
func (f *fakeSource) Open(context.Context, Media, Variant, string) (*Stream, error) {
	return nil, ErrNotFound
}

func TestStoreKeepsLibraryWhenSourceBreaks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "library.json")
	src := &fakeSource{albums: sample(2, 2).Albums}
	s := NewStore(src, file, nil)
	if err := s.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	src.albums = nil
	if s.Sync(t.Context()) == nil || len(s.Snapshot().Albums) != 2 {
		t.Fatal("an empty result should be refused")
	}
	src.err = errors.New("down")
	if s.Sync(t.Context()) == nil || s.LastError() != "down" {
		t.Fatalf("last error = %q", s.LastError())
	}
	// A restart with the source still down serves the saved library.
	if n := NewStore(src, file, nil).Snapshot().MediaCount(); n != 4 {
		t.Fatalf("restored %d files, want 4", n)
	}
}

func TestNSFWIsSplitOff(t *testing.T) {
	file := filepath.Join(t.TempDir(), "library.json")
	albums := []Album{
		{ID: "1", Path: "Media/Cats", Media: []Media{{ID: "m1"}}},
		{ID: "2", Path: "Media/Flagged", NSFW: true, Media: []Media{{ID: "m2"}}},
		{ID: "3", Path: "Media/Private/Deep/Down", Media: []Media{{ID: "m3"}}},
		{ID: "4", Path: "Media/PrivateNot", Media: []Media{{ID: "m4"}}},
	}
	src := &fakeSource{albums: albums}
	s := NewStore(src, file, []string{"media/private"})
	if err := s.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	check := func(s *Store) {
		t.Helper()
		safe, nsfw := s.Snapshot().Safe(), s.Snapshot().NSFW()
		for id, hidden := range map[string]bool{"1": false, "2": true, "3": true, "4": false} {
			if (safe.Album(id) == nil) != hidden || (nsfw.Album(id) == nil) == hidden {
				t.Errorf("album %s is in the wrong half", id)
			}
			if (safe.Media("m"+id) == nil) != hidden || (nsfw.Media("m"+id) == nil) == hidden {
				t.Errorf("a file of album %s is in the wrong half", id)
			}
		}
	}
	check(s)
	src.err = errors.New("down")
	check(NewStore(src, file, []string{"media/private"})) // from the saved snapshot

	// A folder named since the snapshot was saved counts straight away.
	if NewStore(src, file, []string{"Media/Cats"}).Snapshot().Safe().Album("1") != nil {
		t.Error("the new folder is not hidden until the next sync")
	}
	// A snapshot from before albums said whether they were NSFW is not used.
	os.WriteFile(file, []byte(`{"source":"fake","albums":[{"id":"2","path":"Media/Flagged"}]}`), 0o600)
	if n := len(NewStore(src, file, nil).Snapshot().Safe().Albums); n != 0 {
		t.Errorf("%d albums from an old snapshot", n)
	}
}

func TestFailedSyncIsRetriedSooner(t *testing.T) {
	for failures, want := range map[int]time.Duration{1: 15 * time.Second, 2: 30 * time.Second, 4: 2 * time.Minute, 6: 8 * time.Minute, 7: 10 * time.Minute, 99: 10 * time.Minute} {
		if got := retryIn(failures, 10*time.Minute); got != want {
			t.Errorf("after %d failures: %v, want %v", failures, got, want)
		}
	}
	if got := retryIn(1, 5*time.Second); got != 5*time.Second {
		t.Errorf("a short interval is not waited out: %v", got)
	}
}

// seer is a viewer whose history is a map from id to when it was seen.
func seer(id string, seen map[string]time.Time) *Viewer {
	return &Viewer{ID: id, SeenBefore: func(cutoff time.Time) func(string) time.Time {
		return func(id string) time.Time {
			if at := seen[id]; at.Before(cutoff) {
				return at
			}
			return time.Time{}
		}
	}}
}

func TestSomeoneWithNoHistoryGetsTheSharedFeed(t *testing.T) {
	snap := sample(10, 5)
	shared := ids(fixedFeed(5, "2026-12-11").Page(snap, "", 50, nil))
	if got := ids(fixedFeed(5, "2026-12-11").Page(snap, "", 50, seer("u", nil))); fmt.Sprint(got) != fmt.Sprint(shared) {
		t.Fatal("an empty history changed the order")
	}
	if got := ids(fixedFeed(5, "2026-12-11").Page(snap, "", 50, &Viewer{ID: "v"})); fmt.Sprint(got) != fmt.Sprint(shared) {
		t.Fatal("a viewer without a history changed the order")
	}
}

func TestUnseenFilesComeFirst(t *testing.T) {
	snap := sample(10, 5) // 50 files
	f := fixedFeed(5, "2026-12-11")
	shared := ids(f.Page(snap, "", 50, nil))

	// Seen before today: the shared picks, and 20 more, at different times.
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	seen := map[string]time.Time{}
	for i, id := range shared[:25] {
		seen[id] = day.Add(time.Duration(25-i) * time.Hour) // the first seen most recently
	}
	mine := ids(f.Page(snap, "", 50, seer("u", seen)))
	if len(mine) != 50 {
		t.Fatalf("%d files", len(mine))
	}
	for i, id := range mine[:25] {
		if _, ok := seen[id]; ok {
			t.Fatalf("seen file %s at %d, before unseen ones", id, i)
		}
	}
	for i := 26; i < 50; i++ {
		if !seen[mine[i-1]].Before(seen[mine[i]]) {
			t.Fatalf("seen files not oldest first at %d", i)
		}
	}
	// The picks still come one per album.
	albums := map[string]bool{}
	for _, m := range f.Page(snap, "", 5, seer("u", seen)).Items {
		if albums[m.AlbumID] {
			t.Fatal("two picks from one album")
		}
		albums[m.AlbumID] = true
	}
}

func TestTodaysViewsDoNotMoveTodaysFeed(t *testing.T) {
	snap := sample(10, 5)
	f := fixedFeed(5, "2026-12-11")
	seen := map[string]time.Time{}
	before := ids(f.Page(snap, "", 50, seer("u", seen)))
	for _, id := range before[:10] {
		seen[id] = f.now() // looked at this morning
	}
	if after := ids(fixedFeed(5, "2026-12-11").Page(snap, "", 50, seer("u", seen))); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("what was seen today reordered today's feed")
	}
	tomorrow := ids(fixedFeed(5, "2026-12-12").Page(snap, "", 50, seer("u", seen)))
	for _, id := range tomorrow[:40] {
		if _, ok := seen[id]; ok {
			t.Fatal("tomorrow's feed puts today's files before unseen ones")
		}
	}
}

func TestPicksAreTheStartOfTheFeed(t *testing.T) {
	snap := sample(10, 5)
	f := fixedFeed(4, "2026-12-11")
	var picks []string
	for _, m := range f.Picks(snap, nil) {
		picks = append(picks, m.ID)
	}
	if got := ids(f.Page(snap, "", 4, nil)); fmt.Sprint(got) != fmt.Sprint(picks) {
		t.Fatalf("picks %v, feed %v", picks, got)
	}
}

// watchingSource is a source that reports changes when told to. Each Load
// announces itself on loads and then waits for release.
type watchingSource struct {
	fakeSource
	loads, release chan struct{}
	changed        chan func()
}

func (w *watchingSource) Load(ctx context.Context, prev *Snapshot) ([]Album, error) {
	w.loads <- struct{}{}
	<-w.release
	return w.fakeSource.Load(ctx, prev)
}

func (w *watchingSource) Watch(_ context.Context, changed func()) { w.changed <- changed }

func TestAChangeAtTheSourceSyncsAtOnce(t *testing.T) {
	src := &watchingSource{
		fakeSource: fakeSource{albums: sample(1, 1).Albums},
		loads:      make(chan struct{}),
		release:    make(chan struct{}),
		changed:    make(chan func(), 1),
	}
	s := NewStore(src, filepath.Join(t.TempDir(), "library.json"), nil)
	go s.Run(t.Context(), time.Hour)

	// loading waits until a sync is under way, holding it there.
	loading := func(what string) {
		t.Helper()
		select {
		case <-src.loads:
		case <-time.After(5 * time.Second):
			t.Fatalf("no sync %s", what)
		}
	}
	loading("at start")
	var changed func()
	select {
	case changed = <-src.changed:
	case <-time.After(5 * time.Second):
		t.Fatal("the store never watched its source")
	}
	src.release <- struct{}{}

	changed()
	loading("after a change")
	// More changes while that sync runs make one more sync, not one each.
	changed()
	changed()
	changed()
	src.release <- struct{}{}
	loading("for changes made during a sync")
	src.release <- struct{}{}
	select {
	case <-src.loads:
		t.Fatal("changes made during one sync were synced more than once")
	case <-time.After(50 * time.Millisecond):
	}
}
