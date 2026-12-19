// Package media turns library entries into bytes, keeping what it fetches and
// makes in the disk cache.
package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/cache"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

// The renditions of a file a browser can ask for.
const (
	Thumb = "thumb" // small still, for grids
	View  = "view"  // screen-sized, for reading
	Orig  = "orig"  // the file itself, for downloads and video
)

const (
	// viewAsIs is the size up to which an original serves as its own preview.
	viewAsIs = 700 << 10
	// maxDecode is the largest file read into memory to be resized.
	maxDecode = 64 << 20
	// noThumbFor is how long a file that yields no thumbnail is left alone.
	noThumbFor = 10 * time.Minute
)

// Service opens media through the cache.
//
// Thumbnails have a budget of their own. They are tiny and every grid needs
// dozens of them, so one large video must not be able to push them out.
type Service struct {
	src    library.Source
	thumbs *cache.Pool
	files  *cache.Pool
	resize chan struct{} // limits concurrent resizes

	noThumb sync.Map // cache key -> time.Time to try again
	filling sync.Map // cache key -> struct{}, for sidecar files fetched in the background
}

// New creates a service over the two pools.
func New(src library.Source, thumbs, files *cache.Pool) *Service {
	return &Service{src: src, thumbs: thumbs, files: files, resize: make(chan struct{}, max(1, runtime.NumCPU()/2))}
}

// Stats reports the state of both pools.
func (s *Service) Stats() []cache.Stats { return []cache.Stats{s.thumbs.Stats(), s.files.Stats()} }

// Key identifies one rendition of one version of a file.
func (s *Service) Key(m library.Media, variant string) string {
	return strings.Join([]string{s.src.Name(), m.ID, m.Version, variant}, "|")
}

// Open returns a rendition of m. It fails with cache.ErrTooLarge for a file
// that has to be streamed with Direct instead.
func (s *Service) Open(ctx context.Context, m library.Media, variant string) (*cache.Handle, error) {
	switch variant {
	case Thumb:
		return s.openThumb(ctx, m)
	case View:
		if !resizable(m) || m.Size > 0 && m.Size <= viewAsIs {
			return s.openOriginal(ctx, m)
		}
		return s.files.Open(ctx, s.Key(m, View), func(ctx context.Context) (io.ReadCloser, int64, error) {
			return s.convert(ctx, m, preview, true)
		})
	case Orig:
		return s.openOriginal(ctx, m)
	}
	return nil, library.ErrNotFound
}

// Warm fetches a rendition of m into the cache ahead of need, unless it is
// there already. fetched reports whether it had to be fetched, and size how
// big it is.
func (s *Service) Warm(ctx context.Context, m library.Media, variant string) (fetched bool, size int64, err error) {
	h, err := s.Open(cache.Prefetch(ctx), m, variant)
	if err != nil {
		return false, 0, err
	}
	defer h.Close()
	if !h.Missed() {
		return false, h.Size(), nil
	}
	return true, h.Size(), h.Wait(ctx)
}

// Direct streams a file from the source, around the cache.
func (s *Service) Direct(ctx context.Context, m library.Media, byteRange string) (*library.Stream, error) {
	return s.src.Open(ctx, m, library.Original, byteRange)
}

// fileFillTimeout bounds a sidecar file's background download into the cache.
const fileFillTimeout = 30 * time.Minute

// StreamsFiles reports whether the source can stream sidecar files as stored.
func (s *Service) StreamsFiles() bool {
	_, ok := s.src.(library.FileStreamer)
	return ok
}

