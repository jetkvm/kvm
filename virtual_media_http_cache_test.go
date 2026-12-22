package kvm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/psanford/httpreadat"
)

type testImageOrigin struct {
	*httptest.Server
	image    []byte
	requests atomic.Int64
	sent     atomic.Int64
	fault    atomic.Pointer[http.HandlerFunc]
}

type countingResponseWriter struct {
	http.ResponseWriter
	sent *atomic.Int64
}

func (w countingResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.sent.Add(int64(n))
	return n, err
}

func newTestImageOrigin(t *testing.T, size int) *testImageOrigin {
	t.Helper()
	o := &testImageOrigin{image: make([]byte, size)}
	_, _ = rand.NewChaCha8([32]byte{}).Read(o.image)
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.requests.Add(1)
		if fault := o.fault.Load(); fault != nil {
			(*fault)(w, r)
			return
		}
		http.ServeContent(countingResponseWriter{w, &o.sent}, r, "", time.Time{}, bytes.NewReader(o.image))
	}))
	t.Cleanup(o.Close)
	return o
}

func (o *testImageOrigin) mount(t *testing.T) *httpMediaReader {
	t.Helper()
	r := newHTTPMediaReader(o.URL, int64(len(o.image)))
	t.Cleanup(r.Close)
	return r
}

func (o *testImageOrigin) checkRead(t *testing.T, r io.ReaderAt, off int64, size int) {
	t.Helper()
	p := make([]byte, size)
	n, err := r.ReadAt(p, off)
	if n != size || err != nil {
		t.Errorf("ReadAt(%d bytes, %d) = %d, %v", size, off, n, err)
		return
	}
	if !bytes.Equal(p, o.image[off:off+int64(size)]) {
		t.Errorf("ReadAt(%d bytes, %d) returned wrong data", size, off)
	}
}

func checkSameRead(t *testing.T, got, want io.ReaderAt, off int64, size int) {
	t.Helper()
	gotData, wantData := make([]byte, size), make([]byte, size)
	gotN, gotErr := got.ReadAt(gotData, off)
	wantN, wantErr := want.ReadAt(wantData, off)
	if gotN != wantN || (gotErr == nil) != (wantErr == nil) || (gotErr == io.EOF) != (wantErr == io.EOF) {
		t.Fatalf("ReadAt(%d bytes, %d) = %d, %v; uncached reader returns %d, %v", size, off, gotN, gotErr, wantN, wantErr)
	}
	if !bytes.Equal(gotData[:gotN], wantData[:wantN]) {
		t.Fatalf("ReadAt(%d bytes, %d) data differs from the uncached reader", size, off)
	}
}

func TestHTTPMediaReaderMatchesUncachedReader(t *testing.T) {
	const block = httpCacheBlockSize
	const run = httpCacheMaxRunBlocks * block

	for _, size := range []int{1, 4096, block, block + 1, 5*block + 1234, 2*run + 4096} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			origin := newTestImageOrigin(t, size)
			cached, uncached := origin.mount(t), httpreadat.New(origin.URL)
			end := int64(size)
			check := func(off int64, n int) {
				t.Helper()
				if off >= end && n > 0 {
					// httpreadat alone returns the body of the 416 response as data.
					checkSameRead(t, cached, bytes.NewReader(origin.image), off, n)
					return
				}
				checkSameRead(t, cached, uncached, off, n)
			}

			for _, off := range []int64{0, 1, block - 1, block, block + 1, end - 4096, end - 1, end, end + 1, end + block} {
				for _, n := range []int{0, 1, 2, 4096, block, 2*block + 2, run, run + 1} {
					if off >= 0 {
						check(off, n)
					}
				}
			}
			rng := rand.New(rand.NewPCG(1, 2))
			for range 300 {
				check(rng.Int64N(end+block), rng.IntN(3*block))
			}
		})
	}
}

func TestHTTPMediaReaderSequentialReadAhead(t *testing.T) {
	const size, readSize = 8 << 20, 4096
	origin := newTestImageOrigin(t, size)
	reader := origin.mount(t)

	for off := int64(0); off < size; off += readSize {
		origin.checkRead(t, reader, off, readSize)
	}
	if got := origin.requests.Load(); got > 20 {
		t.Errorf("%d origin requests for %d sequential reads", got, size/readSize)
	}
	if got := origin.sent.Load(); got != size {
		t.Errorf("origin sent %d bytes for a %d byte scan", got, size)
	}
}

func TestHTTPMediaReaderRandomReadsDoNotReadAhead(t *testing.T) {
	origin := newTestImageOrigin(t, 64*httpCacheBlockSize)
	reader := origin.mount(t)

	blocks := []int64{40, 3, 27, 11, 60, 19}
	for range 5 {
		for _, block := range blocks {
			origin.checkRead(t, reader, block*httpCacheBlockSize+512, 4096)
		}
	}
	if got := origin.requests.Load(); got != int64(len(blocks)) {
		t.Errorf("%d origin requests, want one per block (%d)", got, len(blocks))
	}
	if got, want := origin.sent.Load(), int64(len(blocks)*httpCacheBlockSize); got != want {
		t.Errorf("origin sent %d bytes, want %d", got, want)
	}
}

