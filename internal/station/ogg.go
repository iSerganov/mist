package station

import (
	"bytes"
	"encoding/binary"
	"errors"
)

const oggHeaderSize = 27

var errNotOgg = errors.New("station: stream is not Ogg")

// page is one Ogg page as the muxer wrote it. granule is the sample
// position its last finished packet ends at, -1 when none ends on it.
type page struct {
	data    []byte
	granule int64
	rate    int
}

// pageSplitter cuts the bytes written to it into whole Ogg pages and
// hands each to sink in order, stamped with the stream's sample rate.
type pageSplitter struct {
	sink func(page) error
	buf  []byte
	rate int
}

func (s *pageSplitter) Write(p []byte) (int, error) {
	s.buf = append(s.buf, p...)
	for {
		n, err := pageLen(s.buf)
		if err != nil || n == 0 {
			return len(p), err
		}
		pg := page{data: bytes.Clone(s.buf[:n]), granule: int64(binary.LittleEndian.Uint64(s.buf[6:14]))}
		s.buf = s.buf[n:]
		if s.rate == 0 {
			s.rate = vorbisRate(pg.data)
		}
		pg.rate = s.rate
		if err := s.sink(pg); err != nil {
			return len(p), err
		}
	}
}

// pageLen returns the size of the page b starts with, or 0 while b holds
// only part of it.
func pageLen(b []byte) (int, error) {
	if len(b) >= 4 && string(b[:4]) != "OggS" {
		return 0, errNotOgg
	}
	if len(b) < oggHeaderSize || len(b) < oggHeaderSize+int(b[26]) {
		return 0, nil
	}
	n := oggHeaderSize + int(b[26])
	for _, l := range b[oggHeaderSize:n] {
		n += int(l)
	}
	if len(b) < n {
		return 0, nil
	}
	return n, nil
}

// vorbisRate reads the sample rate from the Vorbis identification header,
// which a stream's first page holds alone: type, "vorbis", version,
// channels, then the rate.
func vorbisRate(first []byte) int {
	id := first[oggHeaderSize+int(first[26]):]
	return int(binary.LittleEndian.Uint32(id[12:16]))
}
