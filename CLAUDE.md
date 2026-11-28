# Mist

Asymmetric-key audio steganography for Go. Phase 1: text payloads in Ogg Vorbis
or any lossless format FFmpeg can write.

Sender needs only the recipient X25519 public key. Extraction needs the private key. The payload lives in compressed Vorbis audio packets, not Ogg comments or pages. A digital recording of a live stream is enough.

## Public API (`package mist`)

```go
GenerateKeyPair() (pub, priv []byte, err error)          // X25519
GenerateSigningKeyPair() (pub, priv []byte, err error)   // Ed25519, optional
NewEmitter(pub []byte, opts ...EmitterOption) (*Emitter, error)
    Emitter.Embed(ctx, source string, payload Payload) (io.ReadCloser, error)
    Emitter.EmbedReader(ctx, carrier io.Reader, payload Payload) (io.ReadCloser, error)
    Emitter.EmbedFile(ctx, carrier *os.File, payload Payload) (io.ReadCloser, error)
    Emitter.EmbedTo(ctx, source string, dst io.Writer, payload Payload) error  // streams
    Emitter.Broadcast(ctx, p Program, dst io.Writer) error  // tracks back to back, Message() per frame
NewCatcher(priv []byte, opts ...CatcherOption) (*Catcher, error)
    Catcher.Listen(ctx, source string) (<-chan Result, error)
    Catcher.ListenReader(ctx, r io.Reader) (<-chan Result, error)
    Catcher.Extract(ctx, source *os.File) ([]Result, error)  // synchronous
Formats() []Format                       // what this FFmpeg build can write
LookupFormat(name, codec string) (Format, error)
EstimateCapacity(ctx, source, format, codec string) (Capacity, error)
WithSenderAuth(senderPriv []byte) EmitterOption
WithFormat(name string) EmitterOption    // container name or output path; ffmpeg's -f
WithCodec(name string) EmitterOption     // encoder override; ffmpeg's -c:a
WithMaxRetries(n int) CatcherOption
WithBackoff(d time.Duration) CatcherOption
WithLogger(*slog.Logger) CatcherOption   // diagnostics only; never decrypt failures
WithEmitProgress(ProgressFunc) EmitterOption
WithReseal() EmitterOption               // payload re-sealed into every frame that holds it
WithCatchProgress(ProgressFunc) CatcherOption  // scan and assembly; never decrypt failures
WithPartial() CatcherOption              // a span cut short becomes Result{Partial: true}
Probe(source string) (Source, error)      // libav's stream facts, no decode
Analyze(ctx, source string, AnalyzeOptions) (Analysis, error)  // single-file warden: Mist probability + other-tool Suspicion
```

`Listen` / `Embed` `source` is a path, `file://` URL, or `http(s)://` URL. Finite files close the channel on EOF; live streams run until `ctx` is cancelled. Distinguish with `ctx.Err()` after range. A `Listen` called with an already-cancelled context returns a closed channel and no error. `Catcher` and `Emitter` copy keys at construction; do not add setters. Embed methods return `io.ReadCloser` (no `mist.Reader` type); the caller must Close it.

Do not add `ErrNoMessage`. Failed AEAD / partial frame / empty frame are the same silent skip. Exposing "something was there but I could not decrypt" is a side channel. `ErrNoCapacity` is the opposite case and *must* be loud: it means the Emitter embedded into no frame at all, so the caller would otherwise get a silent no-op file. Telling the sender its own request failed leaks nothing to a warden. `WithPartial` is the one opt-in exception on the reading side, and only after a span's first chunk has authenticated: it hands the key holder the prefix that arrived. A span ends at the first frame with room for a chunk (`spanRoom`, shared with `spanPlan`) that fails to open.

A demuxer read already in flight cannot be interrupted, so `Listen` relays the scan through a second channel (`relay`): the channel the caller ranges over closes as soon as `ctx` does, while the scan goroutine ends when its blocked read finally returns. `ListenReader` buffers a non-seekable reader whole (`asSeeker`), so live sources belong in `Listen`, not `ListenReader`.

**Analysis.** `Analyze` is the harness turned on one file. It runs the stages a
single file supports, in the harness's order, and reads each detector's per-file
score against `calibration.json`. That file is embedded with `go:embed` and
written by `make calibrate` (`harness_calibrate_test.go`). From the reference
populations it gets a KDE likelihood ratio per stage, capped at `MaxLR`, and the
probability is the **mean** log-LR at a 0.5 prior. The detectors share features,
so a sum would count that evidence several times. A trained warden's reference is
out-of-fold `CrossValidate` scores under the same rule as the refit model it
ships, never the harness's nested, Platt-calibrated ones, because those describe
a different scoring function. The chunking (`chunkValues`), `featuresOf`,
`decodeValues` and `trainedWardens` live in `analyze.go` and the harness uses
them, so the calibration and the analysis cannot drift apart. Three things decide
a result outright:
- a format Mist cannot write (`BasisFormat`, 0%);
- a known-cover diff against `plainEncode` of a reference, the Mist pipeline with
  nothing embedded (`BasisKnownCover`). Zero changes is clean. A share at most
  `stego.Density`, all ±1 for samples, is Mist. Anything else means the reference
  is not the original, and it is ignored;