func TestHTTPMediaReaderCoalescesSpanningRead(t *testing.T) {
	origin := newTestImageOrigin(t, 32*httpCacheBlockSize)
	reader := origin.mount(t)

	origin.checkRead(t, reader, 5*httpCacheBlockSize-100, 4*httpCacheBlockSize)
	if got := origin.requests.Load(); got != 1 {
		t.Errorf("%d origin requests for one read spanning blocks, want 1", got)
	}
}

func TestHTTPMediaReaderEvictsLeastRecentlyUsed(t *testing.T) {
	origin := newTestImageOrigin(t, 2*httpCacheMaxBlocks*httpCacheBlockSize)
	reader := origin.mount(t)
	readBlock := func(block int64) (requests int64) {
		before := origin.requests.Load()
		origin.checkRead(t, reader, block*httpCacheBlockSize, 4096)
		return origin.requests.Load() - before
	}

	// Descending order keeps read-ahead out of the picture.
	hot := int64(2*httpCacheMaxBlocks - 1)
	for block := hot; block >= 0; block-- {
		readBlock(block)
		readBlock(hot)
	}
	if readBlock(hot) != 0 {
		t.Error("recently used block was evicted")
	}
	for block := int64(0); block < httpCacheMaxBlocks-1; block++ {
		if readBlock(block) != 0 {
			t.Fatalf("block %d was evicted while the cache had room for it", block)
		}
	}
	if readBlock(httpCacheMaxBlocks) != 1 {
		t.Error("cache kept more blocks than its limit")
	}
}

func TestHTTPMediaReaderDoesNotCacheFailures(t *testing.T) {
	garbage := bytes.Repeat([]byte("error"), httpCacheBlockSize)
	garbagePage := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write(garbage)
		}
	}
	faults := map[string]struct {
		handler  http.HandlerFunc
		rejected bool // httpreadat alone returns the garbage as data
	}{
		"server error page":     {garbagePage(http.StatusInternalServerError), true},
		"client error page":     {garbagePage(http.StatusNotFound), true},
		"range not satisfiable": {garbagePage(http.StatusRequestedRangeNotSatisfiable), true},
		"range ignored":         {garbagePage(http.StatusOK), true},
		"wrong range": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes 0-65535/65536")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(garbage)
		}, true},
		"dropped connection": {func(w http.ResponseWriter, r *http.Request) {
			panic(http.ErrAbortHandler)
		}, false},
		"partial content without a range": {garbagePage(http.StatusPartialContent), true},
		"redirect without a location":     {garbagePage(http.StatusFound), true},
		"truncated body": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes 16384-20479/65536")
			w.Header().Set("Content-Length", "4096")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(garbage[:100])
		}, false},
		"empty body": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes 16384-20479/65536")
			w.WriteHeader(http.StatusPartialContent)
		}, false},
	}
	for name, fault := range faults {
		t.Run(name, func(t *testing.T) {
			origin := newTestImageOrigin(t, 4*httpCacheBlockSize)
			reader := origin.mount(t)

			origin.fault.Store(&fault.handler)
			if fault.rejected {
				if n, err := reader.ReadAt(make([]byte, 4096), httpCacheBlockSize); n != 0 || err == nil {
					t.Errorf("ReadAt = %d, %v; want an error and no data", n, err)
				}
			} else {
				checkSameRead(t, reader, httpreadat.New(origin.URL), httpCacheBlockSize, 4096)
			}

			origin.fault.Store(nil)
			for off := int64(0); off < int64(len(origin.image)); off += 4096 {
				origin.checkRead(t, reader, off, 4096)
			}
		})
	}
}

func TestHTTPMediaReaderSurvivesFailedReadAhead(t *testing.T) {
	origin := newTestImageOrigin(t, 8*httpCacheBlockSize)
	reader := origin.mount(t)
	fault := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var start, end int64
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || end-start >= httpCacheBlockSize {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(origin.image))
	})
	origin.fault.Store(&fault)

	for off := int64(0); off < int64(len(origin.image)); off += 4096 {
		origin.checkRead(t, reader, off, 4096)
	}
}

