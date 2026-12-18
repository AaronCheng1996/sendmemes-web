package library

import "testing"

// An album's own display wins; from a source that sends none, Order reads as
// a comic and everything else as a grid, as the bot itself decides.
func TestShownAs(t *testing.T) {
	for _, c := range []struct {
		album Album
		want  string
	}{
		{Album{Mode: "Order"}, "reader"},
		{Album{Mode: "Random"}, "grid"},
		{Album{}, "grid"},
		{Album{Mode: "Order", Display: "grid"}, "grid"},
		{Album{Mode: "Random", Display: "my-renderer"}, "my-renderer"},
	} {
		if got := c.album.ShownAs(); got != c.want {
			t.Errorf("%+v shown as %q, want %q", c.album, got, c.want)
		}
	}
}
