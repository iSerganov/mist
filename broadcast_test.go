package mist

import (
	"bytes"
	"context"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type BroadcastSuite struct {
	audioSuite
	pub, priv []byte
}

func TestBroadcastSuite(t *testing.T) {
	t.Parallel()
	suite.Run(t, new(BroadcastSuite))
}

func (s *BroadcastSuite) SetupTest() {
	s.requireLibav()
	var err error
	s.pub, s.priv, err = GenerateKeyPair()
	s.Require().NoError(err)
}

// scriptedProgram plays tracks in order. Frame n says script[n], and the
// last line once the script runs out.
type scriptedProgram struct {
	tracks []string
	script []string
	played int

	mu    sync.Mutex
	asked int
}

func (p *scriptedProgram) Next(context.Context) (string, error) {
	if p.played == len(p.tracks) {
		return "", io.EOF
	}
	p.played++
	return p.tracks[p.played-1], nil
}

func (p *scriptedProgram) Message() Payload {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked++
	return Text(p.script[min(p.asked, len(p.script))-1])
}

func (s *BroadcastSuite) broadcast(ctx context.Context, p Program, opts ...EmitterOption) ([]byte, error) {
	em, err := NewEmitter(s.pub, opts...)
	s.Require().NoError(err)
	var out bytes.Buffer
	err = em.Broadcast(ctx, p, &out)
	return out.Bytes(), err
}

// Frame indices come from timestamps, so they only run on across a track
// join if the stream does, and the message is asked for once per frame, so
// a change can never split one.
func (s *BroadcastSuite) TestEveryFrameCarriesTheMessageOfItsTurn() {
	tests := []struct {
		title  string
		tracks []time.Duration
		script []string
		want   []string
	}{
		{"tracks joined mid-frame play as one stream",
			[]time.Duration{2*FrameDuration + 4*time.Second, 2*FrameDuration + 4*time.Second},
			[]string{"on air"}, []string{"on air", "on air", "on air", "on air", "on air"}},
		{"a message change lands on a frame boundary", []time.Duration{4 * FrameDuration},
			[]string{"before", "before", "after"}, []string{"before", "before", "after", "after"}},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			p := &scriptedProgram{script: tc.script}
			for _, d := range tc.tracks {
				p.tracks = append(p.tracks, s.writeTemp(s.pcmCarrier(d)))
			}
			out, err := s.broadcast(context.Background(), p)
			s.Require().NoError(err)

			res := s.extract(s.priv, out)
			s.Require().Len(res, len(tc.want))
			for i, r := range res {
				s.Equal(int64(i), r.FrameIdx)
				s.Equal(tc.want[i], string(r.Payload.Data))
			}
		})
	}
}

func (s *BroadcastSuite) TestRefusesWhatOneEncoderCannotPlay() {
	short := s.writeTemp(s.pcmCarrier(FrameDuration))
	slower := s.writeTemp(wav(testRate/2, 2, int(FrameDuration.Seconds())*testRate/2))
	tests := []struct {
		title  string
		tracks []string
		opts   []EmitterOption
		want   error
	}{
		{"a track at another sample rate", []string{short, slower}, nil, ErrCarrier},
		{"a lossless rendition", []string{short}, []EmitterOption{WithFormat("flac")}, ErrUnsupportedCodec},
		{"a program with nothing to play", nil, nil, ErrInvalidSource},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			_, err := s.broadcast(context.Background(), &scriptedProgram{tracks: tc.tracks, script: []string{"x"}}, tc.opts...)
			s.ErrorIs(err, tc.want)
		})
	}
}

// A live program only ends by cancellation, which must still leave a
// finished, readable stream rather than an error.
func (s *BroadcastSuite) TestCancellingTheProgramFinishesTheStream() {
	short := s.writeTemp(s.pcmCarrier(FrameDuration + time.Second))
	p := &scriptedProgram{tracks: slices.Repeat([]string{short}, 10), script: []string{"live"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, err := s.broadcast(ctx, p, WithEmitProgress(func(pr Progress) {
		if pr.Done == 3 {
			cancel()
		}
	}))
	s.Require().NoError(err)

	s.GreaterOrEqual(len(s.extract(s.priv, out)), 3)
	s.Less(p.played, 10, "playing stops at the cancel, not at the end of the program")
	_, other, err := GenerateKeyPair()
	s.Require().NoError(err)
	s.Empty(s.extract(other, out))
}