- otherwise the blind posterior (`BasisBlind`).

The fingerprint stage (`internal/trace`) is `Informational`, shown but never
evidence: a file from any other encoder differs from ffmpeg anyway. Selection and
key-aware are listed as not run. `analyze` takes no key.

`Analyze` also asks whether **any other tool** hid data (`ScopeAny` stages,
`internal/forensics`). These checks run on every format, including the lossy
ones Mist cannot write: container structure, MP3 frame fields, and lossless
digital silence. They are uncalibrated, so they report a `Suspicion` level with
reasons, never a probability, and they never feed `Probability`.
`Analysis.Suspicion` is the strongest. Every rule in `internal/forensics` is
there because a real file needed it. LAME writes its signature into ancillary
bits at any alignment and cuts it short in small gaps. Streamed AAC segments
stack two ID3v2 tags and end mid-frame. Old rips carry MusicMatch tags and fill.
Re-run it over a large real collection before tightening a threshold.

**Formats.** Carriers are decoded to PCM and re-encoded, and **the installed FFmpeg decides what is acceptable on both sides**: `AudioInfo.NativeCodecID` carries libav's own `AVCodecID` verbatim, `av.CanDecode` asks libav for a decoder, and `av.Lossless` asks the codec descriptor for `AV_CODEC_PROP_LOSSLESS`, so Mist keeps no whitelist. `CodecID` stays Mist-local for the codecs Mist reasons about (Vorbis), and is `CodecIDNone` for the rest. An input libav cannot decode is `ErrUnsupportedCodec`.

**Two output domains, one protocol.** Vorbis carries bits in quantized residues; every lossless codec carries them in PCM sample LSBs, because a lossless encoder hands those samples back bit for bit. `av.FindFormat` resolves a target the way ffmpeg's command line does — container short name, output path extension, or encoder name, with an optional codec override (`-f` / `-c:a`) — and reports `Lossless`. The `mist` layer turns that into policy: lossless → sample domain, Vorbis → residue domain, any other lossy codec → `ErrUnsupportedCodec`, resolved in `NewEmitter` before a carrier is touched. Extraction picks the same way from the demuxed stream's own codec id, so `catch` needs no flag.

The lossless path shares everything that defines the protocol — `FrameDuration` windows, HKDF position keys, `stego.Density`, payload in the first frame with room and CSPRNG filler in every other. Only the carrier differs, behind `stego.carrier` (`Len`/`At`/`Cost`/`Flip`). Do not give it its own density, its own framing, its own code or its own crypto.

Sample embedding rides on the **integer grid the encoder quantizes to** (`av.SampleScale`). Before embedding, `Encoder.Snap` moves every carrier sample to the integer the encoder will store for it, computed by libav itself: libswresample's own conversion (the one `send_flt` uses, with this platform's rounding) plus the encoder's truncation of an s32 sample to its top 24 bits (`gridShift`). It cuts on the decoded frame lengths, because ffmpeg resamples one frame at a time and that frame's remainder rounds differently from the rest. Mist does no float→integer rounding of its own on the embed path, so everything but the ±1 changes is what a plain ffmpeg encode writes. Both sides then read `round(f*scale)` of on-grid values, so a written LSB survives encode and decode. `ApplySamples` still writes **every** sample in the window back onto that grid: the receiver reads the LSB of every covered sample, not just the changed ones. The grid is capped at 24 bits because float32 carries 24 mantissa bits and the pipeline is float throughout; a finer grid would not round-trip. `Samples.Set` clamps by **two**, not one, so the encoder's own clipping cannot take the embedded bit with it. Position k means channel `k%ch`, sample `Off+k/ch` — interleaved order, stated once in `stego.Samples` and relied on by both `sampleFrames` (embed) and `windower` (listen).

Decoders emit whatever sample format suits them — FLAC gives s32, WAV s16, Vorbis fltp, packed or planar — so `Frame.FloatPlanes` normalises all of them to float planes before the encoder sees them. Never reinterpret frame bytes as float32 directly; that silently produces noise for integer formats.

libav's own logging defaults to `AV_LOG_FATAL`: failures already reach Go via return codes and errbuf, and cover art in a normal MP3 otherwise prints warnings into the middle of the CLI's output. `MIST_AV_LOG` (`quiet`…`trace`) raises it — the only way to see what the codec layer is doing, and what `make test` sets.

