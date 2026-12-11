// Package local reads the library from a folder laid out as <album>/<file>,
// nested as deep as you like. It needs no bot and no pCloud account, so it is
// what development and the demo run on.
package local

import (
	"bytes"
	"context"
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
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

var kinds = map[string]string{
	".jpg": library.Image, ".jpeg": library.Image, ".png": library.Image, ".gif": library.Image, ".webp": library.Image,
	".mp4": library.Video, ".webm": library.Video, ".mov": library.Video, ".m4v": library.Video, ".mkv": library.Video, ".avi": library.Video,
}

// Source is a folder on this machine.
type Source struct {
	root    string
	latency time.Duration
}

// New creates a source over root. latency delays every file that is opened,
// to imitate a remote source.
func New(root string, latency time.Duration) *Source {
	return &Source{root: root, latency: latency}
}

func (s *Source) Name() string { return "local" }

func (s *Source) Load(_ context.Context, _ *library.Snapshot) ([]library.Album, error) {
	albums := map[string]*library.Album{}
	err := filepath.WalkDir(s.root, func(full string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		kind := kinds[strings.ToLower(filepath.Ext(full))]
		rel, rerr := filepath.Rel(s.root, full)
		if rerr != nil || kind == "" {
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

	out := make([]library.Album, 0, len(albums))
	for _, a := range albums {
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
	return out, nil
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
