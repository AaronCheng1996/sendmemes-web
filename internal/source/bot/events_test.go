package bot

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// eventFeed answers GET /v1/viewer/events like the bot: the viewer events
// after ?after=, at most one, and the newest event id of any type.
type eventFeed struct {
	mu     sync.Mutex
	viewer []int64 // ids of the events the viewer feed shows
	latest int64
	polls  int
}

func (f *eventFeed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/viewer/events" || r.Header.Get("X-Viewer-Key") != "key" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.polls++
	var items []string
	for _, id := range f.viewer {
		if id > after && len(items) == 0 {
			items = append(items, fmt.Sprintf(`{"id":%d,"type":"album.created","data":{}}`, id))
		}
	}
	fmt.Fprintf(w, `{"items":[%s],"latest_id":%d}`, strings.Join(items, ","), f.latest)
}

// set changes the feed and returns the poll count at that moment: every
// poll after it sees the change.
func (f *eventFeed) set(viewer []int64, latest int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.viewer, f.latest = viewer, latest
	return f.polls
}

// waitPolls returns once two polls after since have been served. Watch polls
// one at a time, so by then it has acted on the first of them.
func (f *eventFeed) waitPolls(t *testing.T, since int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		n := f.polls
		f.mu.Unlock()
		if n >= since+2 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the feed was not polled")
}

func TestWatchReportsWhatTheViewerShows(t *testing.T) {
	feed := &eventFeed{viewer: []int64{3}, latest: 5}
	srv := httptest.NewServer(feed)
	t.Cleanup(srv.Close)
	src := New(srv.URL, "key")
	src.SetEventPoll(2 * time.Millisecond)

	changes := make(chan struct{}, 16)
	go src.Watch(t.Context(), func() { changes <- struct{}{} })
	expect := func(want int, why string) {
		t.Helper()
		if got := len(changes); got != want {
			t.Fatalf("%s: %d changes reported, want %d", why, got, want)
		}
		for range want {
			<-changes
		}
	}

	feed.waitPolls(t, feed.set([]int64{3}, 5))
	expect(0, "what happened before the first read")

	feed.waitPolls(t, feed.set([]int64{3, 6}, 6))
	expect(1, "a new album event")

	feed.waitPolls(t, feed.set([]int64{3, 6}, 9))
	expect(0, "events the viewer feed leaves out")

	feed.waitPolls(t, feed.set(nil, 2))
	expect(1, "a feed that went backwards")
}

func TestWatchGivesUpOnABotWithoutAFeed(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	src := New(srv.URL, "key")
	src.SetEventPoll(time.Millisecond)

	done := make(chan struct{})
	go func() {
		src.Watch(t.Context(), func() { t.Error("a missing feed reported a change") })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch kept polling a bot that has no event feed")
	}
}

func TestWatchIsOffAtZero(t *testing.T) {
	src := New("http://127.0.0.1:1", "key")
	src.SetEventPoll(0)
	done := make(chan struct{})
	go func() {
		src.Watch(t.Context(), func() {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Watch ran with polling off")
	}
}
