package library

import (
	"testing"
	"time"
)

func TestDiffFindsNewAlbumsAndFiles(t *testing.T) {
	at := time.Now()
	prev := newSnapshot("t", at, []Album{
		{ID: "1", Media: []Media{{ID: "a"}, {ID: "b"}}},
		{ID: "2", Media: []Media{{ID: "c"}}},
	})
	next := newSnapshot("t", at, []Album{
		{ID: "1", Media: []Media{{ID: "a"}, {ID: "b"}, {ID: "d"}, {ID: "e"}}},
		{ID: "2", Media: []Media{{ID: "c"}}},
		{ID: "3", Media: []Media{{ID: "f"}}},
	})
	got := Diff(prev, next)
	if len(got) != 2 {
		t.Fatalf("%d changes", len(got))
	}
	if c := got[0]; c.Album.ID != "1" || c.New || len(c.Media) != 2 || c.Media[0].ID != "d" || c.Media[1].ID != "e" {
		t.Errorf("album 1: %+v", c)
	}
	if c := got[1]; c.Album.ID != "3" || !c.New || len(c.Media) != 1 {
		t.Errorf("album 3: %+v", c)
	}
	if len(Diff(next, prev)) != 0 {
		t.Error("removals count as changes")
	}
	if len(Diff(nil, prev)) != 2 {
		t.Error("from nothing, everything is new")
	}
}

func TestChanged(t *testing.T) {
	at := time.Now()
	albums := func(cover string, updated time.Time) []Album {
		return []Album{{ID: "1", CoverID: cover, UpdatedAt: updated, Media: []Media{{ID: "a"}, {ID: "b"}}}}
	}
	base := newSnapshot("t", at, albums("a", at))
	if Changed(base, newSnapshot("t", at.Add(time.Hour), albums("a", at))) {
		t.Error("a sync that found the same library changed it")
	}
	if !Changed(base, newSnapshot("t", at, albums("b", at))) {
		t.Error("a new cover is no change")
	}
	if !Changed(base, newSnapshot("t", at, albums("a", at.Add(time.Minute)))) {
		t.Error("an updated album is no change")
	}
	if !Changed(nil, base) {
		t.Error("the first library is no change")
	}
}
