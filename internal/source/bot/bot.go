// Package bot reads the library from sendmemes-discord-bot's read-only viewer
// API (/v1/viewer). The bot stays the only thing that talks to pCloud; this
// side only ever holds the viewer key, which can read and nothing else.
package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

const (
	pageSize = 200 // the bot's own maximum
	// maxThumb is the largest response accepted as a thumbnail. The bot's local
	// media source has no resizer and answers with the original, which we
	// would rather shrink ourselves.
	maxThumb = 256 << 10
)

// Source is a running bot.
type Source struct {
	base string
	key  string
	http *http.Client
	poll time.Duration // how often Watch reads the event feed; 0 is never

	mu    sync.Mutex
	links map[string]links // by media id
}

// links are the bot's signed, expiring URLs for one file.
type links struct {
	thumb, orig string
	expires     time.Time
}

// New creates a source for the bot at baseURL.
func New(baseURL, viewerKey string) *Source {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 60 * time.Second
	t.MaxIdleConnsPerHost = 16
	return &Source{
		base: strings.TrimRight(baseURL, "/"), key: viewerKey,
		http: &http.Client{Transport: t}, links: map[string]links{},
		poll: DefaultEventPoll,
	}
}

func (s *Source) Name() string { return "bot" }

type albumDTO struct {
	ID         int             `json:"id"`
	Name       string          `json:"name"`
	Path       string          `json:"path"`
	Mode       string          `json:"mode"`
	Display    string          `json:"display"`
	Attributes json.RawMessage `json:"attributes"`
	MediaCount int             `json:"media_count"`
	Likes      int             `json:"likes"`
	UpdatedAt  time.Time       `json:"updated_at"`
	CoverURL   string          `json:"cover_url"`
	NSFW       *bool           `json:"nsfw"`
	// FilesUpdatedAt is absent from a bot too old to keep sidecar files.
	FilesUpdatedAt *time.Time     `json:"files_updated_at"`
	Files          []library.File `json:"files"`
	Media          []struct {
		ID       int    `json:"id"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		ThumbURL string `json:"thumb_url"`
		URL      string `json:"url"`
	} `json:"media"`
}

// Load lists every album, and the files of those that changed since prev.
func (s *Source) Load(ctx context.Context, prev *library.Snapshot) ([]library.Album, error) {
	var listed []albumDTO
	for {
		var page struct {
			Items []albumDTO `json:"items"`
			Total int        `json:"total"`
		}
		if err := s.getJSON(ctx, fmt.Sprintf("/v1/viewer/albums?sort=name&limit=%d&offset=%d", pageSize, len(listed)), &page); err != nil {
			return nil, err
		}
		listed = append(listed, page.Items...)
		if len(page.Items) == 0 || len(listed) >= page.Total {
			break
		}
	}

	out := make([]library.Album, 0, len(listed))
	for _, d := range listed {
		if d.MediaCount == 0 {
			continue
		}
		a := library.Album{
			ID: strconv.Itoa(d.ID), Name: d.Name, Path: d.Path, Mode: d.Mode,
			Display: d.Display, Attributes: d.Attributes,
			Likes: d.Likes, UpdatedAt: d.UpdatedAt, CoverID: mediaIDFromURL(d.CoverURL),
			// A bot too old to say leaves us to assume the worst: the mistake
			// to avoid is showing it.
			NSFW: d.NSFW == nil || *d.NSFW,
		}
		if d.FilesUpdatedAt != nil {
			a.FilesUpdatedAt = *d.FilesUpdatedAt
		}
		if old := prev.Album(a.ID); old != nil && len(old.Media) == d.MediaCount && old.UpdatedAt.Equal(d.UpdatedAt) &&
			old.FilesUpdatedAt.Equal(a.FilesUpdatedAt) {
			a.Media, a.Files = old.Media, old.Files
		} else {
			detail, err := s.loadAlbum(ctx, a.ID)
			if errors.Is(err, library.ErrNotFound) {
				continue // removed while we were listing
			}
			if err != nil {
				return nil, err
			}
			a.Media, a.Files = detail.media, detail.files
		}
		if a.CoverID == "" && len(a.Media) > 0 {
			a.CoverID = a.Media[0].ID // the bot found no still, so this is a video
		}
		out = append(out, a)
	}
	return out, nil
}

// albumDetail is what loadAlbum reads of one album.
type albumDetail struct {
	media []library.Media
	files []library.File
}

// loadAlbum lists an album's media and sidecar files, remembering the
// media's signed URLs.
func (s *Source) loadAlbum(ctx context.Context, albumID string) (albumDetail, error) {
	var d albumDTO
	if err := s.getJSON(ctx, "/v1/viewer/albums/"+url.PathEscape(albumID), &d); err != nil {
		return albumDetail{}, err
	}
	media := make([]library.Media, 0, len(d.Media))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range d.Media {
		id := strconv.Itoa(m.ID)
		media = append(media, library.Media{
			ID: id, AlbumID: albumID, Kind: m.Kind, Name: m.Name, Size: m.Size, Version: strconv.FormatInt(m.Size, 36),
		})
		s.links[id] = links{thumb: m.ThumbURL, orig: m.URL, expires: expiry(m.URL)}
	}
	return albumDetail{media: media, files: d.Files}, nil
}

// Annotations lists what annotation workers found on an album's files. A
// bot too old to have them has none.
func (s *Source) Annotations(ctx context.Context, albumID, kind string) ([]library.Annotation, error) {
	var page struct {
		Items []struct {
			ImageID int             `json:"image_id"`
			Kind    string          `json:"kind"`
			Data    json.RawMessage `json:"data"`
			Text    string          `json:"text"`
		} `json:"items"`
	}
	path := "/v1/viewer/albums/" + url.PathEscape(albumID) + "/annotations?" + url.Values{"kind": {kind}}.Encode()
	if err := s.getJSON(ctx, path, &page); err != nil {
		if errors.Is(err, library.ErrNotFound) {
			return []library.Annotation{}, nil
		}
		return nil, err
	}
	out := make([]library.Annotation, 0, len(page.Items))
	for _, it := range page.Items {
		out = append(out, library.Annotation{MediaID: strconv.Itoa(it.ImageID), Kind: it.Kind, Data: it.Data, Text: it.Text})
	}
	return out, nil
}

// maxFileBytes bounds a sidecar file read from the bot, which keeps none
// larger than 64 KiB.
const maxFileBytes = 1 << 20

// ReadFile reads one of an album's sidecar files from the bot.
func (s *Source) ReadFile(ctx context.Context, albumID, name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := s.do(ctx, http.MethodGet, "/v1/viewer/albums/"+url.PathEscape(albumID)+"/files/"+url.PathEscape(name), "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFileBytes))
	if err != nil {
		return nil, fmt.Errorf("bot album file: %w", err)
	}
	return body, nil
}

// OpenFile streams one of an album's sidecar files from the bot, as stored,
// forwarding byteRange. A bot too old to stream them answers not found.
func (s *Source) OpenFile(ctx context.Context, albumID, name, byteRange string) (*library.Stream, error) {
	resp, err := s.do(ctx, http.MethodGet,
		"/v1/viewer/albums/"+url.PathEscape(albumID)+"/files/"+url.PathEscape(name)+"/raw", byteRange)
	if err != nil {
		return nil, err
	}
	return &library.Stream{
		Body: resp.Body, Size: resp.ContentLength, ContentType: resp.Header.Get("Content-Type"),
		Status: resp.StatusCode, ContentRange: resp.Header.Get("Content-Range"),
	}, nil
}

// Open streams a file through the bot.
func (s *Source) Open(ctx context.Context, m library.Media, v library.Variant, byteRange string) (*library.Stream, error) {
	st, err := s.open(ctx, m, v, byteRange, false)
	if errors.Is(err, errForbidden) { // signed with a key that has since rotated
		st, err = s.open(ctx, m, v, byteRange, true)
	}
	if v != library.Thumb {
		return st, err
	}
	// Whatever is wrong with a thumbnail, the original may still do.
	if err != nil {
		return nil, library.ErrNoThumb
	}
	defer st.Body.Close()
	if !strings.HasPrefix(st.ContentType, "image/") {
		return nil, library.ErrNoThumb
	}
	body, err := io.ReadAll(io.LimitReader(st.Body, maxThumb+1))
	if err != nil || len(body) > maxThumb {
		return nil, library.ErrNoThumb
	}
	st.Body, st.Size = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	return st, nil
}

var errForbidden = errors.New("bot refused the request")

func (s *Source) open(ctx context.Context, m library.Media, v library.Variant, byteRange string, fresh bool) (*library.Stream, error) {
	s.mu.Lock()
	l, ok := s.links[m.ID]
	s.mu.Unlock()
	if fresh || !ok || time.Until(l.expires) < time.Minute {
		if _, err := s.loadAlbum(ctx, m.AlbumID); err != nil {
			return nil, err
		}
		s.mu.Lock()
		l, ok = s.links[m.ID]
		s.mu.Unlock()
		if !ok {
			return nil, library.ErrNotFound
		}
	}
	target := l.orig
	if v == library.Thumb {
		target = l.thumb
	}
	resp, err := s.do(ctx, http.MethodGet, target, byteRange)
	if err != nil {
		return nil, err
	}
	return &library.Stream{
		Body: resp.Body, Size: resp.ContentLength, ContentType: resp.Header.Get("Content-Type"),
		Status: resp.StatusCode, ContentRange: resp.Header.Get("Content-Range"),
	}, nil
}

// Like raises the album's rating, as a Discord reaction would.
func (s *Source) Like(ctx context.Context, albumID string) error {
	resp, err := s.do(ctx, http.MethodPost, "/v1/viewer/albums/"+url.PathEscape(albumID)+"/like", "")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// SearchText finds pictures by the text the bot has read off them. The bot
// does the matching, ignoring case, spacing and full-width forms, and finding
// Simplified Chinese text by its Traditional form, so q goes as it was typed.
func (s *Source) SearchText(ctx context.Context, q string, limit int) ([]library.TextHit, bool, error) {
	var page struct {
		Items []struct {
			ID   int    `json:"id"`
			Text string `json:"text"`
		} `json:"items"`
		Total int `json:"total"`
	}
	query := url.Values{"q": {q}, "offset": {"0"}, "limit": {strconv.Itoa(min(max(limit, 1), pageSize))}}
	// Errors name the route only, so what people search for stays out of the log.
	if err := s.getJSON(ctx, "/v1/viewer/search?"+query.Encode(), &page); err != nil {
		return nil, false, err
	}
	hits := make([]library.TextHit, 0, len(page.Items))
	for _, it := range page.Items {
		hits = append(hits, library.TextHit{MediaID: strconv.Itoa(it.ID), Text: it.Text})
	}
	return hits, page.Total > len(page.Items), nil
}

func (s *Source) getJSON(ctx context.Context, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := s.do(ctx, http.MethodGet, path, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
		route, _, _ := strings.Cut(path, "?")
		return fmt.Errorf("bot %s: %w", route, err)
	}
	return nil
}

// do sends a request to the bot, turning any error status into an error.
func (s *Source) do(ctx context.Context, method, path, byteRange string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Viewer-Key", s.key)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	// Paths carry signatures, so errors name the route without its query.
	route, _, _ := strings.Cut(path, "?")
	resp, err := s.http.Do(req)
	if err != nil {
		if u := (*url.Error)(nil); errors.As(err, &u) {
			err = u.Err // the rest of it is the full URL
		}
		return nil, fmt.Errorf("bot unreachable (%s): %w", route, err)
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, fmt.Errorf("bot %s: %w", route, library.ErrNotFound)
	case http.StatusRequestedRangeNotSatisfiable:
		return nil, fmt.Errorf("bot %s: %w", route, library.ErrRange)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("bot %s: %w (%d; check BOT_VIEWER_KEY)", route, errForbidden, resp.StatusCode)
	default:
		return nil, fmt.Errorf("bot %s: status %d", route, resp.StatusCode)
	}
}

// mediaIDFromURL reads the id out of /v1/viewer/media/<id>/<variant>?...
func mediaIDFromURL(raw string) string {
	_, rest, ok := strings.Cut(raw, "/media/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "/")
	return id
}

// expiry reads a signed URL's exp parameter.
func expiry(raw string) time.Time {
	u, err := url.Parse(raw)
	if err != nil {
		return time.Time{}
	}
	exp, _ := strconv.ParseInt(u.Query().Get("exp"), 10, 64)
	return time.Unix(exp, 0)
}
