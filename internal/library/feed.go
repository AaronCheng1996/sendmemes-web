package library

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Feed orders the library for the home page: a short list picked for the day,
// then everything else shuffled, then around again.
//
// The order is a pure function of the date, so every device sees the same
// picks and reloading the page does not reshuffle them. Within a day it is
// frozen: a sync does not move anything under someone who is scrolling.
type Feed struct {
	daily int
	loc   *time.Location
	now   func() time.Time

	mu     sync.Mutex
	orders map[string][]string // round seed -> media ids
}

// NewFeed creates a feed whose daily list holds daily picks. The day turns
// over at midnight in loc.
func NewFeed(daily int, loc *time.Location) *Feed {
	return &Feed{daily: daily, loc: loc, now: time.Now, orders: map[string][]string{}}
}

// FeedPage is one stretch of the feed.
type FeedPage struct {
	Date  string
	Daily int // how many items at the start of the feed are today's picks
	Items []*Media
	Next  string // cursor for the following page; "" when the library is empty
}

// Page returns up to limit items from cursor; "" starts today's feed.
func (f *Feed) Page(snap *Snapshot, cursor string, limit int) FeedPage {
	date, round, offset := f.parse(cursor)
	first := f.order(snap, date, 0)
	page := FeedPage{Date: date, Daily: min(f.daily, len(first))}

	// Bounded, in case every id in the frozen order has since been removed.
	for empty := 0; len(page.Items) < limit && empty < 2; {
		ids := f.order(snap, date, round)
		if offset >= len(ids) {
			round, offset = round+1, 0
			empty++
			continue
		}
		if m := snap.Media(ids[offset]); m != nil {
			page.Items = append(page.Items, m)
			empty = 0
		}
		offset++
	}
	if len(page.Items) > 0 {
		page.Next = fmt.Sprintf("%s.%d.%d", date, round, offset)
	}
	return page
}

func (f *Feed) parse(cursor string) (date string, round, offset int) {
	parts := strings.Split(cursor, ".")
	if len(parts) == 3 {
		_, derr := time.Parse(time.DateOnly, parts[0])
		r, rerr := strconv.Atoi(parts[1])
		o, oerr := strconv.Atoi(parts[2])
		if derr == nil && rerr == nil && oerr == nil && r >= 0 && r < 1000 && o >= 0 {
			return parts[0], r, o
		}
	}
	return f.now().In(f.loc).Format(time.DateOnly), 0, 0
}

// order returns one round of a day's feed, computing it at most once.
func (f *Feed) order(snap *Snapshot, date string, round int) []string {
	seed := date + "#" + strconv.Itoa(round)
	f.mu.Lock()
	defer f.mu.Unlock()
	if ids, ok := f.orders[seed]; ok {
		return ids
	}
	ids := f.compute(snap, seed, round == 0)
	if len(ids) == 0 {
		return nil // not synced yet; do not freeze an empty day
	}
	if len(f.orders) >= 16 {
		clear(f.orders)
	}
	f.orders[seed] = ids
	return ids
}

func (f *Feed) compute(snap *Snapshot, seed string, withDaily bool) []string {
	type ranked struct {
		m   *Media
		key float64
	}
	now := f.now()
	var all []ranked
	for i := range snap.Albums {
		a := &snap.Albums[i]
		w := weight(a, now)
		for j := range a.Media {
			m := &a.Media[j]
			if !playable(m.Name) {
				continue
			}
			// Weighted shuffle (Efraimidis-Spirakis): ascending -ln(u)/w puts
			// heavier items earlier on average, and is stable per seed + id.
			all = append(all, ranked{m, -math.Log(unit(seed, m.ID)) / w})
		}
	}
	slices.SortFunc(all, func(x, y ranked) int {
		if x.key < y.key {
			return -1
		}
		return 1
	})

	// Today's picks take one file per album, so a day is a tour of the
	// collection instead of whichever album is biggest.
	ids := make([]string, 0, len(all))
	picked := map[string]bool{}
	if withDaily {
		used := map[string]bool{}
		for _, r := range all {
			if len(ids) == f.daily {
				break
			}
			if !used[r.m.AlbumID] {
				used[r.m.AlbumID], picked[r.m.ID] = true, true
				ids = append(ids, r.m.ID)
			}
		}
		for _, r := range all { // fewer albums than picks
			if len(ids) == f.daily {
				break
			}
			if !picked[r.m.ID] {
				picked[r.m.ID] = true
				ids = append(ids, r.m.ID)
			}
		}
	}
	for _, r := range all {
		if !picked[r.m.ID] {
			ids = append(ids, r.m.ID)
		}
	}
	return ids
}

// weight is how strongly the feed favors an album's files: more for recently
// updated and liked albums, less per file the larger the album is.
func weight(a *Album, now time.Time) float64 {
	w := (1 + math.Log1p(float64(max(a.Likes, 0)))) / math.Sqrt(float64(len(a.Media)))
	if now.Sub(a.UpdatedAt) < 7*24*time.Hour {
		w *= 3
	}
	return w
}

// unit hashes seed and id to a number in (0, 1].
func unit(seed, id string) float64 {
	sum := sha256.Sum256([]byte(seed + "/" + id))
	return (float64(binary.BigEndian.Uint64(sum[:8])>>11) + 1) / (1 << 53)
}

// playable reports whether browsers can show the file. Containers they cannot
// decode stay in their album but would be a dead slide in the feed.
func playable(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mkv", ".avi":
		return false
	}
	return true
}