// CachedFile returns one of an album's sidecar files from the cache, when the
// whole of it is there. Otherwise ok is false: a download into the cache
// starts in the background, if the file fits, and the caller streams this
// request with DirectFile. Later requests are read from disk.
//
// Waiting for the cache, as media does, would suit a file read from its
// start. A sidecar file may be an archive read a range at a time, and one
// range near its end would wait for everything before it to download.
func (s *Service) CachedFile(ctx context.Context, albumID string, f library.File) (h *cache.Handle, ok bool) {
	streamer, can := s.src.(library.FileStreamer)
	if !can {
		return nil, false
	}
	key := strings.Join([]string{s.src.Name(), "file", albumID, f.Name, f.Version()}, "|")
	if h, ok := s.files.OpenComplete(ctx, key); ok {
		return h, true
	}
	if f.Size > s.files.Stats().Cap/2 {
		return nil, false // never fits; the pool would refuse it after fetching
	}
	if _, busy := s.filling.LoadOrStore(key, struct{}{}); busy {
		return nil, false
	}
	go func() {
		defer s.filling.Delete(key)
		bg, cancel := context.WithTimeout(cache.Prefetch(context.Background()), fileFillTimeout)
		defer cancel()
		h, err := s.files.Open(bg, key, func(ctx context.Context) (io.ReadCloser, int64, error) {
			st, err := streamer.OpenFile(ctx, albumID, f.Name, "")
			if err != nil {
				return nil, 0, err
			}
			return st.Body, st.Size, nil
		})
		if err != nil {
			slog.Debug("cannot cache album file", "album", albumID, "file", f.Name, "err", err)
			return
		}
		defer h.Close()
		// Holding the handle keeps the download going with nobody reading it.
		_ = h.Wait(bg)
	}()
	return nil, false
}

// DirectFile streams one of an album's sidecar files from the source,
// forwarding byteRange.
func (s *Service) DirectFile(ctx context.Context, albumID, name, byteRange string) (*library.Stream, error) {
	streamer, ok := s.src.(library.FileStreamer)
	if !ok {
		return nil, library.ErrNotFound
	}
	return streamer.OpenFile(ctx, albumID, name, byteRange)
}

func (s *Service) openOriginal(ctx context.Context, m library.Media) (*cache.Handle, error) {
	return s.files.Open(ctx, s.Key(m, Orig), func(ctx context.Context) (io.ReadCloser, int64, error) {
		st, err := s.src.Open(ctx, m, library.Original, "")
		if err != nil {
			return nil, 0, err
		}
		return st.Body, st.Size, nil
	})
}

func (s *Service) openThumb(ctx context.Context, m library.Media) (*cache.Handle, error) {
	key := s.Key(m, Thumb)
	if until, ok := s.noThumb.Load(key); ok {
		if time.Now().Before(until.(time.Time)) {
			return nil, library.ErrNoThumb
		}
		s.noThumb.Delete(key)
	}
	h, err := s.thumbs.Open(ctx, key, func(ctx context.Context) (io.ReadCloser, int64, error) {
		st, err := s.src.Open(ctx, m, library.Thumb, "")
		if err == nil {
			return st.Body, st.Size, nil
		}
		if !errors.Is(err, library.ErrNoThumb) || m.Kind != library.Image {
			return nil, 0, err
		}
		return s.convert(ctx, m, thumbnail, false)
	})
	if errors.Is(err, library.ErrNoThumb) {
		s.noThumb.Store(key, time.Now().Add(noThumbFor))
	}
	return h, err
}

// convert reads m's original and runs it through fn. When fn fails or
// declines, it returns the original if keepOriginal is set.
func (s *Service) convert(ctx context.Context, m library.Media, fn func([]byte) ([]byte, error), keepOriginal bool) (io.ReadCloser, int64, error) {
	h, err := s.openOriginal(ctx, m)
	if err != nil {
		return nil, 0, err
	}
	if h.Size() > maxDecode {
		if keepOriginal {
			return h, h.Size(), nil
		}
		h.Close()
		return nil, 0, library.ErrNoThumb
	}
	raw, err := io.ReadAll(h)
	h.Close()
	if err != nil {
		return nil, 0, err
	}

	select {
	case s.resize <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	out, err := fn(raw)
	<-s.resize

	if err != nil {
		slog.Debug("cannot resize", "file", m.Name, "err", err)
	}
	if out == nil {
		if !keepOriginal {
			return nil, 0, library.ErrNoThumb
		}
		out = raw
	}
	return io.NopCloser(bytes.NewReader(out)), int64(len(out)), nil
}

// resizable excludes videos and GIFs, whose animation a resize would lose.
func resizable(m library.Media) bool {
	return m.Kind == library.Image && !strings.EqualFold(path.Ext(m.Name), ".gif")
}

// ContentType is the type a file is served as, judged by its name.
func ContentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	}
	return "application/octet-stream"
}
