package station

import (
	"context"
	"io"
	"sync"

	"github.com/iSerganov/mist"
	"github.com/iSerganov/mist/internal/frame"
)

// Ring holds one encoded stream for all its listeners: the header pages
// for good, and the audio pages from the previous stego frame's start on.
// Each listener is a Cursor into it, so a listener costs a write, never an
// encode.
type Ring struct {
	mu      sync.Mutex
	headers [][]byte
	pages   []page
	first   int64   // sequence number of pages[0]
	starts  []int64 // sequence numbers of the last two frame starts
	last    int64   // latest granule seen
	wake    chan struct{}
	closed  bool
}

// NewRing returns an empty Ring.
func NewRing() *Ring { return &Ring{wake: make(chan struct{})} }

// add appends pg. Header pages are the ones before the first audio page,
// the first with a sample position.
func (r *Ring) add(pg page) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.signal()
	if len(r.pages) == 0 && pg.granule == 0 {
		r.headers = append(r.headers, pg.data)
		return nil
	}
	seq := r.first + int64(len(r.pages))
	if len(r.pages) == 0 {
		r.markStart(seq)
	} else if pg.granule >= 0 && frameOf(pg, pg.granule) > frameOf(pg, r.last) {
		// The page before may hold the first half of the frame's first packet.
		r.markStart(seq - 1)
	}
	r.last = max(r.last, pg.granule)
	r.pages = append(r.pages, pg)
	return nil
}

func frameOf(pg page, granule int64) int64 {
	return granule / int64(frame.Params{SampleRate: pg.rate, Duration: mist.FrameDuration}.Samples())
}

func (r *Ring) markStart(seq int64) {
	r.starts = append(r.starts, seq)
	if len(r.starts) > 2 {
		r.starts = r.starts[len(r.starts)-2:]
		r.pages = append([]page(nil), r.pages[r.starts[0]-r.first:]...)
		r.first = r.starts[0]
	}
}

func (r *Ring) signal() {
	close(r.wake)
	r.wake = make(chan struct{})
}

// Close ends the stream: a Cursor returns io.EOF once it has sent the rest.
func (r *Ring) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.signal()
}

// Subscribe returns a Cursor that starts with the header pages, then
// audio from the latest frame start.
func (r *Ring) Subscribe() *Cursor { return &Cursor{r: r, seq: -1} }

// Cursor is one listener's place in a Ring.
type Cursor struct {
	r      *Ring
	header int
	seq    int64
}

// Next waits for the next page to send, skipping to the latest frame
// start once the Ring has dropped the Cursor's place.
func (c *Cursor) Next(ctx context.Context) ([]byte, error) {
	for {
		data, wake, err := c.r.next(c)
		if data != nil || err != nil {
			return data, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wake:
		}
	}
}

func (r *Ring) next(c *Cursor) ([]byte, <-chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.header < len(r.headers) {
		c.header++
		return r.headers[c.header-1], nil, nil
	}
	if len(r.starts) > 0 && c.seq < r.first {
		c.seq = r.starts[len(r.starts)-1]
	}
	if i := c.seq - r.first; i >= 0 && i < int64(len(r.pages)) {
		c.seq++
		return r.pages[i].data, nil, nil
	}
	if r.closed {
		return nil, nil, io.EOF
	}
	return nil, r.wake, nil
}
