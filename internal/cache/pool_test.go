package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func blob(n int, b byte) []byte { return bytes.Repeat([]byte{b}, n) }

func static(data []byte, calls *atomic.Int32) Fetch {
	return func(context.Context) (io.ReadCloser, int64, error) {
		if calls != nil {
			calls.Add(1)
		}
		return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
	}
}

func newPool(t *testing.T, dir string, capBytes int64) *Pool {
	t.Helper()
	p, err := Open("test", dir, capBytes)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func get(t *testing.T, p *Pool, key string, f Fetch) []byte {
	t.Helper()
	h, err := p.Open(t.Context(), key, f)
	if err != nil {
		t.Fatalf("open %s: %v", key, err)
	}
	defer h.Close()
	got, err := io.ReadAll(h)
	if err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	return got
}

// settle waits for the goroutine that finishes a download.
func settle(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition never became true")
}

func diskBytes(t *testing.T, dir string) (total int64) {
	t.Helper()
	filepath.Walk(dir, func(_ string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			total += i.Size()
		}
		return nil
	})
	return total
}

func idle(p *Pool) func() bool {
	return func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, e := range p.items {
			if e.cancel != nil {
				return false
			}
		}
		return true
	}
}

func TestHitDoesNotFetchAgain(t *testing.T) {
	p := newPool(t, t.TempDir(), 1000)
	var calls atomic.Int32
	for range 3 {
		if got := get(t, p, "a", static(blob(100, 'a'), &calls)); len(got) != 100 {
			t.Fatalf("got %d bytes", len(got))
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times, want 1", calls.Load())
	}
}

func TestEvictsLeastRecentlyUsedAndNeverExceedsCap(t *testing.T) {
	dir := t.TempDir()
	p := newPool(t, dir, 1000)
	var calls atomic.Int32
	for _, k := range []string{"a", "b", "c"} {
		get(t, p, k, static(blob(300, k[0]), &calls))
		settle(t, idle(p))
	}
	get(t, p, "a", static(nil, &calls)) // a is now newer than b
	get(t, p, "d", static(blob(300, 'd'), &calls))
	settle(t, idle(p))

	if s := p.Stats(); s.Used != 900 || s.Files != 3 || s.Evictions != 1 {
		t.Fatalf("stats = %+v", s)
	}
	if n := diskBytes(t, dir); n > 1000 {
		t.Fatalf("%d bytes on disk, cap is 1000", n)
	}
	before := calls.Load()
	get(t, p, "a", static(blob(300, 'a'), &calls))
	if calls.Load() != before {
		t.Fatal("a was evicted, but b was older")
	}
	get(t, p, "b", static(blob(300, 'b'), &calls))
	if calls.Load() != before+1 {
		t.Fatal("b should have been evicted")
	}
}

func TestOversizedFileIsRefused(t *testing.T) {
	p := newPool(t, t.TempDir(), 1000)
	get(t, p, "small", static(blob(100, 's'), nil))
	if _, err := p.Open(t.Context(), "big", static(blob(501, 'x'), nil)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if s := p.Stats(); s.Files != 1 || s.Used != 100 {
		t.Fatalf("stats = %+v", s)
	}
}

func TestFileBeingReadIsNotEvicted(t *testing.T) {
	p := newPool(t, t.TempDir(), 1000)
	h, err := p.Open(t.Context(), "held", static(blob(400, 'h'), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, k := range []string{"a", "b", "c"} {
		get(t, p, k, static(blob(400, k[0]), nil))
		settle(t, idle(p))
	}
	got, err := io.ReadAll(h)
	if err != nil || !bytes.Equal(got, blob(400, 'h')) {
		t.Fatalf("held file was damaged: %d bytes, %v", len(got), err)
	}
}

func TestConcurrentRequestsShareOneDownload(t *testing.T) {
	p := newPool(t, t.TempDir(), 100_000)
	var calls atomic.Int32
	slow := func(ctx context.Context) (io.ReadCloser, int64, error) {
		time.Sleep(30 * time.Millisecond)
		return static(blob(1000, 'z'), &calls)(ctx)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			h, err := p.Open(context.Background(), "k", slow)
			if err != nil {
				t.Error(err)
				return
			}
			defer h.Close()
			if b, _ := io.ReadAll(h); len(b) != 1000 {
				t.Errorf("got %d bytes", len(b))
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times, want 1", calls.Load())
	}
}

func TestReaderSeesBytesBeforeDownloadFinishes(t *testing.T) {
	p := newPool(t, t.TempDir(), 1000)
	pr, pw := io.Pipe()
	h, err := p.Open(t.Context(), "stream", func(context.Context) (io.ReadCloser, int64, error) { return pr, 10, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	go pw.Write([]byte("01234"))
	first := make([]byte, 5)
	if _, err := io.ReadFull(h, first); err != nil || string(first) != "01234" {
		t.Fatalf("first half = %q, %v", first, err)
	}
	go func() { pw.Write([]byte("56789")); pw.Close() }()
	if _, err := h.Seek(8, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if rest, err := io.ReadAll(h); err != nil || string(rest) != "89" {
		t.Fatalf("after seek = %q, %v", rest, err)
	}
}

func TestFailedDownloadIsRetriedNextTime(t *testing.T) {
	p := newPool(t, t.TempDir(), 1000)
	boom := errors.New("boom")
	if _, err := p.Open(t.Context(), "k", func(context.Context) (io.ReadCloser, int64, error) { return nil, 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// A download cut short must surface as an error, not as a short file.
	h, err := p.Open(t.Context(), "k", func(context.Context) (io.ReadCloser, int64, error) {
		return io.NopCloser(bytes.NewReader(blob(10, 'x'))), 50, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(h); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated read err = %v", err)
	}
	h.Close()
	settle(t, func() bool { return p.Stats().Used == 0 })
	if got := get(t, p, "k", static(blob(50, 'y'), nil)); len(got) != 50 {
		t.Fatalf("got %d bytes", len(got))
	}
}

func TestAbandonedDownloadIsCancelled(t *testing.T) {
	old := abandonAfter
	abandonAfter = 20 * time.Millisecond
	defer func() { abandonAfter = old }()

	p := newPool(t, t.TempDir(), 1000)
	cancelled := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	h, err := p.Open(ctx, "k", func(fctx context.Context) (io.ReadCloser, int64, error) {
		pr, pw := io.Pipe()
		context.AfterFunc(fctx, func() { pw.CloseWithError(fctx.Err()); close(cancelled) })
		return pr, 100, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	h.Close()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("download kept running with no readers")
	}
	settle(t, func() bool { return p.Stats().Files == 0 })
}

func TestReopenKeepsFilesOrderAndDropsPartials(t *testing.T) {
	dir := t.TempDir()
	p := newPool(t, dir, 1000)
	for _, k := range []string{"old", "new"} {
		get(t, p, k, static(blob(300, k[0]), nil))
		settle(t, idle(p))
	}
	// Age "old" explicitly: file times are too coarse to rely on here.
	p.mu.Lock()
	oldest := p.lru.Back().Value.(*entry).path
	p.mu.Unlock()
	past := time.Now().Add(-time.Hour)
	os.Chtimes(oldest, past, past)
	partial := filepath.Join(dir, "ab", "abcd.500")
	os.MkdirAll(filepath.Dir(partial), 0o755)
	os.WriteFile(partial, blob(20, 'p'), 0o644)

	p = newPool(t, dir, 400) // reopened with a lower cap
	if s := p.Stats(); s.Files != 1 || s.Used != 300 {
		t.Fatalf("stats = %+v", s)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatal("partial file survived")
	}
	var calls atomic.Int32
	get(t, p, "new", static(nil, &calls))
	if calls.Load() != 0 {
		t.Fatal("the newer file should have survived the trim")
	}
}

func TestUnknownSizeIsSpooled(t *testing.T) {
	dir := t.TempDir()
	p := newPool(t, dir, 1000)
	got := get(t, p, "k", func(context.Context) (io.ReadCloser, int64, error) {
		return io.NopCloser(bytes.NewReader(blob(123, 'u'))), -1, nil
	})
	if len(got) != 123 {
		t.Fatalf("got %d bytes", len(got))
	}
	settle(t, func() bool { return diskBytes(t, dir) == 123 })
}

func TestPrefetchingIsNotAHitOrAMiss(t *testing.T) {
	p := newPool(t, t.TempDir(), 1<<20)
	ahead := Prefetch(t.Context())
	h, err := p.Open(ahead, "a", static(blob(100, 'a'), nil))
	if err != nil {
		t.Fatal(err)
	}
	if !h.Missed() {
		t.Error("the first open did not start a download")
	}
	if err := h.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.Close()
	h, err = p.Open(ahead, "a", static(blob(100, 'a'), nil))
	if err != nil {
		t.Fatal(err)
	}
	if h.Missed() {
		t.Error("a cached file was fetched again")
	}
	h.Close()
	if s := p.Stats(); s.Hits != 0 || s.Misses != 0 || s.Prefetched != 1 || s.Files != 1 {
		t.Errorf("stats %+v", s)
	}
	if got := get(t, p, "a", static(nil, nil)); len(got) != 100 {
		t.Errorf("read %d bytes", len(got))
	}
	if s := p.Stats(); s.Hits != 1 {
		t.Errorf("asking for it after the prefetch: %+v", s)
	}
}

func TestWaitReportsAFailedDownload(t *testing.T) {
	// Not t.TempDir: the download that never ends is still writing when the
	// test does, and Windows cannot remove an open file.
	dir, err := os.MkdirTemp("", "cache")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := newPool(t, dir, 1<<20)
	gate := make(chan struct{})
	h, err := p.Open(t.Context(), "x", func(context.Context) (io.ReadCloser, int64, error) {
		pr, pw := io.Pipe()
		go func() {
			pw.Write(blob(10, 'x'))
			<-gate
			pw.CloseWithError(errors.New("cut off"))
		}()
		return pr, 100, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	close(gate)
	if err := h.Wait(t.Context()); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("wait: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h2, err := p.Open(t.Context(), "y", func(ctx context.Context) (io.ReadCloser, int64, error) {
		pr, _ := io.Pipe() // never sends anything
		context.AfterFunc(ctx, func() { pr.Close() })
		return pr, 100, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if err := h2.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("wait with a cancelled context: %v", err)
	}
}

// OpenComplete opens only a file the pool holds whole: not one it lacks, and
// not one still downloading. It never fetches.
func TestOpenCompleteWaitsForTheWholeFile(t *testing.T) {
	p := newPool(t, t.TempDir(), 1000)
	if _, ok := p.OpenComplete(t.Context(), "f"); ok {
		t.Fatal("a file the pool never saw")
	}

	pr, pw := io.Pipe()
	h, err := p.Open(t.Context(), "f", func(context.Context) (io.ReadCloser, int64, error) { return pr, 10, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	pw.Write([]byte("01234"))
	if _, ok := p.OpenComplete(t.Context(), "f"); ok {
		t.Fatal("a file half downloaded")
	}

	pw.Write([]byte("56789"))
	pw.Close()
	if err := h.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	settle(t, idle(p))
	c, ok := p.OpenComplete(t.Context(), "f")
	if !ok {
		t.Fatal("a file downloaded whole")
	}
	defer c.Close()
	if _, err := c.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if rest, err := io.ReadAll(c); err != nil || string(rest) != "6789" {
		t.Fatalf("read %q, %v", rest, err)
	}
	if hits := p.Stats().Hits; hits != 1 {
		t.Errorf("hits = %d, want 1", hits)
	}
}
