package kvm

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jetkvm/kvm/internal/sync"

	"github.com/psanford/httpreadat"
)

// Each mount holds at most httpCacheMaxBlocks cached blocks plus one fetch
// buffer of httpCacheMaxRunBlocks blocks: 4 MiB in total. Larger blocks slow
// down random reads on a 100 Mbit/s link without speeding up sequential ones.
const (
	httpCacheBlockSize    = 16 * 1024
	httpCacheMaxBlocks    = 192
	httpCacheMaxRunBlocks = 64

	// A read waits for its whole fetch, so read-ahead shrinks on slow links.
	httpCacheSlowFetch = time.Second

	// A failed fetch is tried once more as the original read, so a read of a
	// stalled origin fails after twice this time.
	httpRequestTimeout = 30 * time.Second
)

// httpMediaReader reads a remote image through a block cache. The image must
// not change while it is mounted: cached blocks are not revalidated.
type httpMediaReader struct {
	*httpreadat.RangeReader
	cancel context.CancelFunc
}

func newHTTPMediaReader(url string, size int64) *httpMediaReader {
	ctx, cancel := context.WithCancel(context.Background())
	transport := httpreadat.WithRoundTripper(partialContentTransport{ctx, httpRequestTimeout})
	return &httpMediaReader{
		RangeReader: httpreadat.New(url,
			transport,
			httpreadat.WithCacheHandler(newHTTPBlockCache(ctx, httpreadat.New(url, transport), size)),
		),
		cancel: cancel,
	}
}

// Close aborts any request in progress and prevents further ones.
func (r *httpMediaReader) Close() {
	r.cancel()
}

// partialContentTransport rejects responses that do not hold the requested
// range. httpreadat ignores the status, so an error page would otherwise be
// read as image data. A 416 response loses its body and thus reads as EOF.
type partialContentTransport struct {
	ctx     context.Context
	timeout time.Duration
}

func (t partialContentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(t.ctx, t.timeout)
	resp, err := http.DefaultTransport.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		_ = resp.Body.Close()
		resp.Body = http.NoBody
		return resp, nil
	}
	if err := checkRangeResponse(req, resp); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// cancelOnClose keeps the deadline of a request active while its body is read.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func checkRangeResponse(req *http.Request, resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if resp.Header.Get("Location") != "" {
			return nil
		}
	}
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("unexpected range response: %s", resp.Status)
	}
	want, got := req.Header.Get("Range"), resp.Header.Get("Content-Range")
	start, _, _ := strings.Cut(strings.TrimPrefix(want, "bytes="), "-")
	if !strings.HasPrefix(strings.ToLower(got), "bytes "+start+"-") {
		return fmt.Errorf("requested %s, got %q", want, got)
	}
	return nil
}

type cachedBlock struct {
	index    int64
	lastUsed uint64
	data     []byte
}

type httpBlockCache struct {
	ctx    context.Context
	origin io.ReaderAt
	size   int64

	mu     sync.Mutex
	blocks []cachedBlock
	clock  uint64
	buf    []byte

	next      int64
	window    int64
	lastFetch time.Duration
}

func newHTTPBlockCache(ctx context.Context, origin io.ReaderAt, size int64) *httpBlockCache {
	return &httpBlockCache{
		ctx:    ctx,
		origin: origin,
		size:   size,
		next:   -1,
		buf:    make([]byte, httpCacheMaxRunBlocks*httpCacheBlockSize),
	}
}

// Get replays any read the cache cannot fully serve as the original request,
// so short reads, EOF and errors are those of the origin reader.
func (c *httpBlockCache) Get(p []byte, off int64, fetcher io.ReaderAt) (int, error) {
	cacheable := len(p) > 0 && len(p) <= len(c.buf) && off >= 0 && off <= c.size-int64(len(p))
	if cacheable && c.read(p, off, fetcher) {
		return len(p), nil
	}
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.origin.ReadAt(p, off)
}

func (c *httpBlockCache) read(p []byte, off int64, fetcher io.ReaderAt) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	last := (off + int64(len(p)) - 1) / httpCacheBlockSize
	for len(p) > 0 {
		index := off / httpCacheBlockSize
		block := c.find(index)
		if block == nil {
			c.fetch(index, last-index+1, fetcher)
			if block = c.find(index); block == nil {
				return false
			}
		} else if index == c.next {
			c.next++
		}
		c.clock++
		block.lastUsed = c.clock

		n := copy(p, block.data[off%httpCacheBlockSize:])
		p = p[n:]
		off += int64(n)
	}
	return true
}

func (c *httpBlockCache) find(index int64) *cachedBlock {
	for i := range c.blocks {
		if c.blocks[i].index == index {
			return &c.blocks[i]
		}
	}
	return nil
}

// fetch loads the needed blocks from index on in one request, extended by
// read-ahead when index continues the previous fetch.
func (c *httpBlockCache) fetch(index, needed int64, fetcher io.ReaderAt) {
	switch {
	case index != c.next:
		c.window = 1
	case c.lastFetch > httpCacheSlowFetch:
		c.window = max(c.window/2, 1)
	default:
		c.window = min(c.window*2, httpCacheMaxRunBlocks)
	}

	end := index + min(max(needed, c.window), httpCacheMaxRunBlocks)
	for i := index + 1; i < end; i++ {
		if c.find(i) != nil {
			end = i
			break
		}
	}

	start := index * httpCacheBlockSize
	buf := c.buf[:min(end*httpCacheBlockSize, c.size)-start]
	started := time.Now()
	n, err := fetcher.ReadAt(buf, start)
	c.lastFetch = time.Since(started)

	c.next = -1
	if err == nil {
		c.next = end
	}
	for i := index; len(buf) > 0; i++ {
		size := min(len(buf), httpCacheBlockSize)
		if n < size {
			return
		}
		c.store(i, buf[:size])
		buf = buf[size:]
		n -= size
	}
}

func (c *httpBlockCache) store(index int64, data []byte) {
	var block *cachedBlock
	if len(c.blocks) < httpCacheMaxBlocks {
		c.blocks = append(c.blocks, cachedBlock{data: make([]byte, 0, httpCacheBlockSize)})
		block = &c.blocks[len(c.blocks)-1]
	} else {
		block = &c.blocks[0]
		for i := range c.blocks {
			if c.blocks[i].lastUsed < block.lastUsed {
				block = &c.blocks[i]
			}
		}
	}
	c.clock++
	block.index = index
	block.lastUsed = c.clock
	block.data = append(block.data[:0], data...)
}
