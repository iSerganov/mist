package station

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type RingSuite struct {
	suite.Suite
}

func TestRingSuite(t *testing.T) { suite.Run(t, new(RingSuite)) }

// ring returns a Ring fed the header pages and n audio pages of 200
// samples, and the writer that feeds it more.
func (s *RingSuite) ring(n int) (*Ring, *pageSplitter) {
	r := NewRing()
	w := &pageSplitter{sink: r.add}
	s.feed(w, append(headerPages(), audioPages(0, 200, n)...)...)
	return r, w
}

// Frames start at 800, 1600, 2400. A frame's first packet may begin on the
// page before the one that crosses into it, so a listener joins there.
func (s *RingSuite) TestListenerJoinsAtTheLatestFrameStart() {
	tests := []struct {
		title     string
		pages     int
		wantFirst int64
	}{
		{"during the first frame, at the stream's start", 2, 200},
		{"during the second frame, at the page before it began", 5, 600},
		{"three frames in, with older frames dropped", 12, 2200},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			r, _ := s.ring(tc.pages)
			got := s.take(r.Subscribe(), 3)
			s.Equal(headerPages(), got[:2], "every listener needs the codec headers first")
			s.Equal(tc.wantFirst, granuleOf(got[2]))
		})
	}
}

// A listener reading slower than the stream must not pin memory: once the
// Ring has dropped its place, it jumps to the latest frame start.
func (s *RingSuite) TestLaggingListenerSkipsOnlyWhatTheRingDropped() {
	tests := []struct {
		title string
		more  int
		want  int64
	}{
		{"still inside what the ring holds, it reads on", 4, 400},
		{"behind what the ring holds, it skips ahead", 10, 2200},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			r, w := s.ring(2)
			cur := r.Subscribe()
			s.take(cur, 3)

			s.feed(w, audioPages(400, 200, tc.more)...)
			s.Equal(tc.want, granuleOf(s.take(cur, 1)[0]))
		})
	}
}

func (s *RingSuite) TestClosedRingDrainsThenEnds() {
	r, _ := s.ring(3)
	cur := r.Subscribe()
	r.Close()

	s.take(cur, 5)
	_, err := cur.Next(context.Background())
	s.ErrorIs(err, io.EOF)
}

// testRate makes a stego frame 800 samples long.
const testRate = 100

// oggPage builds a page holding body as one packet that ends on it.
func oggPage(granule int64, body []byte) []byte {
	segs := bytes.Repeat([]byte{255}, len(body)/255)
	h := make([]byte, oggHeaderSize)
	copy(h, "OggS")
	binary.LittleEndian.PutUint64(h[6:], uint64(granule))
	h[26] = byte(len(segs) + 1)
	return append(append(append(h, segs...), byte(len(body)%255)), body...)
}

// headerPages are a Vorbis identification page at testRate and a comment page.
func headerPages() [][]byte {
	id := make([]byte, 30)
	id[0] = 1
	copy(id[1:], "vorbis")
	binary.LittleEndian.PutUint32(id[12:], testRate)
	return [][]byte{oggPage(0, id), oggPage(0, []byte("\x03vorbis comments"))}
}

// audioPages builds n pages of step samples, the first ending at from+step.
func audioPages(from, step int64, n int) [][]byte {
	pages := make([][]byte, n)
	for i := range pages {
		g := from + step*int64(i+1)
		pages[i] = oggPage(g, fmt.Appendf(nil, "audio to %d", g))
	}
	return pages
}

func granuleOf(p []byte) int64 { return int64(binary.LittleEndian.Uint64(p[6:14])) }

// feed writes pages through the splitter a station uses, 13 bytes at a
// time: the muxer flushes in arbitrary chunks, page headers cut included.
func (s *RingSuite) feed(w *pageSplitter, pages ...[]byte) {
	b := bytes.Join(pages, nil)
	for i := 0; i < len(b); i += 13 {
		_, err := w.Write(b[i:min(i+13, len(b))])
		s.Require().NoError(err)
	}
}

// take reads n pages from c, failing rather than waiting for ever.
func (s *RingSuite) take(c *Cursor, n int) [][]byte {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := make([][]byte, n)
	for i := range out {
		pg, err := c.Next(ctx)
		s.Require().NoError(err)
		out[i] = pg
	}
	return out
}
