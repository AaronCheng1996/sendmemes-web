// Package history remembers, for each account, the files it has recently
// looked at. The feed uses it to show what someone has not seen yet, and the
// app to list what they saw last.
//
// It is kept apart from the accounts file because it changes all the time:
// it is held in memory and written out at most every half minute. Losing the
// last half minute in a crash costs nothing but a few repeats.
package history

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/atomicfile"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

const (
	// Limit is how many files an account's history holds. Past it the
	// oldest are forgotten, and so count as unseen again.
	Limit = 8000
	// saveEvery is how often changes are written out.
	saveEvery = 30 * time.Second
	format    = 1
)

// Entry is one file in a history.
type Entry struct {
	ID string
	// At is when it was last looked at. Before is the last time before the
	// day of At, or zero: a file seen yesterday and again today still counts
	// as seen when today's feed is put together.
	At, Before time.Time
}

// list is one account's history, most recent first.
type list struct {
	entries []Entry
	index   map[string]int // id -> position in entries; rebuilt lazily
}

func (l *list) find(id string) (int, bool) {
	if l.index == nil {
		l.index = make(map[string]int, len(l.entries))
		for i, e := range l.entries {
			l.index[e.ID] = i
		}
	}
	i, ok := l.index[id]
	return i, ok
}

// Store holds every account's history.
type Store struct {
	path string
	loc  *time.Location // where days begin and end
	now  func() time.Time

	mu    sync.Mutex
	users map[string]*list
	dirty bool
}

// Open reads the histories at path. A missing file is an empty history; an
// unreadable one is set aside and started afresh, since nothing in it is
// worth refusing to start over.
func Open(path string, loc *time.Location) *Store {
	s := &Store{path: path, loc: loc, now: time.Now, users: map[string]*list{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("history not read", "err", err)
		}
		return s
	}
	if err := s.decode(raw); err != nil {
		slog.Warn("history unreadable; starting afresh", "err", err)
		_ = os.Rename(path, path+".bad")
		s.users = map[string]*list{}
	}
	return s
}

// saved is the file's layout: per account, three columns, most recent first.
// Times are Unix seconds, zero for none.
type saved struct {
	Format int                  `json:"format"`
	Users  map[string]savedList `json:"users"`
}

type savedList struct {
	IDs    []string `json:"ids"`
	At     []int64  `json:"at"`
	Before []int64  `json:"before"`
}

func (s *Store) decode(raw []byte) error {
	var in saved
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	if in.Format != format {
		return fmt.Errorf("format %d", in.Format)
	}
	unix := func(n int64) time.Time {
		if n == 0 {
			return time.Time{}
		}
		return time.Unix(n, 0)
	}
	for user, l := range in.Users {
		if len(l.At) != len(l.IDs) || len(l.Before) != len(l.IDs) {
			return fmt.Errorf("history of %s has uneven columns", user)
		}
		out := &list{entries: make([]Entry, 0, len(l.IDs))}
		for i, id := range l.IDs {
			out.entries = append(out.entries, Entry{ID: id, At: unix(l.At[i]), Before: unix(l.Before[i])})
		}
		s.users[user] = out
	}
	return nil
}

func (s *Store) encode() ([]byte, error) {
	out := saved{Format: format, Users: make(map[string]savedList, len(s.users))}
	unix := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.Unix()
	}
	for user, l := range s.users {
		col := savedList{IDs: make([]string, len(l.entries)), At: make([]int64, len(l.entries)), Before: make([]int64, len(l.entries))}
		for i, e := range l.entries {
			col.IDs[i], col.At[i], col.Before[i] = e.ID, unix(e.At), unix(e.Before)
		}
		out.Users[user] = col
	}
	return json.Marshal(out)
}

// Add records that user has just looked at ids.
func (s *Store) Add(user string, ids []string) {
	if len(ids) == 0 {
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.users[user]
	if l == nil {
		l = &list{}
		s.users[user] = l
	}
	fresh := make([]Entry, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range slices.Backward(ids) { // the last one given is the most recent
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		e := Entry{ID: id, At: now}
		if i, ok := l.find(id); ok {
			old := l.entries[i]
			e.Before = old.Before
			if !s.sameDay(old.At, now) {
				e.Before = old.At
			}
		}
		fresh = append(fresh, e)
	}
	kept := slices.DeleteFunc(l.entries, func(e Entry) bool { return seen[e.ID] })
	l.entries = append(fresh, kept...)
	if len(l.entries) > Limit {
		l.entries = slices.Clip(l.entries[:Limit])
	}
	l.index = nil
	s.dirty = true
}

func (s *Store) sameDay(a, b time.Time) bool {
	ay, am, ad := a.In(s.loc).Date()
	by, bm, bd := b.In(s.loc).Date()
	return ay == by && am == bm && ad == bd
}

// SeenBefore returns a lookup of when user last looked at a file before
// cutoff, the zero time for never. It is a snapshot: later views do not
// change what it answers.
func (s *Store) SeenBefore(user string, cutoff time.Time) func(id string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.users[user]
	if l == nil {
		return nil
	}
	seen := make(map[string]time.Time, len(l.entries))
	for _, e := range l.entries {
		switch {
		case e.At.Before(cutoff):
			seen[e.ID] = e.At
		case !e.Before.IsZero() && e.Before.Before(cutoff):
			seen[e.ID] = e.Before
		}
	}
	if len(seen) == 0 {
		return nil
	}
	return func(id string) time.Time { return seen[id] }
}

// Viewer is user as the feed sees them: someone who would rather meet what
// they have not seen yet.
func (s *Store) Viewer(user string) *library.Viewer {
	return &library.Viewer{ID: user, SeenBefore: func(cutoff time.Time) func(string) time.Time {
		return s.SeenBefore(user, cutoff)
	}}
}

// Recent lists user's history, most recent first, keeping only the entries
// keep accepts.
func (s *Store) Recent(user string, keep func(id string) bool) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.users[user]
	if l == nil {
		return nil
	}
	var out []Entry
	for _, e := range l.entries {
		if keep(e.ID) {
			out = append(out, e)
		}
	}
	return out
}

// Forget clears user's history.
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
				slog.Error("history not saved", "err", err)
			}
			return
		case <-tick.C:
			if err := s.Save(); err != nil {
				slog.Warn("history not saved", "err", err)
			}
		}
	}
}

// Save writes the histories out if they have changed.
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