## Layout

```
cmd/mist          cobra CLI: embed / catch / formats / estimate, colour output, signal handling
emitter.go        NewEmitter, Embed / EmbedReader / EmbedFile → io.ReadCloser
pipeline.go       the single-pass streaming embed: opening a carrier (path, reader, URL), placers,
                  decodeEach, packetWriter; run plays a sequence of carriers through one stage
broadcast.go      Program, Broadcast, livePlan: the message asked for once per frame
embed.go          encoder open, residueStage (Vorbis half of the pipeline), whole-carrier
                  decode for Analyze
lossless.go       sampleStage (lossless half of the pipeline) + windower, shared with extract
format.go         Format, Formats, LookupFormat: which targets are writable
span.go           spanPlan: places a payload frame by frame, spanning from the first frame with
                  room when it does not fit there; also the re-sealing rule
estimate.go       EstimateCapacity: real per-frame and total room, without embedding anything
analyze.go        Probe, Analyze: the harness's stages on one file, read against the calibration
calibration.go    calibration.json (go:embed, written by `make calibrate`) and its lookup
catcher.go        NewCatcher, Listen / ListenReader / Extract, options
extract.go        scanner interface + residueScanner / sampleScanner, shared opener
suite_test.go     shared test fixtures (audioSuite) for the root suites
harness_*_test.go `make harness` (build tag harness): corpus, measurement, report,
                  key-aware warden (harness_key_test.go), CNN export, calibration
                  export (harness_calibrate_test.go)
tools/cnn_warden  Python CNN warden over the harness export; README.md
example/          Godoc examples: keys, Emitter, Catcher
mist.go-level     payload, keys, protocol constants, errors
internal/crypto   X25519 ECDH, HKDF, ChaCha20-Poly1305, optional Ed25519
internal/wire     inner payload framing + outer envelope bytes
internal/frame    stego-frame duration, packet grouping, capacity
internal/stego    syndrome-trellis code (stc.go), keyed order, constant rate; bits.go
                  holds the carrier-agnostic core, sample.go the PCM carrier
internal/codec    Codec / Encoder / Decoder / Packet / Residue interfaces
internal/codec/vorbis  residue parse/rewrite; stops before iMDCT
internal/av       cgo ↔ libavformat/libavcodec/libavutil/libswresample (no stego knowledge);
                  pcm.go is the shared PCM↔packet plumbing both domains encode with
internal/steganalysis  the warden: chi-square, SPA, RS, HCF-COM, features,
                  second-difference Markov features, cross-validated logistic
                  classifier, AUC; README.md explains each
internal/quality  lag-aligned SDR and segmental SNR, ViSQOL/PEAQ wrappers
internal/forensics data any tool may hide outside the samples: container trailers,
                  unknown chunks, cover-art tails, MP3 header bits and ancillary
                  data, LSB replacement in silence; bytes in, levels out, no av
internal/trace    what a file shows without decoding it (container, tags, ffprobe),
                  field-by-field Diff, and the plain ffmpeg CLI encode it is
                  compared against; shared by the harness and Analyze
internal/dsp      FFT shared by steganalysis and quality
internal/station  `mist serve`: Folder playlist or a single Track (file or URL), Ogg pageSplitter, pacer, Ring of pages
                  (headers + audio from the previous frame start), HTTP listen + admin API.
                  Talks to the core only through mist.Program and its Broadcaster interface
```

Root must not import C. Only `internal/av` may use cgo. Crypto and framing must not import `av` or `vorbis`.

## Crypto (do not improvise)

Hybrid box, age/NaCl shape, **fresh ephemeral X25519 per stego frame**:

1. Draw an ephemeral X25519 key that has an Elligator 2 representative (about two tries); ECDH(ephemeral_priv, recipient_pub) → shared
2. HKDF(shared) → AEAD key, an independent position-selection key, and a length mask
3. ChaCha20-Poly1305 seal
4. embed `[ephemeral_rep || masked_len u32be || nonce || ciphertext||tag || filler]`

`masked_len` is the ciphertext length XORed with the length subkey. It tells the
recipient exactly how many bytes to read instead of searching for the end, and it
must stay masked: `PositionSeed` derives from the **public** recipient key, so a
warden who knows that key can locate the bits — a cleartext length there would be
a presence test. Everything after the ciphertext is constant-density filler.

`ephemeral_rep` is the Elligator 2 representative of the ephemeral key (`internal/crypto/elligator.go`), never the key. A public key in the clear has its top bit clear and lies in the prime-order subgroup, so a warden holding only the recipient public key could recover the first frame's bits, read those 32 bytes and test them: the harness's key-aware warden scored AUC 1.000 on every carrier before this. The receiver maps the representative back to the u-coordinate, which is all X25519 uses. The two top bits are random padding. Never put the raw ephemeral key, or any other structured value, in the envelope.

