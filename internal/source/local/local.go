// Package local reads the library from a folder laid out as <album>/<file>,
// nested as deep as you like. It needs no bot and no pCloud account, so it is
// what development and the demo run on.
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

var kinds = map[string]string{
	".jpg": library.Image, ".jpeg": library.Image, ".png": library.Image, ".gif": library.Image, ".webp": library.Image,
	".mp4": library.Video, ".webm": library.Video, ".mov": library.Video, ".m4v": library.Video, ".mkv": library.Video, ".avi": library.Video,
}

// manifestName is the one sidecar file a folder source keeps: as with the
// bot's default, it sets its album's display and attributes.
const manifestName = "album.json"

// maxManifestBytes is the largest album.json read, as on the bot.
const maxManifestBytes = 64 << 10

// Source is a folder on this machine.
type Source struct {
	root    string
	latency time.Duration

	mu   sync.Mutex
	dirs map[string]string // album id -> folder, as of the last Load
}

// New creates a source over root. latency delays every file that is opened,
// to imitate a remote source.
func New(root string, latency time.Duration) *Source {
	return &Source{root: root, latency: latency}
}

func (s *Source) Name() string { return "local" }

func (s *Source) Load(_ context.Context, _ *library.Snapshot) ([]library.Album, error) {
	albums := map[string]*library.Album{}
	manifests := map[string]fs.FileInfo{} // folder -> its album.json
	err := filepath.WalkDir(s.root, func(full string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		kind := kinds[strings.ToLower(filepath.Ext(full))]
		rel, rerr := filepath.Rel(s.root, full)
		manifest := strings.EqualFold(d.Name(), manifestName)
		if rerr != nil || (kind == "" && !manifest) {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		dir := path.Dir(rel)
		if dir == "." {
			return nil // not in an album
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if manifest {
			manifests[dir] = info
			return nil
		}
		a := albums[dir]
		if a == nil {
			a = &library.Album{ID: hash(dir), Name: path.Base(dir), Path: dir, Mode: "Random"}
			albums[dir] = a
		}
		a.Media = append(a.Media, library.Media{
			ID: hash(rel), AlbumID: a.ID, Kind: kind, Name: d.Name(), Size: info.Size(),
			Version: strconv.FormatInt(info.ModTime().Unix()^info.Size(), 36), Ref: rel,
		})
		if info.ModTime().After(a.UpdatedAt) {
			a.UpdatedAt = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.root, err)
	}

	dirs := make(map[string]string, len(albums))
	out := make([]library.Album, 0, len(albums))
	for dir, a := range albums {
		dirs[a.ID] = dir
		if info, ok := manifests[dir]; ok {
			s.applyManifest(a, dir, info)
		}
		slices.SortFunc(a.Media, func(x, y library.Media) int {
			if library.NaturalLess(x.Name, y.Name) {
				return -1
			}
			return 1
		})
		a.CoverID = cover(a.Media)
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b library.Album) int { return strings.Compare(a.Path, b.Path) })
	s.mu.Lock()
	s.dirs = dirs
	s.mu.Unlock()
	return out, nil
}

// applyManifest lists a folder's album.json with its album and applies it:
// "display" sets how the album is shown, "attributes" are its attributes.
// One that cannot be applied is listed with the reason.
func (s *Source) applyManifest(a *library.Album, dir string, info fs.FileInfo) {
	f := library.File{Name: manifestName, Size: info.Size(), UpdatedAt: info.ModTime()}
	a.FilesUpdatedAt = info.ModTime()
	defer func() { a.Files = []library.File{f} }()

	raw, err := s.readManifest(dir, info)
	if err != nil {
		f.Error = err.Error()
		return
	}
	f.HasContent = true

	var doc struct {
		Display    *string         `json:"display"`
		Attributes json.RawMessage `json:"attributes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		f.Error = "invalid album.json: " + err.Error()
		return
	}
	if attrs := bytes.TrimSpace(doc.Attributes); len(attrs) > 0 && string(attrs) != "null" {
		if attrs[0] != '{' {
			f.Error = "invalid album.json: attributes must be a JSON object"
			return
		}
		a.Attributes = attrs
	}
	if doc.Display != nil {
		a.Display = strings.ToLower(strings.TrimSpace(*doc.Display))
		if a.Display == "auto" {
			a.Display = ""
		}
	}
}

// readManifest reads a folder's album.json, if it is small text.
func (s *Source) readManifest(dir string, info fs.FileInfo) ([]byte, error) {
	if info.Size() > maxManifestBytes {
		return nil, fmt.Errorf("larger than 64 KiB, so its content is not kept")
	}
	raw, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(dir), info.Name()))
	if err != nil {
		return nil, fmt.Errorf("read failed: %w", err)
	}
	raw = bytes.TrimPrefix(raw, []byte("\uFEFF"))
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("not UTF-8 text, so its content is not kept")
	}
	return raw, nil
}

// ReadFile reads an album's album.json, the one sidecar file a folder has.
func (s *Source) ReadFile(_ context.Context, albumID, name string) ([]byte, error) {
	s.mu.Lock()
	dir, ok := s.dirs[albumID]
	s.mu.Unlock()
	if !ok || name != manifestName {
		return nil, library.ErrNotFound
	}
	dirPath := filepath.Join(s.root, filepath.FromSlash(dir))
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, library.ErrNotFound
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(e.Name(), manifestName) {
			info, ierr := e.Info()
			if ierr != nil {
				return nil, library.ErrNotFound
			}
			raw, rerr := s.readManifest(dir, info)
			if rerr != nil {
				return nil, library.ErrNotFound
			}
			return raw, nil
		}
	}
	return nil, library.ErrNotFound
}

// cover is the file named cover.* or _cover.*, else the first still, else
// whatever there is.
func cover(media []library.Media) string {
	first := ""
	for _, m := range media {
		if m.Kind != library.Image {
			continue
		}
		if first == "" {
			first = m.ID
		}
		base := strings.ToLower(strings.TrimSuffix(m.Name, path.Ext(m.Name)))
		if base == "cover" || base == "_cover" {
			return m.ID
		}
	}
	if first == "" && len(media) > 0 {
		return media[0].ID
	}
	return first
}

func (s *Source) Open(ctx context.Context, m library.Media, v library.Variant, _ string) (*library.Stream, error) {
	select {
	case <-time.After(s.latency):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Ref came from walking root, but it has been through a file on disk since.
	if !filepath.IsLocal(filepath.FromSlash(m.Ref)) {
		return nil, library.ErrNotFound
	}
	full := filepath.Join(s.root, filepath.FromSlash(m.Ref))
	if v == library.Thumb {
		if m.Kind != library.Video {
			return nil, library.ErrNoThumb
		}
		return videoThumb(ctx, full)
	}
	f, err := os.Open(full)
	if os.IsNotExist(err) {
		return nil, library.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &library.Stream{Body: f, Size: info.Size(), Status: 200}, nil
}

// videoThumb grabs a frame with ffmpeg, where it is installed.
func videoThumb(ctx context.Context, file string) (*library.Stream, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-ss", "0.3", "-i", file,
		"-frames:v", "1", "-vf", "scale='min(480,iw)':-2", "-f", "mjpeg", "pipe:1")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil, library.ErrNoThumb
	}
	return &library.Stream{Body: io.NopCloser(bytes.NewReader(out)), Size: int64(len(out)), ContentType: "image/jpeg", Status: 200}, nil
}

func hash(s string) string {
	h := fnv.New64a()
	h.Write([]byte(s))
	return strconv.FormatUint(h.Sum64(), 36)
}
