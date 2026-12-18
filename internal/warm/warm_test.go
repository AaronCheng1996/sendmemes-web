package warm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/cache"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
	"github.com/AaronCheng1996/sendmemes-web/internal/media"
)

// library of n albums with each files, every third file a video; the cover is
// each album's second file.
func snapshot(t *testing.T, n, each int) *library.Snapshot {
	t.Helper()
	var albums []library.Album
	for a := range n {
		al := library.Album{ID: fmt.Sprint("a", a), Name: fmt.Sprint("Album ", a), Path: fmt.Sprint("root/", a)}
		for m := range each {
			kind, size := library.Image, int64(1000)
			if m%3 == 2 {
				kind, size = library.Video, 1<<20
			}
			al.Media = append(al.Media, library.Media{ID: fmt.Sprintf("a%d-%d", a, m), AlbumID: al.ID, Kind: kind, Name: "x", Size: size})
		}
		al.CoverID = al.Media[1].ID
		albums = append(albums, al)
	}
	src := &fixed{albums}
	s := library.NewStore(src, t.TempDir()+"/library.json", nil)
	if err := s.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s.Snapshot()
}

type fixed struct{ albums []library.Album }

func (f *fixed) Name() string { return "fixed" }
func (f *fixed) Load(context.Context, *library.Snapshot) ([]library.Album, error) {
	return f.albums, nil
}

func (f *fixed) Open(context.Context, library.Media, library.Variant, string) (*library.Stream, error) {
	return nil, library.ErrNotFound
}

func TestPlanPutsWhatIsWantedFirstAndNothingTwice(t *testing.T) {
	snap := snapshot(t, 4, 20)
	feed := library.NewFeed(3, time.UTC)
	jobs := Plan([]Room{{Snap: snap.Safe(), Feed: feed, Viewers: []*library.Viewer{nil, nil}}})

	picks := feed.Picks(snap.Safe(), nil)
	seen := map[Job]bool{}
	for i, j := range jobs {
		if seen[j] {
			t.Fatalf("job %d (%s %s) is listed twice", i, j.Media.ID, j.Variant)
		}
		seen[j] = true
	}
	// The picks' thumbnails lead.
	for i, m := range picks {
		if jobs[i].Media.ID != m.ID || jobs[i].Variant != media.Thumb {
			t.Fatalf("job %d is %s %s, want the thumbnail of pick %s", i, jobs[i].Media.ID, jobs[i].Variant, m.ID)
		}
	}
	// Then every cover, before any full-size file.
	firstBig := slices.IndexFunc(jobs, func(j Job) bool { return j.Variant != media.Thumb })
	for _, a := range snap.Safe().Albums {
		at := slices.Index(jobs, Job{*snap.Media(a.CoverID), media.Thumb})
		if at < 0 || at > firstBig {
			t.Errorf("cover of %s at %d, the first full-size file at %d", a.ID, at, firstBig)
		}
	}
	// Then the picks as the feed shows them.
	for _, m := range picks {
		want := media.View
		if m.Kind == library.Video {
			want = media.Orig
		}
		if !seen[Job{*m, want}] {
			t.Errorf("pick %s is not fetched as %s", m.ID, want)
		}
	}
	// And the first screen of every album, not more. A file past it may still
	// be fetched as one of the day's picks, which change with the date.
	picked := map[string]bool{}
	for _, m := range picks {
		picked[m.ID] = true
	}
	for _, a := range snap.Safe().Albums {
		next := a.Media[firstScreen]
		if !seen[Job{a.Media[firstScreen-1], media.Thumb}] || (seen[Job{next, media.Thumb}] && !picked[next.ID]) {
			t.Errorf("album %s: the first screen is not exactly what is fetched", a.ID)
		}
	}
}

