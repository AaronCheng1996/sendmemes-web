package bot

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

// DefaultEventPoll is how often the bot's event feed is read unless
// SetEventPoll says otherwise.
const DefaultEventPoll = 30 * time.Second

// SetEventPoll sets how often Watch reads the bot's event feed; zero or less
// turns watching off, leaving only the scheduled syncs.
func (s *Source) SetEventPoll(every time.Duration) { s.poll = every }

// Watch reads the bot's viewer event feed every poll interval and calls
// changed when it holds anything new: an album added, renamed, edited or
// given files. That is a cheap request, where a sync lists the whole library,
// so a change shows up within the poll interval instead of SYNC_INTERVAL.
//
// The first read only finds where the feed stands: whatever happened before
// is in the library already, or will be once the first sync is done. A bot
// too old to have the feed answers 404, and then Watch returns.
func (s *Source) Watch(ctx context.Context, changed func()) {
	if s.poll <= 0 {
		return
	}
	cursor := int64(-1) // not read yet
	failures := 0
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		latest, news, err := s.pollEvents(ctx, cursor)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, library.ErrNotFound):
			slog.Info("the bot has no event feed; changes arrive with the scheduled sync")
			return
		case err != nil:
			// Said once, then now and then: an unreachable bot already fails
			// every sync, which says so loudly enough.
			failures++
			if failures == 1 || failures%20 == 0 {
				slog.Warn("reading the bot's event feed failed", "err", err, "failures", failures)
			}
		default:
			failures = 0
			if cursor >= 0 && news {
				changed()
			}
			cursor = latest
		}
		timer.Reset(s.poll)
	}
}

// pollEvents asks whether anything the viewer shows happened after the event
// id after, and returns the newest event id overall to ask from next time.
// Only whether there is news matters, since a sync reads everything anyway,
// so one event is all it fetches.
func (s *Source) pollEvents(ctx context.Context, after int64) (latest int64, news bool, err error) {
	var page struct {
		Items    []json.RawMessage `json:"items"`
		LatestID int64             `json:"latest_id"`
	}
	path := "/v1/viewer/events?limit=1&after=" + strconv.FormatInt(max(after, 0), 10)
	if err = s.getJSON(ctx, path, &page); err != nil {
		return after, false, err
	}
	// A feed that went backwards belongs to a bot whose database was
	// replaced: nothing we knew of it holds, so treat that as news too.
	news = len(page.Items) > 0 || page.LatestID < after
	return page.LatestID, news, nil
}