Inner plaintext (all encrypted):

```
version u8 | type u8 | length u32be | data | optional Ed25519 sig
```

Types: `0x01` text, `0x02` image, `0x03` audio, `0x04` file. Phase 1 uses text only; do not change this layout for later types.

Implemented in `internal/crypto` + `internal/wire`. HKDF-SHA256 salt `mist-v1`, info `mist-aead-v1` / `mist-pos-v1` (32 bytes each) and `mist-len-v1` (4 bytes). `PositionSeed(pub, frameIdx)` keys positions from the recipient public key plus the frame index, which the catcher recovers from packet timestamps. Seal AAD is the ephemeral representative as sent. `Open` / AEAD failures are always `crypto.ErrOpen`. Wire version is `1`; optional Ed25519 sig is exactly 64 bytes after `data`.

A marshaled payload that does not fit one frame is split into chunks, each independently sealed (its own ephemeral key, its own frame). `wire.MarshalSpanStart(totalLen, chunk)` frames the first one — one magic byte plus a `u32be` total length, never a valid `Payload.Version` so it can't collide with an unspanned payload — and `wire.MarshalSpanContinue(chunk)` frames every one after it with a single, different magic byte. This framing exists only when spanning is actually used: a payload that fits the first frame with room keeps `wire.Payload`'s layout completely unmodified, so the common case pays none of it and every file already embedded stays readable. See `span.go`.

## Stego invariants

These hold in both domains. Where one is Vorbis-only it says so.

