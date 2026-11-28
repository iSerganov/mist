// Package station is a single-mount Mist radio station: a playlist
// encoded once into Ogg Vorbis that carries the current message, served
// over HTTP to every listener from one shared Ring.
package station

import (
	"context"
	"io"
	"sync/atomic"

	"github.com/iSerganov/mist"
)

// Broadcaster encodes a program into one stream, as *mist.Emitter does.
type Broadcaster interface {
	Broadcast(ctx context.Context, p mist.Program, dst io.Writer) error
}

// Playlist says what plays next, as *Folder does.
type Playlist interface {
	Next(ctx context.Context) (string, error)
}

// Station is a mist.Program: it plays a Playlist through a Broadcaster
// into its Ring, carrying a message an admin can change while it plays.
type Station struct {
	Playlist
	caster  Broadcaster
	ring    *Ring
	message atomic.Pointer[mist.Payload]
}

// New returns a Station that starts out saying message.
func New(caster Broadcaster, tracks Playlist, message mist.Payload) *Station {
	s := &Station{Playlist: tracks, caster: caster, ring: NewRing()}
	s.SetMessage(message)
	return s
}

// Run broadcasts at the pace listeners play until ctx is cancelled or the
// broadcast fails, then ends every listener's stream. Call it once.
func (s *Station) Run(ctx context.Context) error {
	defer s.ring.Close()
	pace := &pacer{ctx: ctx, next: s.ring.add}
	return s.caster.Broadcast(ctx, s, &pageSplitter{sink: pace.send})
}

// Message returns the payload the next stego frame carries.
func (s *Station) Message() mist.Payload { return *s.message.Load() }

// SetMessage replaces the message from the next stego frame on.
func (s *Station) SetMessage(p mist.Payload) { s.message.Store(&p) }
