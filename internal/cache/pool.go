// Package cache keeps files on local disk under a hard byte budget.
package cache

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrTooLarge means a file would take more than half the pool, so caching it
// would push out nearly everything else. Callers stream such a file directly.
var ErrTooLarge = errors.New("file too large to cache")

const (
	// fillTimeout bounds one upstream download.
	fillTimeout = 15 * time.Minute
	// touchEvery limits how often a hit rewrites the file's mtime, which is
	// what carries the LRU order across a restart.
	touchEvery = time.Minute
)

// abandonAfter is how long a download may run with nobody reading it. Someone
// flicking past twenty videos should not leave twenty downloads running.
var abandonAfter = 5 * time.Second

// Fetch opens the upstream copy of a file. size is -1 when unknown. ctx lives
// as long as the download, not as long as the request that started it.
type Fetch func(ctx context.Context) (body io.ReadCloser, size int64, err error)

// Pool is a directory of files, evicted least recently used first. The space a
// download will need is reserved before its first byte is written, so the pool
// never exceeds its cap, not even briefly.
//
// Concurrent requests for one key share a single download, and every one of
// them can read the bytes that have arrived so far. That is what lets a video
// start playing (and seek) while it is still being fetched.
type Pool struct {
	name string
	dir  string
	cap  int64

	mu    sync.Mutex
	used  int64
	lru   *list.List // of *entry, most recently used first
	items map[string]*entry
	stats Stats
}

// Stats is a snapshot of a pool's state.
type Stats struct {
	Name      string `json:"name"`
	Used      int64  `json:"used"`
	Cap       int64  `json:"cap"`
	Files     int    `json:"files"`
	Hits      uint64 `json:"hits"`
	Misses    uint64 `json:"misses"`
	Evictions uint64 `json:"evictions"`
	// Prefetched counts files fetched ahead of being asked for. Neither they
	// nor looking for them count as hits or misses.
	Prefetched uint64 `json:"prefetched"`
	// Fetched counts the bytes pulled from upstream since start.
	Fetched int64 `json:"fetched"`
}

type prefetchKey struct{}

// Prefetch marks a context as fetching ahead of need, so that what is done
// with it does not count towards the hit rate, which is about what people
// asked for.
func Prefetch(ctx context.Context) context.Context {
	return context.WithValue(ctx, prefetchKey{}, true)
}

func prefetching(ctx context.Context) bool { return ctx.Value(prefetchKey{}) != nil }

// entry is one cached file. The fields down to dead are guarded by Pool.mu.
type entry struct {
	hash    string
	path    string
	size    int64
	refs    int
	elem    *list.Element
	touched time.Time
	dead    bool // dropped from the pool; delete the file once unread

	cancel context.CancelFunc // aborts the download; nil once complete
	idle   *time.Timer
	ready  chan struct{} // closed once size is known or the start failed

	// Download progress.
	pmu     sync.Mutex
	grown   *sync.Cond
	written int64
	done    bool
	err     error
}

// Open creates or reopens a pool. Files left by an interrupted download are
// removed, and the pool is trimmed if its cap has been lowered.
func Open(name, dir string, capBytes int64) (*Pool, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cache %s: %w", name, err)
	}
	p := &Pool{name: name, dir: dir, cap: capBytes, lru: list.New(), items: map[string]*entry{}}

	var found []*entry
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Files are named <hash>.<size>. One whose real size differs never
		// finished downloading.
		hash, rawSize, _ := strings.Cut(d.Name(), ".")
		size, perr := strconv.ParseInt(rawSize, 10, 64)
		if perr != nil || size != info.Size() {
			return os.Remove(path)
		}
		e := &entry{hash: hash, path: path, size: size, touched: info.ModTime(), ready: closedChan, written: size, done: true}
		e.grown = sync.NewCond(&e.pmu)
		found = append(found, e)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("cache %s: scan: %w", name, err)
	}

	sort.Slice(found, func(i, j int) bool { return found[i].touched.Before(found[j].touched) })
	for _, e := range found {
		e.elem = p.lru.PushFront(e)
		p.items[e.hash] = e
		p.used += e.size
	}
	p.mu.Lock()
	p.makeRoom(0)
	p.mu.Unlock()
	return p, nil
}

var closedChan = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// Stats reports the pool's current state.
func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.stats
	s.Name, s.Used, s.Cap, s.Files = p.name, p.used, p.cap, len(p.items)
	return s
}

