package httpapi

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

const (
	// searchLimit is how many hits are asked of the source: one page of the
	// bot's, its largest.
	searchLimit = 200
	// maxQuery is the longest search, in characters. Nobody types more, and
	// the query travels on to the bot in a URL.
	maxQuery = 100
)

// hitJSON is a picture found by the text in it.
type hitJSON struct {
	mediaJSON
	Text string `json:"text"`
}

// search finds pictures in one room by the text in them, the newest first.
//
// The source searches the whole library, so each hit is looked up in the
// room, and one that is not there is left out: it is in the other room, or
// has not been synced yet. That is what keeps NSFW pictures out of the
// regular room, and out of reach of anyone who may not see them.
func (s *Server) search(w http.ResponseWriter, r *http.Request, u account.User) {
	rm, ok := s.room(w, r, u)
	if !ok {
		return
	}
	searcher, ok := s.Source.(library.Searcher)
	if !ok {
		fail(w, http.StatusNotFound, "text search is not available")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > maxQuery {
		fail(w, http.StatusBadRequest, "invalid request")
		return
	}
	items := []hitJSON{}
	if q == "" {
		reply(w, map[string]any{"items": items, "more": false})
		return
	}
	hits, more, err := searcher.SearchText(r.Context(), q, searchLimit)
	if err != nil {
		if r.Context().Err() == nil { // not just the app moving on to a longer query
			slog.Warn("text search failed", "err", err)
			fail(w, http.StatusBadGateway, "search failed")
		}
		return
	}
	for _, h := range hits {
		if m := rm.snap.Media(h.MediaID); m != nil {
			items = append(items, hitJSON{toMedia(rm.snap, m), h.Text})
		}
	}
	// More says the source found more than it was asked for, which is only
	// worth knowing when every hit made it through: if some were left out,
	// it would be telling that there is something here it does not show.
	reply(w, map[string]any{"items": items, "more": more && len(items) == len(hits)})
}