- **Syndrome-trellis code** (`stc.go`, Filler–Judas–Fridrich). A frame of n eligible values carries `m = slots(n)` bits through the first `m*(n/m)` of them in a keyed order (`Selector`, ChaCha20 keyed by the HKDF **position** subkey); the submatrix is drawn from the same key. The receiver computes the syndrome of every covered LSB, so `Len` and `At` must read the same before and after embedding. At the 1% rate this changes ~0.14 values per bit against 0.5 for one bit per position.
- **Constant rate** (`stego.Density`): every encode carries the same number of bits per eligible value. Short/empty payloads get CSPRNG filler. Presence and absence must have the same footprint.
- A trellis **tie goes to leaving the cover bit alone**. Breaking it towards a fixed stego bit flips odd values more often than even ones — a parity bias.
- Every change is **±1** (a Vorbis flip lands on the nearest opposite-parity entry), never LSB replacement. Costs (`carrier.Cost`) are the sender's alone: the receiver needs none of them.
- Vorbis: extract from the bitstream — Huffman/codebook decode only, no PCM reanalysis. Lossless: extract from decoded PCM, which is the *same* PCM Embed wrote, not an analysis of it.
- Vorbis: a flip may only move a residue onto a codebook entry of the **same Huffman code length**. Vorbis treats running out of bits mid-partition as "rest is zero", so a different length shifts that boundary and desyncs every symbol after it. Residues with no same-length, opposite-parity sibling are marked `Unflippable` and excluded from `Eligible`. `codec.Residue.FlipCost` is the squared vector distance to the nearest same-length substitute (`codebook.buildFlips`); past `stego.maxFlipCost` a flip is priced `wetCost`. `RankCost` is that distance divided by the entry's energy and raised when few substitutes exist, and that is what the trellis ranks. A symbol with no legal substitute stays out of the carrier: putting it in would change the positions the receiver walks.
- No sync marker. `FrameDuration` (8s) is a protocol constant shared by Embed and Listen.
- **Vorbis frames are grouped in the packet domain** (`frame.Grouper`, by packet PTS), never by re-slicing PCM. Embed and Listen must derive byte-identical packet sets: one packet's difference changes the eligible count and scrambles every position. Emitter therefore encodes the carrier once, then groups.
- **Embed groups from a canonicalized packet stream, not the encoder's own.** Ogg stores a granule position per *page*, not a timestamp per packet, so a demuxer reconstructs each packet's PTS from that using standard Vorbis block-size accounting — and at a genuine block-size transition, that reconstruction can differ from what the encoder itself reported by one packet's duration, shifting a packet into a different frame on read-back than Embed used to group it. `residueStage` (embed.go) closes this with a loopback: it muxes the encoder's packets, unrewritten, into an `io.Pipe`, and a second goroutine (`regroup`) demuxes them straight back and groups what it reads, so grouping runs on the exact packet stream — same timestamps — any reader, including Listen, will reconstruct. The loopback is read without seeking; `TestMeasuredRoomsAreWhatAReaderSees` checks that still gives a file's timestamps. Skipping this reintroduces an intermittent, silent mismatch that gets far more likely once a payload spans several frames, since every frame boundary in the span has to agree.
- **Lossless frames are windows of samples**, cut at `frame.Params.Samples()` — the same function the grouper uses, so the two domains cannot disagree about where a frame starts. One `windower` cuts them for Embed (`sampleStage`) and reassembles them for Listen; a window out by one sample scrambles everything in it.
- Entry indices can go negative (`-3 ^ 1` is `-4`). Two's complement already gives the right parity, so read the bit from `want & 1` as-is — forcing it to zero embeds the wrong bit and corrupts recovery intermittently.
- **The payload is embedded once**, placed greedily as each frame's room becomes known (`spanPlan` in span.go): whole into the first frame with any room when it fits there, otherwise spread from that frame across as many *consecutive* usable frames as it needs, each sealed independently with its own ephemeral key. It is not held back for a later, larger frame: knowing one exists would need the whole carrier first. Every frame not carrying a chunk this round is written with CSPRNG filler at the same density — never passed through untouched — so a carrying frame and an empty one leave the same footprint. Nil bits to `stego.Apply`/`ApplySamples` mean "fill with filler". Only a frame with no eligible residues at all is left alone. A payload that is not all placed when the carrier ends is `ErrNoCapacity`, reported after the output is written.
- Consequence, accepted deliberately: a listener joining a live stream after the carrying frame (or, for a spanned payload, after its first chunk) recovers nothing, and losing that frame — or any one frame of a span — loses the message. `WithReseal` is the opt-in answer: `spanPlan` with `every` set puts the payload whole into every frame that holds it, each under a fresh ephemeral key, and never spans. A late joiner then needs absolute timestamps across the join to find the frame index: Ogg Vorbis has them; a lossless stream joined midway is not realigned yet (raw FLAC/WAV restart at zero, and libav stamps the first page of FLAC-in-Ogg from zero).
- **Embedding streams in one pass, one stego frame in memory.** `pipeline.go` runs decode → stage → mux per frame and reads the carrier once, so nothing has to stay the same between two reads. Placement is decided per frame (`spanPlan`), and `ErrNoCapacity` comes at the end, after the output: `Embed`, `EmbedReader` and `EmbedFile` buffer it and return nothing, the CLI writes a temporary file and renames it only on success, and `EmbedTo` may leave `dst` written. A URL that states no duration (`AudioInfo.DurationUs <= 0`) is live: a cancelled context is its normal end, so the encoder is flushed, the trailer written and nil returned. `Embed` refuses one, since it returns a finished stream. A URL is opened by libav's own demuxer with an interrupt callback on `ctx` (`av.OpenDemuxer`), so a stalled server cannot hold the call past its context; local files and readers are read as Go readers. The muxer header goes out before the first packet: a `dst` that really seeks (`canSeek` tries one) is patched at the trailer (FLAC through `Packet.NewExtradata`, as the ffmpeg CLI does it), anything else keeps the header ffmpeg leaves on a pipe, and a container that must seek, such as m4a, fails. `Encoder.Encode` holds samples short of an encoder window between calls and only `Flush` sends a short frame.
- Phase 1 owns the full encode path. No embedding into third-party already-encoded files.
- **Never widen the sample grid past 24 bits** to chase a 32-bit format. The whole pipeline is float32; the LSB would not survive.

`av.Packet` carries `AV_PKT_DATA_SKIP_SAMPLES` (`SkipStart`, `SkipEnd`) from the demuxer to the decoder, which is what drops an MP3's encoder delay and padding, an Opus pre-skip and an Ogg page's trailing samples exactly as the ffmpeg command line does. Copy only bytes and timestamps and a lossy carrier decodes longer than a plain ffmpeg encode of it; `TestLengthMatchesFFmpeg` guards this.

PCM encode and decode use **only** ffmpeg/libav (`internal/av`). Do not add other Vorbis or Ogg libraries (no libvorbis Go bindings, no jfreymuth/vorbis, no ogg/vorbis encoders). Residue parse and rewrite are in-tree Go bitstream code on top of stock libav packets.

Two embed paths (decide after a spike, keep both interfaces):

- `stego.NewBlackBoxEmbedder` — unmodified libav/libvorbisenc as an oracle
- `stego.NewPatchedEmbedder` — same path until a vendored encoder exposes residues pre-pack

## CGO (`internal/av`)

Go API in `ops.go`. C ABI in `cgo.h`. `cgo.c` is real libav (pkg-config: `libavformat libavcodec libavutil`). `cgo.go` + `io.go` are `//go:build cgo`. `stub.go` (`//go:build !cgo`) keeps `CGO_ENABLED=0` type-checking; `av.Available()` is false there.

