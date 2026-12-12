// Package warm fetches what people are about to look at into the cache before
// they ask for it: the day's picks, album covers, and the first screen of
// every album. Opening the site then waits on the local disk, not on pCloud.
//
// It runs after a sync that changed the library, when the day turns over (new
// picks), and on request from the admin page. It takes few connections at a
// time, since the bot allows only three requests to pCloud at once in all and
// the people using the site come first.
package warm

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/cache"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
	"github.com/AaronCheng1996/sendmemes-web/internal/media"
)

const (
	// Workers is how many files are fetched at once.
	Workers = 2
	// firstScreen is how many thumbnails of each album are fetched: about
	// what a phone shows before scrolling.
	firstScreen = 15
	// maxVideo is the largest video fetched ahead. The feed plays videos
	// from the original, so a pick that is a video is fetched whole, but not
	// a long one: it would push other files out for a maybe.
	maxVideo = 48 << 20
)

// Room is one half of the library as the feed shows it, and whom to warm it
// for. A nil Viewer stands for anyone without a history.
type Room struct {
	Snap    *library.Snapshot
	Feed    *library.Feed
	Viewers []*library.Viewer
}

// Job is one rendition of one file to fetch.
type Job struct {
	Media   library.Media
	Variant string
}

// Fetcher is what warm-up fetches through; media.Service is one.
type Fetcher interface {
	Warm(ctx context.Context, m library.Media, variant string) (fetched bool, size int64, err error)
}

// Status is the last or current run, for the admin page.
type Status struct {
	Enabled    bool      `json:"enabled"`
	Running    bool      `json:"running"`
	Reason     string    `json:"reason"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Planned    int       `json:"planned"`
	Done       int       `json:"done"`    // looked at so far, cached or not
	Fetched    int       `json:"fetched"` // of those, had to be fetched
	Failed     int       `json:"failed"`
	Bytes      int64     `json:"bytes"` // fetched
	Error      string    `json:"error"` // the last failure
}

// Warmer runs warm-ups one at a time.
type Warmer struct {
	fetch Fetcher
	rooms func() []Room
	loc   *time.Location
	now   func() time.Time

	kick chan string

	mu     sync.Mutex
	status Status
}

// New creates a warmer. rooms says what to warm when a run starts.
func New(fetch Fetcher, rooms func() []Room, loc *time.Location) *Warmer {
	return &Warmer{fetch: fetch, rooms: rooms, loc: loc, now: time.Now, kick: make(chan string, 1), status: Status{Enabled: true}}
}

// Kick asks for a run. A run asked for while one is going starts when it
// ends; any number of such requests make one run.
func (w *Warmer) Kick(reason string) {
	select {
	case w.kick <- reason:
	default:
	}
}

// AfterSync kicks a run when a sync has changed the library, and on the first
// sync after a start.
func (w *Warmer) AfterSync() func(prev, next *library.Snapshot) {
	first := true
	return func(prev, next *library.Snapshot) {
		if first || library.Changed(prev, next) {
			w.Kick("sync")
		}
		first = false
	}
}

// Status reports the last or current run.
func (w *Warmer) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

// Run serves kicks, and kicks a run itself every midnight, until ctx ends.
func (w *Warmer) Run(ctx context.Context) {
	for {
		midnight := time.NewTimer(w.untilTomorrow())
		select {
		case <-ctx.Done():
			midnight.Stop()
			return
		case reason := <-w.kick:
			midnight.Stop()
			w.run(ctx, reason)
		case <-midnight.C:
			w.run(ctx, "daily")
		}
	}
}

// untilTomorrow is the time to a minute past the next midnight, when the feed
// has its new picks.
func (w *Warmer) untilTomorrow() time.Duration {
	now := w.now().In(w.loc)
	y, m, d := now.Date()
	next := time.Date(y, m, d+1, 0, 1, 0, 0, w.loc)
	return next.Sub(now)
}

func (w *Warmer) run(ctx context.Context, reason string) {
	jobs := Plan(w.rooms())
	start := w.now()
	w.mu.Lock()
	w.status = Status{Enabled: true, Running: true, Reason: reason, StartedAt: start, Planned: len(jobs)}
	w.mu.Unlock()

	queue := make(chan Job)
	var wg sync.WaitGroup
	for range Workers {
		wg.Go(func() {
			for j := range queue {
				w.one(ctx, j)
			}
		})
	}
	for _, j := range jobs {
		select {
		case queue <- j:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(queue)
	wg.Wait()

	w.mu.Lock()
	w.status.Running = false
	w.status.FinishedAt = w.now()
	st := w.status
	w.mu.Unlock()
	slog.Info("cache warmed", "reason", reason, "files", st.Planned, "fetched", st.Fetched, "failed", st.Failed,
		"mb", st.Bytes>>20, "took", st.FinishedAt.Sub(start).Round(time.Second))
}

func (w *Warmer) one(ctx context.Context, j Job) {
	fetched, size, err := w.fetch.Warm(ctx, j.Media, j.Variant)
	// Files too large to cache, and those that yield no thumbnail, are what
	// they are; there is nothing to warm.
	if errors.Is(err, cache.ErrTooLarge) || errors.Is(err, library.ErrNoThumb) {
		err = nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.status.Done++
	switch {
	case err != nil && ctx.Err() == nil:
		w.status.Failed++
		w.status.Error = err.Error()
		slog.Debug("warm-up failed", "file", j.Media.Name, "variant", j.Variant, "err", err)
	case fetched:
		w.status.Fetched++
		w.status.Bytes += size
	}
}

// Plan lists what to fetch, most wanted first: the picks' thumbnails, the
// album covers, the picks themselves as the feed shows them, then the first
// screen of thumbnails of every album. Nothing is listed twice.
func Plan(rooms []Room) []Job {
	var picks []*library.Media
	seenPick := map[string]bool{}
	for _, r := range rooms {
		for _, v := range r.Viewers {
			for _, m := range r.Feed.Picks(r.Snap, v) {
				if !seenPick[m.ID] {
					seenPick[m.ID] = true
					picks = append(picks, m)
				}
			}
		}
	}

	var jobs []Job
	queued := map[Job]bool{}
	add := func(m *library.Media, variant string) {
		if j := (Job{*m, variant}); !queued[j] {
			queued[j] = true
			jobs = append(jobs, j)
		}
	}
	for _, m := range picks {
		add(m, media.Thumb)
	}
	for _, r := range rooms {
		for i := range r.Snap.Albums {
			if c := r.Snap.Media(r.Snap.Albums[i].CoverID); c != nil {
				add(c, media.Thumb)
			}
		}
	}
	for _, m := range picks {
		switch {
		case m.Kind != library.Video:
			add(m, media.View)
		case m.Size > 0 && m.Size <= maxVideo:
			add(m, media.Orig)
		}
	}
	for _, r := range rooms {
		for i := range r.Snap.Albums {
			a := &r.Snap.Albums[i]
			for j := range a.Media[:min(firstScreen, len(a.Media))] {
				add(&a.Media[j], media.Thumb)
			}
		}
	}
	return jobs
}