func TestHTTPMediaReaderConcurrentReads(t *testing.T) {
	const size = 3 * httpCacheMaxBlocks * httpCacheBlockSize
	origin := newTestImageOrigin(t, size)
	cache := newHTTPBlockCache(context.Background(), httpreadat.New(origin.URL), size)
	reader := httpreadat.New(origin.URL, httpreadat.WithCacheHandler(cache))

	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			rng := rand.New(rand.NewPCG(1, uint64(worker)))
			for i := range 200 {
				off := int64(worker*size/8+i*16384) % size
				if worker%2 == 0 {
					off = rng.Int64N(size - 16384)
				}
				origin.checkRead(t, reader, off, 16384)

				cache.mu.Lock()
				held := cap(cache.buf)
				for _, block := range cache.blocks {
					held += cap(block.data)
				}
				cache.mu.Unlock()
				if limit := (httpCacheMaxBlocks + httpCacheMaxRunBlocks) * httpCacheBlockSize; held > limit {
					t.Errorf("cache holds %d bytes, limit %d", held, limit)
				}
			}
		})
	}
	wg.Wait()
}

func TestHTTPMediaReaderFollowsRedirects(t *testing.T) {
	origin := newTestImageOrigin(t, 4*httpCacheBlockSize)
	redirect := httptest.NewServer(http.RedirectHandler(origin.URL, http.StatusFound))
	t.Cleanup(redirect.Close)
	reader := newHTTPMediaReader(redirect.URL, int64(len(origin.image)))
	t.Cleanup(reader.Close)

	origin.checkRead(t, reader, httpCacheBlockSize, 4096)
}

func TestPartialContentTransportTimesOutInABody(t *testing.T) {
	origin := newTestImageOrigin(t, httpCacheBlockSize)
	fault := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 0-4095/16384")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(origin.image[:100])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	origin.fault.Store(&fault)

	reader := httpreadat.New(origin.URL, httpreadat.WithRoundTripper(partialContentTransport{t.Context(), 100 * time.Millisecond}))
	if _, err := reader.ReadAt(make([]byte, 4096), 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("read of a stalled body returned %v", err)
	}
}

func TestHTTPMediaReaderCloseAbortsFetch(t *testing.T) {
	origin := newTestImageOrigin(t, 8*httpCacheBlockSize)
	reader := origin.mount(t)
	started := make(chan struct{})
	fault := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	origin.fault.Store(&fault)

	result := make(chan error)
	go func() {
		_, err := reader.ReadAt(make([]byte, 4096), 0)
		result <- err
	}()
	<-started
	reader.Close()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("read interrupted by Close returned %v", err)
	}

	origin.fault.Store(nil)
	for _, off := range []int64{0, 4 * httpCacheBlockSize, int64(len(origin.image))} {
		if _, err := reader.ReadAt(make([]byte, 4096), off); !errors.Is(err, context.Canceled) {
			t.Errorf("read at %d after Close returned %v", off, err)
		}
	}
	if got := origin.requests.Load(); got != 1 {
		t.Errorf("%d origin requests, want none after Close", got-1)
	}
}

func TestHTTPMediaReaderCloseAbortsFallback(t *testing.T) {
	origin := newTestImageOrigin(t, 8*httpCacheBlockSize)
	reader := origin.mount(t)
	started := make(chan struct{})
	fault := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin.requests.Load() == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		close(started)
		<-r.Context().Done()
	})
	origin.fault.Store(&fault)

	result := make(chan error)
	go func() {
		_, err := reader.ReadAt(make([]byte, 4096), 0)
		result <- err
	}()
	<-started
	reader.Close()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("fallback read interrupted by Close returned %v", err)
	}
}

func TestRemoteImageBackendReadsRacingReaderRemoval(t *testing.T) {
	origin := newTestImageOrigin(t, 64*httpCacheBlockSize)
	swapReader := func(state *VirtualMediaState, reader *httpMediaReader) (*VirtualMediaState, *httpMediaReader) {
		virtualMediaStateMutex.Lock()
		defer virtualMediaStateMutex.Unlock()
		oldState, oldReader := currentVirtualMediaState, httpRangeReader
		currentVirtualMediaState, httpRangeReader = state, reader
		return oldState, oldReader
	}
	state := &VirtualMediaState{Source: HTTP, Size: int64(len(origin.image))}
	reader := origin.mount(t)
	savedState, savedReader := swapReader(state, reader)
	t.Cleanup(func() { swapReader(savedState, savedReader) })

	origin.checkRead(t, remoteImageBackend{}, 0, 4096)

	firstRead := make(chan struct{})
	readsStopped := make(chan struct{})
	go func() {
		defer close(readsStopped)
		p := make([]byte, 4096)
		for off := int64(0); ; off = (off + httpCacheBlockSize) % int64(len(origin.image)) {
			_, err := remoteImageBackend{}.ReadAt(p, off)
			if off == 0 {
				select {
				case <-firstRead:
				default:
					close(firstRead)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	<-firstRead
	swapReader(state, nil)
	reader.Close()
	<-readsStopped

	if _, err := (remoteImageBackend{}).ReadAt(make([]byte, 4096), 0); err == nil {
		t.Error("read without a reader succeeded")
	}
}