Needed surface (implemented): demux file/URL, demux `io.Reader` via AVIO, mux any container to `io.Writer`, decode to PCM, encode from PCM, resolve and list output formats. Custom IO uses integer handles + `//export` read/write/seek — never store a Go pointer in C. Map `mist_av_codec_id` to `AV_CODEC_ID_*` in C, not in Go. `ErrAgain` is libav `EAGAIN`.

Sample format numbers already match `AVSampleFormat`. Codec IDs do **not** — they are Mist-local (`CodecIDVorbis = 1`). `AudioInfo.Container` names the muxer (empty means `ogg`); it is preserved across `avEncInfo` so `Encoder.Info()` alone is enough to open a muxer.

The encoder picks its sample format the way the ffmpeg command line does: `fmt_score` in `cgo.c` is libavfilter's `get_fmt_score` against the carrier's own format, so a 16-bit source stays s16 and a 24-bit or float source goes to s32 wherever the encoder takes it. `bits_per_raw_sample` is the source's, capped at the format's width (ffmpeg's `enc_open`); every lossless encoder then settles s32 on 24 bits, which is why `SampleScale` stops there. `avcodec_get_supported_config` needs libavcodec ≥ 61.13.100; the `codec->sample_fmts` fallback is what keeps older CI builds compiling, since that field is gone in FFmpeg 8+. Float planes reach the encoder through **libswresample** (`swr` on the encoder, FLTP → its format), never a hand-written conversion; `mist_av_encoder_convert` runs the same conversion without sending, for `Snap`. The muxer writes the encoder's `bits_per_raw_sample` when it has one.

The muxer sets `bits_per_coded_sample` for raw-PCM containers and `bits_per_raw_sample` for codecs that store depth in their own header; TTA writes an unreadable file without the latter.

Copy packet bytes with `C.CBytes` / `C.GoBytes`. Every `Open*` has a matching `Close`. No finalizers. Custom IO is told it can seek only when a seek on the Go value succeeds (`canSeek`); a non-seekable Ogg reader works, but states no duration. `OpenDemuxer(ctx, url)` registers `ctx` in the same handle table, and libav's interrupt callback polls it during blocking network IO.

`CGO_ENABLED=1` needs system FFmpeg with libvorbis (`pkg-config` must find the four libs). CI takes BtbN's prebuilt shared FFmpeg 9.1 build (libs, headers, pkg-config, CLI, libvorbis) via `.github/actions/ffmpeg` on both lint and test; Ubuntu's packages are years behind.

## CLI (`cmd/mist`)

```
mist embed --input <file|url> --data <text> [--key pub] [--output out.flac] [--out-codec alac] [--reseal]
mist catch --input <file|url> --key <priv> [--timeout 30s] [--out-dir dir] [--partial]
mist formats
mist analyze [folder] [--reference original]   # browses subfolders too
MIST_ADMIN_TOKEN=t mist serve --input <folder|file|url> --key pub --data <text> [--addr :8000]   # listeners at /stream.ogg
```

`serve` is build step 1 of the Phase 3 server. One encode feeds a `station.Ring`;
a listener is a `Cursor` that gets the header pages, then pages from the latest
frame start, which is the page *before* the one whose granule crosses
`k*frame.Params.Samples()`, because that page may hold the first half of the
frame's first packet. The Ring keeps the last two frame starts' worth of pages. A
cursor behind that jumps ahead and never pins memory. The pacer holds each page
until its granule is due, and that back-pressure is what keeps the encoder at
real time. Vorbis only: a lossless late joiner is
not realigned yet. A message too large for a frame becomes filler, with nothing
reporting it yet.

Built on cobra. `embed` mints a keypair when `--key` is omitted and writes it
beside the output (`out.pub` / `out.key`, private mode 0600); keys are hex so
they can be inspected. `catch` prints each frame as it is recovered and exits
non-zero when nothing was, and needs no format flag — the stream says what it is.

**The output format follows ffmpeg's contract**: `--output`'s extension picks the
container, `--out-codec` overrides the encoder when a container holds more than
one (`alac` in an `.m4a`). `--out-codec` takes either name libav knows a codec by,
the encoder's or the codec's (`dca` or `dts`), because `formats` prints the latter.
Output defaults to `<input>.stego.ogg`. An unwritable target fails in
`LookupFormat` before the carrier is read. Source metadata is copied the
way ffmpeg copies it: the file's tags, then the mapped audio stream's
tags, dropping `creation_time`, `company_name`, `product_name`, and
`product_version`, with the encoder string left as the one the CLI writes.

`analyze` is the one interactive command, built on **Bubble Tea v2**
(`charm.land/bubbletea/v2`, `bubbles/v2`, `lipgloss/v2`). Do not go back to v1:
its package `init` asks the terminal for its background colour, and every `mist`
command pays for that, up to a 5 s hang on a terminal that never answers. The
model (`analyze_tui.go`) takes `probe` and `analyze` as functions so tests drive
it without libav. `renderReport` (`analyze_report.go`) is a pure function. The
TUI writes through Bubble Tea, not `printf`, and `--no-color` maps to
`colorprofile.Ascii`.

Signals (`SIGINT`/`SIGTERM`/`SIGHUP`) cancel the command's context via
`signal.NotifyContext`; SIGKILL cannot be trapped. Colour is disabled for
pipes, `TERM=dumb`, `NO_COLOR` and `--no-color`. All output goes through
`printf` in `ui.go` — tests swap the `out` writer — so add rendering there
rather than calling `fmt.Fprint*` directly (errcheck flags bare writes to an
`io.Writer`).

Carrier choice matters for a **Vorbis** output: quiet or purely tonal audio
yields too few usable residues and `embed` fails with `ErrNoCapacity`. Test
fixtures use noise, not a pure sine, for this reason. A lossless output has
orders of magnitude more room and only fails on a carrier that is too short.

## Make targets

`build` (to `bin/mist`), `embed`, `catch`, `serve`, `formats`, `estimate`, `analyze`, `keys`, `test`, `test-quiet`, `harness`, `calibrate`, `cnn-warden`, `lint`, `clean`.
`analyze` takes `DIR=` and `REFERENCE=`. `calibrate` is `harness` with
`MIST_HARNESS_CALIBRATION` set to `CALIBRATION=` (default `calibration.json`).
Recalibrate after changing a detector, a feature vector or the embedder, and
commit the result: a model whose dimension no longer matches its features is
reported as stale and skipped.
`test` is the loud one: `-v -race -count=1 -cover`, `GOTRACEBACK=all`, and
`MIST_AV_LOG=$(LOG)` so libav talks too; `test-quiet` is the same run without
the per-test output. 
`embed` and `catch` take `INPUT=`, `DATA=`, `OUTPUT=`, `CODEC=`, `KEY=`, `TIMEOUT=`; `embed` also `RESEAL=1`.
`keys` mints an X25519 pair with OpenSSL and writes the raw 32 bytes as hex —
OpenSSL emits PKCS#8/SPKI DER, whose last 32 bytes are the key — so its output
interoperates with `crypto/ecdh` and the CLI's own hex format.
`harness` takes `CORPUS=`, `CORPUS_MANIFEST=`, `CORPUS_NAME=`, `FORMATS=` (a
list, or `all`), `JOBS=`, `BASELINE=`, `HARNESS_OUT=`, and tool paths
(`FFMPEG`, `FFPROBE`, `VISQOL`, `PEAQ`, `GIT`, `PKG_CONFIG`). It writes `report.md`,
`report.json`, `manifest.json` and `scores.json` under `HARNESS_OUT`. Reports
must use public carrier ids: pass a corpus manifest, or accept anonymous
`carrier-NNNN` ids. A manifest carrier with `split: sealed` is hashed and not
scored; `MIST_HARNESS_UNSEAL=1` scores that split instead and leaves the
development carriers out, so one run never trains on both. The fingerprint verdict
compares Mist with the canonical workflow: Vorbis at the `-q:a` level Mist chose,
lossless at the frame size Mist's encoder uses (`encoderArgs`, shared with
`Analyze`). Default ffmpeg is a labeled second threat model.
`MIST_FFPROBE` (`FFPROBE`) supplies the audio-blind metadata warden. The confirmatory family is frozen: hcf-com, classifier, markov, key-aware, rich, selection (schema 6). `make corpus CORPUS_OUT=`
writes a generated PCM set plus that holdout, and the directory must sit outside
the checkout. Never commit local audio paths. It is never part of
`make test` or CI: it needs a corpus and minutes, and its numbers are read,
not asserted.
`cnn-warden` runs the harness with `MIST_HARNESS_EXPORT` (`CNN_EXPORT`),
trains `CNN_WARDEN` (default `tools/cnn_warden/train.py`) with `PYTHON`,
writes `CNN_OUT`, and runs the harness again so the report shows the result.
The analysis packages must not import `av`; the harness, in the root package, does
the decoding and hands them `[]int32` values and `[][]float32` planes.