func TestPlanSkipsLongVideos(t *testing.T) {
	snap := snapshot(t, 1, 3)
	a := snap.Albums[0]
	a.Media[2].Size = maxVideo + 1
	jobs := Plan([]Room{{Snap: snap, Feed: library.NewFeed(3, time.UTC), Viewers: []*library.Viewer{nil}}})
	for _, j := range jobs {
		if j.Media.ID == a.Media[2].ID && j.Variant == media.Orig {
			t.Fatal("a long video is fetched whole")
		}
	}
}

// fetcher pretends to fetch: the ids in have are cached already, those in
// broken fail.
type fetcher struct {
	mu      sync.Mutex
	have    map[string]bool
	broken  map[string]error
	calls   int
	running int
	most    int
}

func (f *fetcher) Warm(ctx context.Context, m library.Media, variant string) (bool, int64, error) {
	f.mu.Lock()
	f.calls++
	f.running++
	f.most = max(f.most, f.running)
	f.mu.Unlock()
	time.Sleep(2 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running--
	if err := f.broken[m.ID]; err != nil {
		return false, 0, err
	}
	key := m.ID + "/" + variant
	if f.have[key] {
		return false, 10, nil
	}
	f.have[key] = true
	return true, 10, nil
}

func TestRunCountsWhatItDid(t *testing.T) {
	snap := snapshot(t, 3, 5)
	f := &fetcher{have: map[string]bool{}, broken: map[string]error{
		"a0-0": errors.New("pcloud said no"), "a0-3": cache.ErrTooLarge, "a0-4": library.ErrNoThumb,
	}}
	rooms := func() []Room {
		return []Room{{Snap: snap, Feed: library.NewFeed(3, time.UTC), Viewers: []*library.Viewer{nil}}}
	}
	w := New(f, rooms, time.UTC)
	w.run(t.Context(), "test")
	st := w.Status()
	planned := len(Plan(rooms()))
	if st.Running || st.Planned != planned || st.Done != planned || st.Reason != "test" || st.FinishedAt.IsZero() {
		t.Fatalf("status %+v", st)
	}
	// Only a real failure counts as one; a file too big to cache or without
	// a thumbnail just has nothing to warm.
	if st.Failed == 0 || st.Error != "pcloud said no" || st.Fetched+st.Failed+countSkipped(f) < planned-2 {
		t.Errorf("status %+v", st)
	}
	if f.most > Workers {
		t.Errorf("%d fetches at once", f.most)
	}

	// A second run finds everything there.
	w.run(t.Context(), "again")
	if st := w.Status(); st.Fetched != 0 || st.Bytes != 0 {
		t.Errorf("second run fetched again: %+v", st)
	}
}

func countSkipped(f *fetcher) int {
	n := 0
	for _, err := range f.broken {
		if errors.Is(err, cache.ErrTooLarge) || errors.Is(err, library.ErrNoThumb) {
			n++
		}
	}
	return n
}

func TestKicksComeFromChangesNotFromEverySync(t *testing.T) {
	snap := snapshot(t, 2, 4)
	w := New(&fetcher{}, func() []Room { return nil }, time.UTC)
	after := w.AfterSync()
	kicked := func() bool {
		select {
		case <-w.kick:
			return true
		default:
			return false
		}
	}
	after(snap, snap)
	if !kicked() {
		t.Error("the first sync after a start did not kick")
	}
	after(snap, snap)
	if kicked() {
		t.Error("a sync that changed nothing kicked")
	}
	bigger := snapshot(t, 3, 4)
	after(snap, bigger)
	if !kicked() {
		t.Error("a new album did not kick")
	}
	w.Kick("a")
	w.Kick("b") // folded into the one waiting
	if !kicked() || kicked() {
		t.Error("kicks are not folded together")
	}
}

func TestMidnightIsAMinutePastTheNextDay(t *testing.T) {
	taipei := time.FixedZone("Taipei", 8*3600)
	w := New(&fetcher{}, nil, taipei)
	w.now = func() time.Time { return time.Date(2026, 12, 12, 23, 30, 0, 0, taipei) }
	if got := w.untilTomorrow(); got != 31*time.Minute {
		t.Errorf("until tomorrow: %v", got)
	}
}
