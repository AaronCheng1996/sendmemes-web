// Package library holds the catalog of albums: what exists, not the bytes.
//
// The whole catalog lives in memory, so browsing, searching and the daily feed
// never wait on the source. Only opening a file that is not cached does.
package library

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/atomicfile"
)

// Media kinds.
const (
	Image = "image"
	Video = "video"
)

// Media is one file.
type Media struct {
	ID      string `json:"id"`
	AlbumID string `json:"album_id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	// Version changes when the file's content does. It is part of every media
	// URL, which is what makes it safe for browsers to cache them forever.
	Version string `json:"v"`
	// Ref is the source's own locator for the file, if its ID is not enough.
	Ref string `json:"ref,omitempty"`
}

// Album is a folder of media.
type Album struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"` // folder path, the album's own name included
	Mode string `json:"mode"` // the bot's send mode
	// Display is how to show the album: "grid", "reader", or the id of a
	// renderer a plugin registers. Empty from a source that does not say;
	// ShownAs then decides.
	Display string `json:"display,omitempty"`
	// Attributes is the album's free-form settings for renderers and plugins,
	// a JSON object passed through as the bot gave it.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	Likes      int             `json:"likes"`
	UpdatedAt  time.Time       `json:"updated_at"`
	CoverID    string          `json:"cover_id"`
	NSFW       bool            `json:"nsfw"`
	Media      []Media         `json:"media"`
	// Files are the album's sidecar files: what its folder holds besides
	// pictures and videos (an album.json, say), for plugins to read.
	Files []File `json:"files,omitempty"`
	// FilesUpdatedAt is when the source last changed Files; a source compares
	// it to tell whether to fetch them again.
	FilesUpdatedAt time.Time `json:"files_updated_at,omitzero"`
}

// File is one of an album's sidecar files.
type File struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updated_at"`
	// HasContent says whether the source keeps the file's text, so that
	// FileReader can read it.
	HasContent bool `json:"has_content"`
	// Error says why it does not, or why the source could not apply it.
	Error string `json:"error,omitempty"`
}

// Version names this version of the file's content as far as the source
// says: its size and when it last changed.
func (f *File) Version() string {
	return strconv.FormatInt(f.Size, 36) + "-" + strconv.FormatInt(f.UpdatedAt.UnixNano(), 36)
}

// File returns the album's sidecar file of that name, or nil.
func (a *Album) File(name string) *File {
	for i := range a.Files {
		if a.Files[i].Name == name {
			return &a.Files[i]
		}
	}
	return nil
}

// ShownAs is how to show the album: its own display, or, from a source too
// old to send one, the rule the bot applies itself (Order reads as a comic).
func (a *Album) ShownAs() string {
	if a.Display != "" {
		return a.Display
	}
	if a.Mode == "Order" {
		return "reader"
	}
	return "grid"
}

// Folder is the path of the folder holding the album.
func (a *Album) Folder() string {
	i := strings.LastIndexByte(a.Path, '/')
	if i < 0 {
		return ""
	}
	return a.Path[:i]
}

// Variant selects which rendition of a file to open.
type Variant string

const (
	Original Variant = "orig"
	Thumb    Variant = "thumb"
)

var (
	// ErrNotFound means the file or album does not exist.
	ErrNotFound = errors.New("not found")
	// ErrNoThumb means the source cannot make a thumbnail of this file.
	ErrNoThumb = errors.New("no thumbnail")
	// ErrRange means the byte range asked for lies outside the file.
	ErrRange = errors.New("range not satisfiable")
)

// Stream is an open file. Status and ContentRange matter only when a byte
// range was asked for.
type Stream struct {
	Body         io.ReadCloser
	Size         int64 // -1 when unknown
	ContentType  string
	Status       int
	ContentRange string
}

// Source is where the library comes from.
type Source interface {
	Name() string
	// Load lists the whole library. prev is the last result (possibly nil), so
	// a source can skip albums that have not changed.
	Load(ctx context.Context, prev *Snapshot) ([]Album, error)
	// Open streams one file. byteRange is a Range header, or empty.
	Open(ctx context.Context, m Media, v Variant, byteRange string) (*Stream, error)
}

// Liker is a Source that can pass a like on to the bot's album rating.
type Liker interface {
	Like(ctx context.Context, albumID string) error
}

// Searcher is a Source that can find pictures by the text in them. It
// searches the whole library, NSFW included: what each person may see of the
// result is for the caller to decide.
type Searcher interface {
	// SearchText lists up to limit pictures whose text contains q, the newest
	// first, and says whether there were more.
	SearchText(ctx context.Context, q string, limit int) (hits []TextHit, more bool, err error)
}

// FileReader is a Source that can read an album's sidecar files.
type FileReader interface {
	// ReadFile returns the text of the album's sidecar file of that name.
	// ErrNotFound when there is none, or its text is not kept.
	ReadFile(ctx context.Context, albumID, name string) ([]byte, error)
}