## Status

Phase 1 is feature-complete end to end, with a `cmd/mist` CLI over it. All internal packages are implemented; `Emitter` embeds text and `Catcher` recovers it via `Listen` / `ListenReader` / `Extract`. Output is Ogg Vorbis or any lossless codec the installed FFmpeg can encode — verified end to end for FLAC, WAV, ALAC, WavPack, TTA, AIFF and CAF. `make harness` measures detectability and quality per output format, against a plain ffmpeg encode of the same carrier. A historical 84-carrier run (see `REPORT.md`; not bound to a Phase 0 manifest) found no detector's aggregate file AUC above 0.55 for FLAC or WAV, while the key-aware warden sat at chance. That is not undetectable: scored within one kind of audio, the classifier separated several categories. Bind any later claim to that run's commit, corpus name and independent lineage count. Embedding costs under 0.05 dB of SDR beyond a plain re-encode, and lossless output leaves digital silence untouched. A warden holding the original carrier can diff against it, which the harness cannot measure.

Remaining gaps: a read blocked inside a Go reader (a pipe or FIFO behind `EmbedFile`, `ListenReader`) cannot be interrupted; `EmbedReader` and `ListenReader` read a non-seekable reader into memory first; a late joiner on a lossless stream is not realigned; `Analyze` and `plainEncode` still hold the whole carrier, which their detectors need anyway.