// Open returns a reader over the file for key, calling fetch only on a miss.
// The caller must Close the handle.
func (p *Pool) Open(ctx context.Context, key string, fetch Fetch) (*Handle, error) {
	hash := keyHash(key)

	ahead := prefetching(ctx)
	p.mu.Lock()
	e := p.items[hash]
	missed := e == nil
	switch {
	case !missed:
		if !ahead {
			p.stats.Hits++
		}
		p.touch(e)
	case ahead:
		p.stats.Prefetched++
	default:
		p.stats.Misses++
	}
	if missed {
		e = &entry{hash: hash, ready: make(chan struct{})}
		e.grown = sync.NewCond(&e.pmu)
		e.elem = p.lru.PushFront(e)
		p.items[hash] = e
		fillCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fillTimeout)
		e.cancel = cancel
		go p.fill(fillCtx, e, fetch)
	}
	e.refs++
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	p.mu.Unlock()

	select {
	case <-e.ready:
	case <-ctx.Done():
		p.release(e)
		return nil, ctx.Err()
	}

	// A download that failed before producing a file reports its error here;
	// one that fails midway reports it from Read.
	p.mu.Lock()
	path := e.path
	p.mu.Unlock()
	if path == "" {
		err := e.failure()
		p.release(e)
		return nil, err
	}
	return p.handle(ctx, e, path, missed)
}

// OpenComplete returns a reader over the file for key only when the whole of
// it is in the pool. While it is missing or still downloading, ok is false
// and nothing is fetched. The caller must Close the handle.
func (p *Pool) OpenComplete(ctx context.Context, key string) (h *Handle, ok bool) {
	hash := keyHash(key)
	p.mu.Lock()
	e := p.items[hash]
	// A download in progress holds its cancel; a failed one has been dropped.
	if e == nil || e.path == "" || e.cancel != nil {
		p.mu.Unlock()
		return nil, false
	}
	if !prefetching(ctx) {
		p.stats.Hits++
	}
	p.touch(e)
	e.refs++
	path := e.path
	p.mu.Unlock()

	h, err := p.handle(ctx, e, path, false)
	return h, err == nil
}

// keyHash is what a key is filed under.
func keyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16])
}

// handle opens a reader over e, whose reference the caller holds; it is
// released if the file cannot be opened.
func (p *Pool) handle(ctx context.Context, e *entry, path string, missed bool) (*Handle, error) {
	f, err := os.Open(path)
	if err != nil {
		p.release(e)
		return nil, fmt.Errorf("cache %s: %w", p.name, err)
	}
	h := &Handle{ctx: ctx, pool: p, e: e, f: f, missed: missed}
	h.stop = context.AfterFunc(ctx, func() {
		e.pmu.Lock()
		e.grown.Broadcast()
		e.pmu.Unlock()
	})
	return h, nil
}

// touch marks e as just used. Callers hold p.mu.
func (p *Pool) touch(e *entry) {
	p.lru.MoveToFront(e.elem)
	if now := time.Now(); e.path != "" && now.Sub(e.touched) > touchEvery {
		e.touched = now
		_ = os.Chtimes(e.path, now, now)
	}
}

// fill downloads one file into the pool.
func (p *Pool) fill(ctx context.Context, e *entry, fetch Fetch) {
	err := p.download(ctx, e, fetch)

	p.mu.Lock()
	e.cancel()
	e.cancel = nil
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	if err != nil {
		p.drop(e)
	}
	started := e.path != ""
	p.mu.Unlock()

	e.pmu.Lock()
	e.done, e.err = true, err
	e.grown.Broadcast()
	e.pmu.Unlock()
	if !started {
		close(e.ready)
	}
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrTooLarge) {
		slog.Debug("cache fill failed", "pool", p.name, "err", err)
	}
}

func (p *Pool) download(ctx context.Context, e *entry, fetch Fetch) error {
	body, size, err := fetch(ctx)
	if err != nil {
		return err
	}
	defer func() { body.Close() }()

	if size < 0 {
		// The size is needed up front to reserve space and to answer range
		// requests, so a body that does not declare one is spooled first.
		spooled, n, err := p.spool(body)
		if err != nil {
			return err
		}
		body.Close()
		body, size = spooled, n
	}

	path := filepath.Join(p.dir, e.hash[:2], e.hash+"."+strconv.FormatInt(size, 10))
	p.mu.Lock()
	if size > p.cap/2 || !p.makeRoom(size) {
		p.mu.Unlock()
		return ErrTooLarge
	}
	e.size = size
	p.used += size
	p.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	p.mu.Lock()
	e.path, e.touched = path, time.Now()
	p.mu.Unlock()
	close(e.ready)

	n, err := io.Copy(&progressWriter{f: f, e: e, left: size}, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("upstream sent %d of %d bytes: %w", n, size, io.ErrUnexpectedEOF)
	}
	p.mu.Lock()
	p.stats.Fetched += n
	p.mu.Unlock()
	return err
}

// progressWriter wakes waiting readers as the file grows.
type progressWriter struct {
	f    *os.File
	e    *entry
	left int64
}

