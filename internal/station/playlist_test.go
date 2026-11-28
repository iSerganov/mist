package station

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/iSerganov/mist"
	"github.com/stretchr/testify/suite"
)

type PlaylistSuite struct {
	suite.Suite
}

func TestPlaylistSuite(t *testing.T) { suite.Run(t, new(PlaylistSuite)) }

// track is a file in the folder; a zero rate makes one that is not audio.
type track struct {
	name           string
	rate, channels int
}

// folder writes tracks, and a subfolder, into a fresh directory.
func (s *PlaylistSuite) folder(tracks ...track) *Folder {
	dir := s.T().TempDir()
	s.Require().NoError(os.Mkdir(filepath.Join(dir, "covers"), 0o755))
	shapes := map[string]mist.Source{}
	for _, t := range tracks {
		path := filepath.Join(dir, t.name)
		s.Require().NoError(os.WriteFile(path, nil, 0o644))
		if t.rate > 0 {
			shapes[path] = mist.Source{SampleRate: t.rate, Channels: t.channels}
		}
	}
	probe := func(path string) (mist.Source, error) {
		if src, ok := shapes[path]; ok {
			return src, nil
		}
		return mist.Source{}, errors.New("not audio")
	}
	return NewFolder(dir, probe, slog.New(slog.DiscardHandler))
}

func (s *PlaylistSuite) TestPlaysOnlyWhatOneEncoderCanTake() {
	tests := []struct {
		title  string
		tracks []track
		want   []string
		err    error
	}{
		{"loops in name order past files of another shape or not audio",
			[]track{{"a.flac", 44100, 2}, {"b.txt", 0, 0}, {"c.wav", 48000, 2}, {"d.wav", 44100, 1}, {"e.mp3", 44100, 2}},
			[]string{"a.flac", "e.mp3", "a.flac", "e.mp3"}, nil},
		{"the first playable track sets the shape",
			[]track{{".DS_Store", 0, 0}, {"b.wav", 48000, 2}, {"c.wav", 44100, 2}}, []string{"b.wav", "b.wav"}, nil},
		{"a folder with nothing playable", []track{{"notes.txt", 0, 0}}, nil, ErrNoTracks},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			f := s.folder(tc.tracks...)
			var got []string
			var err error
			for range max(len(tc.want), 1) {
				var path string
				if path, err = f.Next(context.Background()); err != nil {
					break
				}
				got = append(got, filepath.Base(path))
			}
			s.ErrorIs(err, tc.err)
			s.Equal(tc.want, got)
		})
	}
}

func (s *PlaylistSuite) TestInputDecidesWhatPlays() {
	f := s.folder(track{"a.wav", 44100, 2})
	file := filepath.Join(f.dir, "a.wav")
	tests := []struct {
		title, input string
		folder       bool
	}{
		{"a directory plays as a folder", f.dir, true},
		{"a file plays on its own, over and over", file, false},
		{"a URL plays as a live stream, reopened whenever it ends", "https://radio.example.com/live.m3u8", false},
		{"a missing path is tried as a track, so opening it reports the error", file + ".gone", false},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			p := NewPlaylist(tc.input, f.probe, slog.New(slog.DiscardHandler))
			_, isFolder := p.(*Folder)
			s.Require().Equal(tc.folder, isFolder)
			if tc.folder {
				return
			}
			for range 2 {
				got, err := p.Next(context.Background())
				s.Require().NoError(err)
				s.Equal(tc.input, got)
			}
		})
	}
}