## Design principles

Follow these without being asked; they are why review comments get made.

- **Single responsibility.** One package owns one idea: `frame` owns what a stego frame *is*, `stego` owns positions and density, `crypto` owns keys, `wire` owns byte layout, `av` owns libav. When two layers must agree on something (frame boundaries), give them one shared function rather than two implementations that happen to match.
- **Policy lives above mechanism.** `internal/av` reports facts (codec is `NONE`); the `mist` layer decides that means `ErrUnsupportedCodec`. Do not push stego or protocol policy into the bindings.
- **Depend on small consumer-side interfaces** (`rewriter`, `Embedder`, `Codec`), not on concrete types. Inject collaborators — the logger arrives via `WithLogger`, defaulted to discard, never grabbed from a global.
- **Delete rather than deprecate.** No compatibility shims, no `_ = unused`, no renamed-but-kept helpers. If it is dead, remove it.
- **Prefer fewer moving parts.** Encode once and group, rather than slicing and re-encoding per frame. A magic constant that needs a paragraph to justify is usually a design smell — the trailing-crumb threshold disappeared when grouping moved to the packet domain.
- **Comment the why, never the what.** Most functions need none. Comment invariants a reader would otherwise break (why code length must be preserved, why the length field is masked).
- **Errors:** wrap with `%w`, sentinels in `errors.go`, and never leak "something was there but I couldn't read it" to a caller.

## Conventions

- `gofmt`. Tabs. MixedCaps. Getters are `Owner`, not `GetOwner`.
- Package names: one short word. No `mist.MistFoo`.
- Doc comments on every exported name, at most five lines. Wrap errors with `%w`.
- Small interfaces at the consumer (`Embedder`, `Codec`). One-method names end in `-er`.
- Tests use `github.com/stretchr/testify/suite`: one `*Suite` struct per `_test.go` file, `TestXxxSuite` entry point, every case a method. Assertions via `s.Equal` / `s.NoError` / `s.Require()`. Same package as the code under test (gocue style).
- Root-package suites call `t.Parallel()` in their `TestXxxSuite` entry point. Serially the root package takes over 10 minutes under `-race`; in parallel the whole `make test-quiet` run stays under 7. A new suite does the same, so it must not touch process-wide state (`t.Setenv`, `os.Chdir`, swapping `os.Stdout`). The exception is `TestLiveSuite`, which waits on the wall clock while a source is still sending: it runs alone, before the parallel ones, because on a small CI runner the others starved it past its deadline.
- **Table-driven cases inside suite methods**: a `tests := []struct{ title string; ... }` slice plus `s.Run(tc.title, ...)`. Shared fixtures go on an embedded base suite (`audioSuite`), not copied between files.
- Test the invariant, not the implementation: assert that a wrong key yields nothing, that every whole frame carries the payload, that the length field differs for equal payloads.
- Skipped tests are the spec for the next implementation pass — fill them, do not delete them.
- Lint with `make lint` (`golangci-lint run --timeout=5m`). CI is `.github/workflows/ci.yml`, copied from gocue: golangci-lint-action v9 / linter v2.14.0, then `go test -race` with a coverage badge on the `badges` branch. No `.golangci.yml` — default v2 config, same as gocue. CI installs libav + libvorbis so cgo lint and tests compile.

## Non-goals (Phase 1)

Analog D/A/D survival, re-encode robustness, embedding into foreign already-encoded files, coercion deniability. **Known-cover attack**: a warden who holds the original carrier, or can get it (public music), re-encodes it and diffs; the embedded ±1 changes are exactly what that diff finds, in both domains, because re-encoding is deterministic. Nothing in the harness can measure this, and no embedding that changes the file can prevent it. A lossless stego file survives copying byte for byte but not re-encoding: transcoding it to MP3, or even back to Vorbis, destroys the message.

## Ethics

Legitimate confidential communication, watermarking, and research. Not for hiding illegal content.