// FileStreamer is a Source that can stream an album's sidecar files as
// stored, whatever their size or content.
type FileStreamer interface {
	// OpenFile streams the album's sidecar file of that name. byteRange is a
	// Range header, or empty. ErrNotFound when there is no such file, and
	// ErrRange when the range lies outside it.
	OpenFile(ctx context.Context, albumID, name, byteRange string) (*Stream, error)
}

// Annotator is a Source that knows what annotation workers found on files.
type Annotator interface {
	// Annotations lists the results of kind on an album's files; every kind
	// when kind is empty.
	Annotations(ctx context.Context, albumID, kind string) ([]Annotation, error)
}

// Annotation is what an annotation worker found on one file. Data is the
// worker's own JSON, passed through as the source gave it.
type Annotation struct {
	MediaID string          `json:"media"`
	Kind    string          `json:"kind"`
	Data    json.RawMessage `json:"data"`
	Text    string          `json:"text,omitempty"`
}

// Watcher is a Source that can say when the library may have changed, so a
// change shows up without waiting for the next scheduled sync.
type Watcher interface {
	// Watch calls changed whenever the library may have changed, until ctx
	// ends. It may return early, when the source turns out unable to watch
	// (a bot too old to have an event feed); scheduled syncs go on regardless.
	Watch(ctx context.Context, changed func())
}

// TextHit is a picture whose text matched a search.
type TextHit struct {
	MediaID string
	// Text is what was read off the picture, a line of the picture to a line,
	// shortened if long.
	Text string
}

// Snapshot is the library at one moment. It is never modified once built.
type Snapshot struct {
	Format   int       `json:"format"`
	Source   string    `json:"source"`
	SyncedAt time.Time `json:"synced_at"`
	Albums   []Album   `json:"albums"`

	albums map[string]*Album
	media  map[string]*Media

	safe, nsfw *Snapshot
}

// format is the version of the saved snapshot. One saved before albums said
// whether they were NSFW must not be read as if none of them were.
const format = 2

func newSnapshot(source string, at time.Time, albums []Album) *Snapshot {
	var safe, nsfw []Album
	for _, a := range albums {
		if a.NSFW {
			nsfw = append(nsfw, a)
		} else {
			safe = append(safe, a)
		}
	}
	s := index(source, at, albums)
	s.safe, s.nsfw = index(source, at, safe), index(source, at, nsfw)
	return s
}

// Safe is the library without its NSFW albums, and NSFW is only those. What is
// in one does not exist in the other, whichever way it is asked for.
func (s *Snapshot) Safe() *Snapshot { return s.safe }

// NSFW is the other half of Safe.
func (s *Snapshot) NSFW() *Snapshot { return s.nsfw }

func index(source string, at time.Time, albums []Album) *Snapshot {
	s := &Snapshot{Format: format, Source: source, SyncedAt: at, Albums: albums, albums: map[string]*Album{}, media: map[string]*Media{}}
	for i := range s.Albums {
		a := &s.Albums[i]
		s.albums[a.ID] = a
		for j := range a.Media {
			s.media[a.Media[j].ID] = &a.Media[j]
		}
	}
	return s
}

// Album looks an album up by id. It is safe on a nil snapshot.
func (s *Snapshot) Album(id string) *Album {
	if s == nil {
		return nil
	}
	return s.albums[id]
}

// Media looks a file up by id. It is safe on a nil snapshot.
func (s *Snapshot) Media(id string) *Media {
	if s == nil {
		return nil
	}
	return s.media[id]
}

// MediaCount is the number of files in the library.
func (s *Snapshot) MediaCount() int { return len(s.media) }

// Sort orders for Find.
const (
	SortRecent  = "recent"
	SortPopular = "popular"
	SortName    = "name"
	SortSize    = "size"
)

// Find lists albums by name search and folder (its whole subtree).
func (s *Snapshot) Find(q, folder, sort string) []*Album {
	q = strings.ToLower(strings.TrimSpace(q))
	folder = strings.ToLower(strings.Trim(folder, "/"))
	var out []*Album
	for i := range s.Albums {
		a := &s.Albums[i]
		if q != "" && !strings.Contains(strings.ToLower(a.Name), q) {
			continue
		}
		if !within(strings.ToLower(a.Folder()), folder) {
			continue
		}
		out = append(out, a)
	}
	slices.SortStableFunc(out, func(a, b *Album) int {
		byName := func() int {
			if NaturalLess(a.Name, b.Name) {
				return -1
			}
			return 1
		}
		switch sort {
		case SortPopular:
			return cmp.Or(cmp.Compare(b.Likes, a.Likes), byName())
		case SortName:
			return byName()
		case SortSize:
			return cmp.Or(cmp.Compare(len(b.Media), len(a.Media)), byName())
		default:
			return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), byName())
		}
	})
	return out
}

// within reports whether path is folder or beneath it; "" holds everything.
func within(path, folder string) bool {
	return folder == "" || path == folder || strings.HasPrefix(path, folder+"/")
}

// Folder is a folder that holds albums.
type Folder struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
}