func (w *progressWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > w.left {
		return 0, errors.New("upstream sent more bytes than it declared")
	}
	n, err := w.f.Write(b)
	w.left -= int64(n)
	w.e.pmu.Lock()
	w.e.written += int64(n)
	w.e.grown.Broadcast()
	w.e.pmu.Unlock()
	return n, err
}

// spool copies a body of unknown length to a temporary file, giving up once it
// is plainly too large for the pool.
func (p *Pool) spool(body io.Reader) (io.ReadCloser, int64, error) {
	f, err := os.CreateTemp(p.dir, "spool-*")
	if err != nil {
		return nil, 0, err
	}
	tmp := &tempFile{f}
	n, err := io.Copy(f, io.LimitReader(body, p.cap/2+1))
	if err == nil && n > p.cap/2 {
		err = ErrTooLarge
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		tmp.Close()
		return nil, 0, err
	}
	return tmp, n, nil
}

type tempFile struct{ *os.File }

func (t *tempFile) Close() error {
	err := t.File.Close()
	os.Remove(t.Name())
	return err
}

// makeRoom evicts until need more bytes fit, skipping files being read or
// downloaded. It reports whether there is room. Callers hold p.mu.
func (p *Pool) makeRoom(need int64) bool {
	for el := p.lru.Back(); el != nil && p.used+need > p.cap; {
		e := el.Value.(*entry)
		el = el.Prev()
		if e.refs > 0 || e.cancel != nil {
			continue
		}
		p.drop(e)
		p.stats.Evictions++
	}
	return p.used+need <= p.cap
}

// drop removes e from the pool, deleting its file once nobody reads it (an
// open file cannot be deleted on Windows). Callers hold p.mu.
func (p *Pool) drop(e *entry) {
	if e.dead {
		return
	}
	e.dead = true
	p.lru.Remove(e.elem)
	delete(p.items, e.hash)
	p.used -= e.size
	if e.refs == 0 && e.path != "" {
		os.Remove(e.path)
	}
}

// release drops one reference to e.
func (p *Pool) release(e *entry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e.refs--
	if e.refs > 0 {
		return
	}
	if e.dead && e.path != "" && p.items[e.hash] == nil {
		os.Remove(e.path)
		return
	}
	if e.cancel != nil && e.idle == nil {
		e.idle = time.AfterFunc(abandonAfter, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if e.refs == 0 && e.cancel != nil {
				e.cancel()
			}
		})
	}
}

func (e *entry) failure() error {
	e.pmu.Lock()
	defer e.pmu.Unlock()
	if e.err != nil {
		return e.err
	}
	return errors.New("cache entry unavailable")
}

// wait blocks until bytes past off exist, returning how many are on disk.
func (e *entry) wait(ctx context.Context, off int64) (int64, error) {
	e.pmu.Lock()
	defer e.pmu.Unlock()
	for e.written <= off && !e.done && ctx.Err() == nil {
		e.grown.Wait()
	}
	switch {
	case e.written > off:
		return e.written, nil
	case e.err != nil:
		return 0, e.err
	default:
		return 0, ctx.Err()
	}
}

// Handle reads one cached file. Reads past what has been downloaded so far
// wait for it.
type Handle struct {
	ctx    context.Context
	pool   *Pool
	e      *entry
	f      *os.File
	off    int64
	stop   func() bool
	missed bool
}

// Size is the file's full length, even while it is still downloading.
func (h *Handle) Size() int64 { return h.e.size }

// Missed reports whether opening the handle started a download, as opposed
// to finding the file in the pool or already on its way.
func (h *Handle) Missed() bool { return h.missed }

// Wait blocks until the whole file is on disk, or its download has failed.
func (h *Handle) Wait(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() {
		h.e.pmu.Lock()
		h.e.grown.Broadcast()
		h.e.pmu.Unlock()
	})
	defer stop()
	h.e.pmu.Lock()
	defer h.e.pmu.Unlock()
	for !h.e.done && ctx.Err() == nil {
		h.e.grown.Wait()
	}
	if h.e.done {
		return h.e.err
	}
	return ctx.Err()
}

func (h *Handle) Read(b []byte) (int, error) {
	if h.off >= h.e.size {
		return 0, io.EOF
	}
	have, err := h.e.wait(h.ctx, h.off)
	if err != nil {
		return 0, err
	}
	if room := have - h.off; int64(len(b)) > room {
		b = b[:room]
	}
	n, err := h.f.ReadAt(b, h.off)
	h.off += int64(n)
	if n > 0 {
		err = nil
	}
	return n, err
}

func (h *Handle) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += h.off
	case io.SeekEnd:
		offset += h.e.size
	}
	if offset < 0 {
		return 0, errors.New("cache: negative seek")
	}
	h.off = offset
	return offset, nil
}

func (h *Handle) Close() error {
	h.stop()
	err := h.f.Close()
	h.pool.release(h.e)
	return err
}
