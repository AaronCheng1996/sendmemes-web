package library

import (
	"cmp"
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
// The order is a pure function of the date and of what the viewer had seen
// before that day, so every device of theirs sees the same picks and reloading
// the page does not reshuffle them. Within a day it is frozen: neither a sync
// nor what they look at today moves anything under someone who is scrolling.
//
// What the viewer has not seen comes first. What they have seen follows,
// longest ago first, so someone who has seen everything goes around the
// collection again instead of meeting yesterday's files.
type Feed struct {
	daily int
	loc   *time.Location
	now   func() time.Time

	mu       sync.Mutex
	rankings map[string][]ranked // round seed -> the shared order, before any viewer's history
	orders   map[string][]string // viewer + round seed -> media ids
}

// maxOrders bounds the orders kept. Recomputing one costs a few
// milliseconds and gives the same result.
const maxOrders = 64

// NewFeed creates a feed whose daily list holds daily picks. The day turns
// over at midnight in loc.
func NewFeed(daily int, loc *time.Location) *Feed {
	return &Feed{daily: daily, loc: loc, now: time.Now, rankings: map[string][]ranked{}, orders: map[string][]string{}}
}

// Viewer is whom a feed is for.
type Viewer struct {
	ID string
	// SeenBefore tells when they last looked at each file before cutoff, the
	// zero time for never. It may return nil for someone who has seen
	// nothing, and may itself be nil.
	SeenBefore func(cutoff time.Time) func(id string) time.Time
}

// FeedPage is one stretch of the feed.
type FeedPage struct {
	Date  string
	Daily int // how many items at the start of the feed are today's picks
	Items []*Media
	Next  string // cursor for the following page; "" when the library is empty
}

// Page returns up to limit items from cursor; "" starts today's feed. v may
// be nil, for the order nobody's history has touched.
func (f *Feed) Page(snap *Snapshot, cursor string, limit int, v *Viewer) FeedPage {
	date, round, offset := f.parse(cursor)
	first := f.order(snap, date, 0, v)
	page := FeedPage{Date: date, Daily: min(f.daily, len(first))}

	// Bounded, in case every id in the frozen order has since been removed.
	for empty := 0; len(page.Items) < limit && empty < 2; {
		ids := f.order(snap, date, round, v)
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

// Today is the date of the feed that starts now.
func (f *Feed) Today() string { return f.now().In(f.loc).Format(time.DateOnly) }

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
	return f.Today(), 0, 0
}

// order returns one round of a day's feed for v, computing it at most once.
func (f *Feed) order(snap *Snapshot, date string, round int, v *Viewer) []string {
	seed := date + "#" + strconv.Itoa(round)
	key := seed
	if v != nil {
		key = v.ID + "/" + seed
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if ids, ok := f.orders[key]; ok {
		return ids
	}
	ranks, ok := f.rankings[seed]
	if !ok {
		ranks = f.rank(snap, seed)
		if len(ranks) == 0 {
			return nil // not synced yet; do not freeze an empty day
		}
		if len(f.rankings) >= 16 {
			clear(f.rankings)
		}
		f.rankings[seed] = ranks
	}
	if v != nil && v.SeenBefore != nil {
		if seen := v.SeenBefore(f.dayStart(date)); seen != nil {
			ranks = unseenFirst(ranks, seen)
		}
	}
	ids := f.arrange(ranks, round == 0)
	if len(f.orders) >= maxOrders {
		clear(f.orders)
	}
	f.orders[key] = ids
	return ids
}

// dayStart is the midnight that begins date.
func (f *Feed) dayStart(date string) time.Time {
	d, err := time.ParseInLocation(time.DateOnly, date, f.loc)
	if err != nil {
		return f.now()
	}
	return d
}

// ranked is one file in a day's shared order.
type ranked struct {
	id, album string
	key       float64 // ascending: earlier in the feed
}

// rank shuffles the whole library for one round, favoring some albums.
func (f *Feed) rank(snap *Snapshot, seed string) []ranked {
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
			all = append(all, ranked{m.ID, m.AlbumID, -math.Log(unit(seed, m.ID)) / w})
		}
	}
	slices.SortFunc(all, func(x, y ranked) int { return cmp.Or(cmp.Compare(x.key, y.key), strings.Compare(x.id, y.id)) })
	return all
}

// unseenFirst moves what has been seen behind everything else, the files seen
// longest ago first. Within each part the shared order holds.
func unseenFirst(all []ranked, seen func(id string) time.Time) []ranked {
	type stale struct {
		ranked
		at time.Time
	}
	fresh := make([]ranked, 0, len(all))
	var old []stale
	for _, r := range all {
		if at := seen(r.id); at.IsZero() {
			fresh = append(fresh, r)
		} else {
			old = append(old, stale{r, at})
		}
	}
	slices.SortStableFunc(old, func(a, b stale) int { return a.at.Compare(b.at) })
	for _, s := range old {
		fresh = append(fresh, s.ranked)
	}
	return fresh
}

// arrange turns a ranking into the feed's order, starting with the day's picks
// when withDaily is set.
func (f *Feed) arrange(all []ranked, withDaily bool) []string {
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
			if !used[r.album] {
				used[r.album], picked[r.id] = true, true
				ids = append(ids, r.id)
			}
		}
		for _, r := range all { // fewer albums than picks
			if len(ids) == f.daily {
				break
			}
			if !picked[r.id] {
				picked[r.id] = true
				ids = append(ids, r.id)
			}
		}
	}
	for _, r := range all {
		if !picked[r.id] {
			ids = append(ids, r.id)
		}
	}
	return ids
}

// Picks lists the day's picks for v (nil for nobody in particular), as they
// stand in snap.
func (f *Feed) Picks(snap *Snapshot, v *Viewer) []*Media {
	ids := f.order(snap, f.Today(), 0, v)
	out := make([]*Media, 0, f.daily)
	for _, id := range ids[:min(f.daily, len(ids))] {
		if m := snap.Media(id); m != nil {
			out = append(out, m)
		}
	}
	return out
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
