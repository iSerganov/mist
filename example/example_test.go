package example

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/iSerganov/mist"
)

func Example_generateKeyPair() {
	pub, priv, err := mist.GenerateKeyPair()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(pub), len(priv))
	// Output: 32 32
}

func Example_emitter() {
	pub, _, err := mist.GenerateKeyPair()
	if err != nil {
		log.Fatal(err)
	}
	emitter, err := mist.NewEmitter(pub)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(emitter != nil)
	// Output: true
}

// The output format follows ffmpeg's contract: WithFormat takes a
// container name or the output path naming one, and WithCodec overrides
// the encoder for a container that holds several. A target this FFmpeg
// cannot embed into is rejected here, before any carrier is read.
func Example_losslessOutput() {
	pub, _, err := mist.GenerateKeyPair()
	if err != nil {
		log.Fatal(err)
	}
	emitter, err := mist.NewEmitter(pub, mist.WithFormat("song.flac"))
	if err != nil {
		log.Fatal(err)
	}

	format, err := mist.LookupFormat("song.flac", "")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(emitter != nil, format.Container, format.Lossless)
	// Output: true flac true
}

// A finite file ends by itself; a live stream runs until the context is
// cancelled. The caller tells the two apart with ctx.Err() afterwards.
func Example_catcher() {
	_, priv, err := mist.GenerateKeyPair()
	if err != nil {
		log.Fatal(err)
	}
	catcher, err := mist.NewCatcher(priv)
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := catcher.Listen(ctx, "/path/to/recording.ogg")
	if err != nil {
		return // unreadable source or malformed key
	}
	for result := range ch {
		fmt.Println("frame", result.FrameIdx, string(result.Payload.Data))
	}
	if ctx.Err() != nil {
		fmt.Println("stopped by caller")
	}
}

// loop is a mist.Program that plays one track over and over and says the
// same thing in every frame.
type loop struct {
	track string
	say   mist.Payload
}

func (l loop) Next(context.Context) (string, error) { return l.track, nil }
func (l loop) Message() mist.Payload                { return l.say }

// Broadcast plays a Program's tracks as one continuous Ogg Vorbis stream and
// asks for the message once per stego frame, so it can change on air. A
// program that never runs out ends when the context does.
func Example_broadcast() {
	pub, _, err := mist.GenerateKeyPair()
	if err != nil {
		log.Fatal(err)
	}
	emitter, err := mist.NewEmitter(pub)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	program := loop{track: "/path/to/track.flac", say: mist.Text("on air")}
	if err := emitter.Broadcast(ctx, program, os.Stdout); err != nil {
		log.Println(err)
	}
}