// Folders lists every folder directly holding albums.
func (s *Snapshot) Folders() []Folder {
	count := map[string]int{}
	for i := range s.Albums {
		count[s.Albums[i].Folder()]++
	}
	out := make([]Folder, 0, len(count))
	for path, n := range count {
		out = append(out, Folder{path, n})
	}
	slices.SortFunc(out, func(a, b Folder) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

// Store keeps the current snapshot, refreshing it on a schedule and saving it
// to disk so a restart serves the library at once, source reachable or not.
type Store struct {
	src  Source
	path string
	nsfw []string // folders, lower case

	snap    atomic.Pointer[Snapshot]
	syncing sync.Mutex
	lastErr atomic.Pointer[string]

	hookMu sync.Mutex
	hooks  []func(prev, next *Snapshot)
}

// AfterSync has fn called after every sync that succeeds, with the library
// before and after it. fn runs on the syncing goroutine, so it must not
// block; prev is the empty library on the first sync of a new install.
func (s *Store) AfterSync(fn func(prev, next *Snapshot)) {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.hooks = append(s.hooks, fn)
}

// NewStore creates a store, loading the last saved snapshot if there is one.
// Every album in nsfwFolders or beneath them is NSFW, whatever the source says.
func NewStore(src Source, path string, nsfwFolders []string) *Store {
	s := &Store{src: src, path: path}
	for _, f := range nsfwFolders {
		s.nsfw = append(s.nsfw, strings.ToLower(f))
	}
	s.snap.Store(newSnapshot(src.Name(), time.Time{}, nil))
	raw, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var saved Snapshot
	if err := json.Unmarshal(raw, &saved); err != nil {
		slog.Warn("ignoring unreadable library snapshot", "err", err)
	} else if saved.Source == src.Name() && saved.Format == format {
		s.mark(saved.Albums)
		s.snap.Store(newSnapshot(saved.Source, saved.SyncedAt, saved.Albums))
	}
	return s
}

// mark flags the albums in NSFW folders.
func (s *Store) mark(albums []Album) {
	for i := range albums {
		for _, f := range s.nsfw {
			if within(strings.ToLower(albums[i].Path), f) {
				albums[i].NSFW = true
			}
		}
	}
}

// Snapshot returns the current library, NSFW albums included.
func (s *Store) Snapshot() *Snapshot { return s.snap.Load() }

// LastError is the message of the last sync if it failed, else "".
func (s *Store) LastError() string {
	if p := s.lastErr.Load(); p != nil {
		return *p
	}
	return ""
}

// Run syncs now and then every interval until ctx ends. A sync that fails is
// tried again sooner, so a source that was still starting up (the bot, when
// both come up together) is not left unread for a whole interval. A source
// that is a Watcher also has a sync run as soon as it reports a change.
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	// One pending kick is enough: however many changes arrive during a
	// sync, a single sync after it picks them all up.
	kick := make(chan struct{}, 1)
	if w, ok := s.src.(Watcher); ok {
		go w.Watch(ctx, func() {
			select {
			case kick <- struct{}{}:
			default:
			}
		})
	}
	failures := 0
	for {
		wait := interval
		if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
			failures++
			wait = retryIn(failures, interval)
			slog.Error("library sync failed", "err", err, "retry_in", wait)
		} else {
			failures = 0
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-kick:
			timer.Stop()
			slog.Info("the source reports a change; syncing now")
		}
	}
}

// retryIn is how long to wait after the nth failure in a row: 15s, doubling,
// but never longer than the ordinary interval.
func retryIn(failures int, interval time.Duration) time.Duration {
	wait := 15 * time.Second << min(failures-1, 10)
	return min(wait, interval)
}

// Sync refreshes the snapshot from the source.
func (s *Store) Sync(ctx context.Context) error {
	s.syncing.Lock()
	defer s.syncing.Unlock()

	prev := s.snap.Load()
	start := time.Now()
	albums, err := s.src.Load(ctx, prev)
	if err == nil && len(albums) == 0 && len(prev.Albums) > 0 {
		// Far more likely a broken source than an emptied library.
		err = errors.New("source returned no albums; keeping the previous library")
	}
	if err != nil {
		msg := err.Error()
		s.lastErr.Store(&msg)
		return err
	}
	s.lastErr.Store(nil)
	s.mark(albums)
	next := newSnapshot(s.src.Name(), time.Now(), albums)
	s.snap.Store(next)
	slog.Info("library synced", "albums", len(albums), "media", next.MediaCount(), "took", time.Since(start).Round(time.Millisecond))
	err = s.save(next)

	s.hookMu.Lock()
	hooks := slices.Clone(s.hooks)
	s.hookMu.Unlock()
	for _, fn := range hooks {
		fn(prev, next)
	}
	return err
}

func (s *Store) save(snap *Snapshot) error {
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, raw); err != nil {
		return fmt.Errorf("save library: %w", err)
	}
	return nil
}

// NaturalLess compares names the way a person would, so "2.jpg" comes before
// "10.jpg".
func NaturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
