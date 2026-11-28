package station

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/iSerganov/mist"
)

// ErrNoTracks means a folder holds no track the station can play.
var ErrNoTracks = errors.New("station: no playable track")

// Track plays one file or URL, opening it again whenever it ends: a
// finished file loops, and a live stream that ends is reconnected. One that
// cannot be opened stops the station.
type Track string

// Next returns the track.
func (t Track) Next(context.Context) (string, error) { return string(t), nil }

// NewPlaylist returns a Folder when input is a directory and a Track for
// anything else, such as a file or an http(s) URL.
func NewPlaylist(input string, probe ProbeFunc, log *slog.Logger) Playlist {
	if fi, err := os.Stat(input); err == nil && fi.IsDir() {
		return NewFolder(input, probe, log)
	}
	return Track(input)
}

// ProbeFunc reports a track's stream facts without decoding it, as
// mist.Probe does.
type ProbeFunc func(path string) (mist.Source, error)

// Folder plays a directory's files in name order, over and over, rereading
// it each time round. One encoder plays every track, so files that are not
// audio, or differ in rate or channel count from the first playable one,
// are skipped.
type Folder struct {
	dir   string
	probe ProbeFunc
	log   *slog.Logger
	shape *mist.Source
	queue []string
}

// NewFolder returns a Folder over dir.
func NewFolder(dir string, probe ProbeFunc, log *slog.Logger) *Folder {
	return &Folder{dir: dir, probe: probe, log: log}
}

// Next returns the next track to play.
func (f *Folder) Next(context.Context) (string, error) {
	if len(f.queue) == 0 {
		if err := f.reload(); err != nil {
			return "", err
		}
	}
	track := f.queue[0]
	f.queue = f.queue[1:]
	return track, nil
}

func (f *Folder) reload() error {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if path := filepath.Join(f.dir, e.Name()); e.Type().IsRegular() && f.playable(path) {
			f.queue = append(f.queue, path)
		}
	}
	if len(f.queue) == 0 {
		return fmt.Errorf("%w in %s", ErrNoTracks, f.dir)
	}
	return nil
}

func (f *Folder) playable(path string) bool {
	src, err := f.probe(path)
	if err != nil {
		return false
	}
	if f.shape == nil {
		f.shape = &src
	}
	if src.SampleRate != f.shape.SampleRate || src.Channels != f.shape.Channels {
		f.log.Warn("skipping a track of another shape than the stream", "path", path,
			"rate", src.SampleRate, "channels", src.Channels)
		return false
	}
	return true
}
