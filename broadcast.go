package mist

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// Program is what a broadcast plays and what it says. Next returns the
// next track's path or URL, or io.EOF when none is left. Message returns
// the payload for the stego frame about to be written, and may be called
// from a goroutine other than Broadcast's own.
type Program interface {
	Next(ctx context.Context) (string, error)
	Message() Payload
}

// Broadcast plays p's tracks back to back as one Ogg Vorbis stream written
// to dst, sealing p's current message whole into every stego frame that
// holds it; one too large for a frame leaves that frame filler. Every
// track must share the first one's rate and channel count. Cancelling ctx
// flushes the stream and returns nil.
func (e *Emitter) Broadcast(ctx context.Context, p Program, dst io.Writer) error {
	switch {
	case e == nil || len(e.pub) != PublicKeySize:
		return ErrInvalidKey
	case p == nil || dst == nil:
		return ErrInvalidSource
	case e.target.Lossless:
		return fmt.Errorf("%w: a broadcast is Ogg Vorbis only", ErrUnsupportedCodec)
	case ctx.Err() != nil:
		return ctx.Err()
	}
	plan := livePlan{message: p.Message, sender: e.senderPriv}
	return e.run(ctx, programTracks(ctx, p), pass{dst: dst, place: plan})
}

// programTracks opens p's tracks as live carriers: a cancelled ctx ends the
// one playing as its end of stream would, and asks for no more.
func programTracks(ctx context.Context, p Program) tracks {
	return func() (input, error) {
		src, err := p.Next(ctx)
		if ctx.Err() != nil || errors.Is(err, io.EOF) {
			return input{}, io.EOF
		}
		if err != nil {
			return input{}, err
		}
		c, err := openPath(ctx, src)
		c.live = true
		return c, err
	}
}

// livePlan places the message whole, never spanned, wherever it fits.
type livePlan struct {
	message func() Payload
	sender  []byte
}

func (l livePlan) place(room int) []byte {
	plain, err := marshalPlain(l.message(), l.sender)
	if err != nil || !fits(plain, room) {
		return nil
	}
	return plain
}
