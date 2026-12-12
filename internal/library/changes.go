package library

// Change is what a sync brought to one album.
type Change struct {
	Album *Album // as it is now
	// New is set when the album itself did not exist before.
	New bool
	// Media are the files that did not exist before, in the album's order.
	Media []*Media
}

// Diff lists what next has that prev did not: new albums, and new files in
// the albums that were already there. Albums and files that went away are
// not changes in this sense. prev may be nil.
func Diff(prev, next *Snapshot) []Change {
	var out []Change
	for i := range next.Albums {
		a := &next.Albums[i]
		c := Change{Album: a, New: prev.Album(a.ID) == nil}
		for j := range a.Media {
			if m := &a.Media[j]; prev.Media(m.ID) == nil {
				c.Media = append(c.Media, m)
			}
		}
		if c.New || len(c.Media) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// Changed reports whether next differs from prev in anything worth fetching
// ahead for: albums come or gone, files added or removed, covers changed.
func Changed(prev, next *Snapshot) bool {
	if prev == nil || len(prev.Albums) != len(next.Albums) || prev.MediaCount() != next.MediaCount() {
		return true
	}
	for i := range next.Albums {
		a := &next.Albums[i]
		old := prev.Album(a.ID)
		if old == nil || old.CoverID != a.CoverID || len(old.Media) != len(a.Media) || !old.UpdatedAt.Equal(a.UpdatedAt) {
			return true
		}
	}
	return false
}
