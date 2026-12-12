// Package progress remembers, for each account, where it left each album, so
// the app can offer to carry on from there.
//
// It is kept apart from history on purpose. The feed writes every file it
// shows to history, in no album's order, so where an album was left cannot be
// read back from it. Progress is recorded only while looking through one
// album.
//
// Like history it changes all the time, so it is held in memory and written
// out at most every half minute. Losing the last half minute in a crash costs
// a few pages of a comic.
package progress

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/atomicfile"
)

const (
	// Limit is how many albums an account's progress holds. Past it the one
	// left longest ago is forgotten.
	Limit = 300
	// saveEvery is how often changes are written out.
	saveEvery = 30 * time.Second
	format    = 1
)

// Entry is where an account left one album.
type Entry struct {
	Album string
	// Media is the file it was on. Index is that file's place in the album,
	// from 0, and Count the album's size, both as they were when it was
	// recorded: the album may have changed since.
	Media string
	Index int
	Count int
	At    time.Time
}

// Store holds every account's progress.
type Store struct {
	path string
	now  func() time.Time

	mu    sync.Mutex
	users map[string]map[string]Entry // user -> album -> entry
	dirty bool
}

// Open reads the progress kept at path. A missing file is no progress; an
// unreadable one is set aside and started afresh, since nothing in it is
// worth refusing to start over.
func Open(path string) *Store {
	s := &Store{path: path, now: time.Now, users: map[string]map[string]Entry{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("progress not read", "err", err)
		}
		return s
	}
	if err := s.decode(raw); err != nil {
		slog.Warn("progress unreadable; starting afresh", "err", err)
		_ = os.Rename(path, path+".bad")
		s.users = map[string]map[string]Entry{}
	}
	return s
}

// saved is the file's layout. Times are Unix milliseconds, so albums left a
// moment apart keep their order.
type saved struct {
	Format int                              `json:"format"`
	Users  map[string]map[string]savedEntry `json:"users"`
}

type savedEntry struct {
	Media string `json:"media"`
	Index int    `json:"index"`
	Count int    `json:"count"`
	At    int64  `json:"at"`
}

func (s *Store) decode(raw []byte) error {
	var in saved
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	if in.Format != format {
		return fmt.Errorf("format %d", in.Format)
	}
	for user, albums := range in.Users {
		out := make(map[string]Entry, len(albums))
		for album, e := range albums {
			if e.Media == "" {
				return fmt.Errorf("progress of %s in %s names no file", user, album)
			}
			out[album] = Entry{Album: album, Media: e.Media, Index: e.Index, Count: e.Count, At: time.UnixMilli(e.At)}
		}
		trim(out, "")
		s.users[user] = out
	}
	return nil
}

func (s *Store) encode() ([]byte, error) {
	out := saved{Format: format, Users: make(map[string]map[string]savedEntry, len(s.users))}
	for user, albums := range s.users {
		col := make(map[string]savedEntry, len(albums))
		for album, e := range albums {
			col[album] = savedEntry{Media: e.Media, Index: e.Index, Count: e.Count, At: e.At.UnixMilli()}
		}
		out.Users[user] = col
	}
	return json.Marshal(out)
}

// Set records that user is now at e.Media in e.Album. e.At is ignored: it is
// now.
func (s *Store) Set(user string, e Entry) {
	if e.Album == "" || e.Media == "" {
		return
	}
	e.At = s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	albums := s.users[user]
	if albums == nil {
		albums = map[string]Entry{}
		s.users[user] = albums
	}
	albums[e.Album] = e
	trim(albums, e.Album)
	s.dirty = true
}

// trim forgets the albums left longest ago until at most Limit remain,
// never keep.
func trim(albums map[string]Entry, keep string) {
	for len(albums) > Limit {
		oldest := ""
		for id, e := range albums {
			if id != keep && (oldest == "" || e.At.Before(albums[oldest].At)) {
				oldest = id
			}
		}
		delete(albums, oldest)
	}
}

// Get returns where user left album, if anywhere.
func (s *Store) Get(user, album string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.users[user][album]
	return e, ok
}

// Recent lists every album user has progress in, the most recently looked at
// first.
func (s *Store) Recent(user string) []Entry {
	s.mu.Lock()
	out := make([]Entry, 0, len(s.users[user]))
	for _, e := range s.users[user] {
		out = append(out, e)
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b Entry) int { return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Album, b.Album)) })
	return out
}

// Clear forgets where user left album: finished, or starting over.
func (s *Store) Clear(user, album string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[user][album]; ok {
		delete(s.users[user], album)
		if len(s.users[user]) == 0 {
			delete(s.users, user)
		}
		s.dirty = true
	}
}

// Forget clears all of user's progress.
func (s *Store) Forget(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[user]; ok {
		delete(s.users, user)
		s.dirty = true
	}
}

// Run writes changes out every so often, and once more when ctx ends.
func (s *Store) Run(ctx context.Context) {
	tick := time.NewTicker(saveEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := s.Save(); err != nil {
				slog.Error("progress not saved", "err", err)
			}
			return
		case <-tick.C:
			if err := s.Save(); err != nil {
				slog.Warn("progress not saved", "err", err)
			}
		}
	}
}

// Save writes the progress out if it has changed.
func (s *Store) Save() error {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	raw, err := s.encode()
	s.dirty = false
	s.mu.Unlock()
	if err == nil {
		err = atomicfile.Write(s.path, raw)
	}
	if err != nil {
		s.mu.Lock()
		s.dirty = true // try again next time
		s.mu.Unlock()
	}
	return err
}
