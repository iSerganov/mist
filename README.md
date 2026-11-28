<p align="center">
  <img src="mist_logo.png" alt="mist logo" width="360">
</p>

# mist

[![CI](https://github.com/iSerganov/mist/actions/workflows/ci.yml/badge.svg)](https://github.com/iSerganov/mist/actions/workflows/ci.yml)
[![Coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/iSerganov/mist/badges/coverage.json)](https://github.com/iSerganov/mist/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.27+-blue.svg)](https://golang.org/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

**Asymmetric-key audio steganography for Go — a library and a command-line tool.**

A sender hides a message using nothing but the recipient's public key. Only the
matching private key can read it back. The payload lives inside the audio
itself — not in tags, comments, or container metadata — so a plain digital
recording of a stream carries the message with it.

Output is Ogg Vorbis or any lossless format your FFmpeg can write: FLAC, WAV,
ALAC, WavPack, TTA, AIFF, CAF and the rest. The extension of `--output` picks
it, exactly as it does for `ffmpeg`.

`mist serve` goes one step further and runs a small live radio station: a folder
of tracks, a file or a remote stream, served as Ogg Vorbis over HTTP, with the current message in every
8-second frame and an admin API to change it on air. See
[serve](#serve-a-live-station).

Mist is built for learning: a place to explore steganography, hybrid
cryptography, and bitstream-level audio embedding in a codebase small enough to
read in an afternoon. Contributions and design discussion are very welcome.

---

## Contents

- [mist](#mist)
  - [Contents](#contents)
  - [How it works](#how-it-works)
  - [Requirements](#requirements)
  - [Install](#install)
  - [Command line](#command-line)
    - [embed](#embed)
    - [catch](#catch)
    - [formats](#formats)
    - [estimate](#estimate)
    - [analyze](#analyze)
    - [serve: a live station](#serve-a-live-station)
    - [Interrupting a run](#interrupting-a-run)
  - [Library](#library)
    - [Emitter](#emitter)
    - [Catcher](#catcher)
    - [Options](#options)
    - [Errors](#errors)
  - [Choosing a carrier](#choosing-a-carrier)
    - [Audio quality](#audio-quality)
  - [Supported formats](#supported-formats)
  - [Status and limitations](#status-and-limitations)
  - [Security notes](#security-notes)
  - [Development](#development)
  - [Ethics](#ethics)
  - [Contributing](#contributing)

---

## How it works

**The message is encrypted before it is hidden.** Mist uses a hybrid box in the
shape of `age` or NaCl's `box`: a freshly generated ephemeral X25519 key agrees a
secret with the recipient's public key, HKDF-SHA256 splits that secret into an
AEAD key, a position-selection key and a length mask, and ChaCha20-Poly1305 seals
the payload. The sender key travels as an Elligator 2 representative, which is
uniformly random bytes, because a bare X25519 key has a structure anyone can
test for. Because that sender key is ephemeral and generated per message, a
sender needs no long-term identity at all. An optional Ed25519 signature can be
added when you *do* want the recipient to know who sent it.

**The hiding place is the audio, and where exactly depends on the format.**
Mist always decodes the carrier to PCM and re-encodes it. For Ogg Vorbis it
then modifies the quantized residue values inside the resulting packets;
extraction is the mirror image and is far cheaper, Huffman-decoding the
bitstream and stopping before the inverse MDCT, so it never reanalyses PCM.
For a lossless format there is no bitstream surgery at all: a lossless encoder
returns its input samples bit for bit, so the bits go straight into the PCM
before encoding and are read back out of the decoded samples.

Everything else is identical either way. The values that carry bits are taken
in a keyed order, never sequentially, and a syndrome-trellis code chooses which
of them to change: about one value for every seven bits, preferring the changes
that disturb the audio least. Every encode carries the same number of bits per
value whether or not there is a real message — short payloads are padded with
CSPRNG filler. Presence and absence are meant to leave the same statistical
footprint. A lossless output also leaves digital silence alone, exactly as a
plain encoder does.

**Audio is divided into frames, and the message goes into the first one with
room for it.** The carrier is split into self-contained 8-second frames and
read once, front to back. A message that fits the first frame with room goes
there and stops; a longer one spreads from that frame across as many
*consecutive* frames as it needs, each independently sealed with its own
ephemeral key. Every frame not carrying a piece of the message is
filled with CSPRNG bytes at exactly the same density, so a carrying frame and
an empty one are statistically indistinguishable — the padding is not
decoration, it is what stops the payload's location being obvious. There is no
sync marker either: both sides derive frame boundaries from the timestamps
already present in the stream.

One consequence is worth knowing: a listener who joins a live broadcast after
the message's frame (or, for a longer message, after its first frame) has
passed recovers nothing, and a recording that loses that frame — or any one
frame of a longer message's span — loses the message.

Re-sealing (`--reseal`, `WithReseal`) is the opt-in answer for a broadcast: the
message is sealed again, under a fresh key, into every frame that holds it, so
a late listener reads it from the next whole frame. It has to fit one frame,
because a re-sealed message is never spread over several. A late listener can
only line up with the frames where the stream carries absolute time across the
join. Ogg Vorbis does. A lossless stream joined midway does not yet: raw FLAC
and WAV restart their clock, and libav mis-stamps the first packets of
FLAC-in-Ogg.

## Requirements

- **Go 1.27+**
- **A C compiler and system FFmpeg**, discoverable via `pkg-config`. All codec
  I/O goes through libav; Mist deliberately adds no other Vorbis or Ogg library.
  FFmpeg must be built with libvorbis. FFmpeg 7.1 (libavcodec 61.13) or newer is
  recommended, and CI builds against FFmpeg 9.1. Older builds compile through a
  fallback but are not tested. Distribution packages lag behind: on Ubuntu, take
  a current build such as [BtbN's prebuilt FFmpeg](https://github.com/BtbN/FFmpeg-Builds),
  as CI does.

```bash
# macOS
brew install ffmpeg pkg-config

# Debian / Ubuntu
sudo apt-get install pkg-config libavformat-dev libavcodec-dev libavutil-dev libswresample-dev libvorbis-dev
```

Building with `CGO_ENABLED=0` still type-checks against a pure-Go stub, which
keeps editors and vet happy, but every encode and decode then reports
unimplemented. Real use needs cgo.

## Install

```bash
# library
go get github.com/iSerganov/mist

# command-line tool
go install github.com/iSerganov/mist/cmd/mist@latest
```

On macOS the repository is also a Homebrew tap. The formula builds from source
against Homebrew's FFmpeg:

```bash
brew tap iSerganov/mist https://github.com/iSerganov/mist
brew install mist
```

The explicit URL is needed because the tap lives in this repository rather than
in a `homebrew-mist` one. Publishing a GitHub release runs
[bump-formula.yml](.github/workflows/bump-formula.yml), which points `url` and
`sha256` in [Formula/mist.rb](Formula/mist.rb) at the new tag and commits to `master`.

## Command line

`mist --version` prints the version. `make build` stamps it from `git describe`;
a `go install` reports the module version, and a plain `go build` reports `dev`.

The `mist` binary has several commands. Colour is enabled for terminals and turned
off automatically for pipes, `TERM=dumb`, and `NO_COLOR`; `--no-color` forces it
off.

### embed

```bash
mist embed --input song.ogg --data "the eagle lands at dawn"
```

```
  mist · embed

  carrier     song.ogg
  payload     23 bytes  text
  output      song.stego.ogg  vorbis · lossy, bits in the residues
  recipient   new keypair  no --key given

  → re-encoding carrier and embedding…

  ✓ embedded into song.stego.ogg  (129.8 KiB in 273ms)

  public key  song.stego.pub  share with senders
  private key song.stego.key  keep secret — required to read the message
  ! without the private key the message cannot be recovered
```

| Flag | Short | Required | Description |
|---|---|---|---|
| `--input` | `-i` | yes | Carrier audio: path, `file://` or `http(s)://` URL |
| `--data` | `-d` | one of | Text to hide |
| `--file` | `-f` | one of | Image, audio or other file to hide; give this or `--data`, not both |
| `--key` | `-k` | no | Recipient **public** key file; a keypair is generated when omitted |
| `--output` | `-o` | no | Destination file; its extension picks the format (default `<input>.stego.ogg`) |
| `--out-codec` | | no | Encoder to use when the container holds more than one, e.g. `alac` for `.m4a` |
| `--reseal` | | no | Repeat the message in every 8 s frame so a late listener still gets it; it must fit one frame |

`embed` reads the carrier once, writes the output as it goes and keeps about
one frame of audio in memory, whatever the carrier's length. The output goes to
a hidden temporary file beside `--output` and replaces it only when the run
succeeds, so a failed run leaves an existing file alone and `--output` may name
the input itself. A message too big for the carrier is only known at its end,
so that error comes after the work. An `http(s)` source with no known duration,
such as a live stream, is written until it ends or you press Ctrl-C, which
finishes the file properly.

**The output format follows the `--output` extension**, the same way `ffmpeg`'s
does:

```bash
mist embed -i song.mp3 -d "the eagle lands at dawn" -o song.flac
mist embed -i song.mp3 -d "the eagle lands at dawn" -o song.m4a --out-codec alac
```

A lossless output is worth preferring when you have the disk space: it is far
roomier and very nearly transparent. Across the 84 carriers of the last harness
run, a FLAC stego file averaged 87 dB SDR against the carrier and an Ogg Vorbis
one 28 dB. A lossless encode adds no loss of its own, and the only change is one
step in the last bit of one percent of the samples ([Audio quality](#audio-quality)). Run `mist formats` to see every target
your FFmpeg build can write. An unwritable one — a lossy format other than
Vorbis, or an extension FFmpeg does not know — fails immediately, before the
carrier is even read.

`--file` hides a file instead of text. The payload type follows the file's
content, not its extension: an image or audio file travels as such and comes
back under a generated name (`recovered-<frame>.jpg`), anything else keeps its
base name. A payload larger than one frame is spread across as many as it
needs, so a photo fits when the carrier is long enough; `mist estimate` reports
how much. Lossless output holds far more than Vorbis.

```bash
mist embed -i song.flac -f photo.jpg -o song.stego.flac
```

When `--key` is omitted, Mist generates a keypair and writes it beside the
output, named after it: `song.stego.pub` and `song.stego.key`. Keys are
hex-encoded so they can be inspected and pasted, and the private key is written
with mode `0600`. They are written only after the embed succeeds, so a failed
run leaves nothing behind. Give the public key to anyone who should be able to
send you messages; keep the private key — without it the message is gone.

### catch

```bash
mist catch --input song.stego.ogg --key song.stego.key
```

```
  mist · catch

  source      song.stego.ogg
  key         song.stego.key
  timeout     none, read to end of stream

  → listening…
  ▸ frame 0     23 B  the eagle lands at dawn

  ✓ 1 frame(s) recovered · end of stream
```

| Flag | Short | Required | Description |
|---|---|---|---|
| `--input` | `-i` | yes | Source to read: path, `file://` or `http(s)://` URL |
| `--key` | `-k` | yes | Private key file |
| `--timeout` | `-t` | no | Go duration; `0` (the default) reads until the stream ends |
| `--out-dir` | | no | Directory for recovered images, audio and files (default `.`) |
| `--partial` | | no | Keep what arrived of a spanned message that was cut short |

Text is printed. Any other payload is written to `--out-dir` and its path is
printed. Only the last element of a stored name is used, and an existing file is
never replaced: a taken name becomes `name-1.ext`, `name-2.ext`.

A message spread over several frames is lost when one of its frames is. With
`--partial`, `catch` keeps the part that arrived before the gap instead: text is
printed, anything else is saved with a `.partial` suffix, and a warning says how
much of the message that is. On a terminal, `embed` and `catch` show which frame
they are on and how much of a spanned message has arrived.

A successful scan reports one message, whether it rode in a single frame or
spread across several — `FrameIdx` names the frame where it started. `catch`
keeps reading to the end regardless, because that frame may be anywhere in the
file. A file ends by itself; a live stream runs until `--timeout` elapses or
you interrupt it. The command exits non-zero when nothing was recovered.

Frames that carry no message and frames sealed for somebody else's key are
indistinguishable, so both are skipped in silence. `catch` will never tell you
"something was here but I could not read it" — that distinction would itself be
a signal worth detecting.

`catch` takes no format flag. The stream itself says whether the bits are in
Vorbis residues or in PCM samples, so a FLAC and an Ogg are read by the same
command.

### formats

```bash
mist formats
```

```
  mist · formats

  .aif        aiff        pcm_s16be · lossless, bits in the samples
  .caf        caf         alac · lossless, bits in the samples
  .flac       flac        flac · lossless, bits in the samples
  .ogg        ogg         vorbis · lossy, bits in the residues
  .wav        wav         pcm_s16le · lossless, bits in the samples
  .wv         wv          wavpack · lossless, bits in the samples
  …
```

The list is not kept inside Mist — it is what the libraries on your machine
report. Give `embed --output` one of those extensions, and name the encoder
with `--out-codec` where a container holds more than one. `--out-codec` accepts
either name libav knows a codec by, the encoder's or the codec's, so both `dca`
and `dts` work.

### estimate

```bash
mist estimate --input song.ogg
```

```
  mist · estimate

  carrier     song.ogg
  target      ogg/vorbis  vorbis · lossy, bits in the residues

  → decoding and probing capacity…

  source      vorbis · lossy  44100 Hz · 2ch · 128 kbps · 24s

  frames      ████████████████████████  3/3 usable  3 total
  frame cap   77 B  largest message sent in one frame
  total cap   241 B  largest message spanning every usable frame

  ✓ this carrier can be used with `mist embed`
```

| Flag | Short | Required | Description |
|---|---|---|---|
| `--input` | `-i` | yes | Carrier audio: path, `file://` or `http(s)://` URL |
| `--output` | `-o` | no | Target container, or an output path whose extension names one (default `ogg`) |
| `--out-codec` | | no | Encoder to use when the container holds more than one, e.g. `alac` for `.m4a` |

`estimate` decodes the carrier and re-encodes it for the same target `embed`
would write — `--output`/`--out-codec` pick that target the same way, and no
`--data` or `--key` is needed, since capacity does not depend on the message or
the recipient. `source` is read straight from libav: the carrier's own codec,
container, sample rate, channel count, bitrate (when the source reports one)
and duration.

It reports the real limit `embed` enforces: for Vorbis it groups the
encoder's actual packets into stego frames and counts each one's genuinely
eligible residues, and for a lossless target it computes each frame's sample
capacity directly. `frame cap` is the largest message `embed` writes into one
frame unspanned: the room of the first frame with any, since a bigger message
is spread from there.
`total cap` is the largest message `embed` could carry overall by spreading it
across every usable frame in turn, for one that doesn't. A carrier that
cannot fit even the protocol envelope in any frame exits non-zero with the
same hint `embed` would give:

```bash
mist estimate --input tiny.wav
```

```
  mist · estimate

  carrier     tiny.wav
  target      ogg/vorbis  vorbis · lossy, bits in the residues

  → decoding and probing capacity…

  source      pcm_s16le · lossless  44100 Hz · 2ch · 1411 kbps · 0s

  frames      ░░░░░░░░░░░░░░░░░░░░░░░░  0/1 usable  1 total
  frame cap   0 B  largest message sent in one frame
  total cap   0 B  largest message spanning every usable frame

  ✗ mist: carrier has no frame with room for the payload — quiet or tonal audio
    yields too few usable residues; try a longer or richer carrier, or a
    lossless --output format, which holds far more
```

A lossless target is cheap to check — capacity there is arithmetic over the
sample count, so no full encode is needed — while a Vorbis target costs what
`embed` costs, since only the encoder's real residues say how many are
eligible.

### analyze

```bash
mist analyze ~/Music/incoming            # default: the current folder
mist analyze . --reference originals/carrier.wav
```

`analyze` is interactive. It browses a folder: a `..` row for its parent, its
subfolders, then the audio files in it. Each file is shown with what libav
reports about it (the fields `ffprobe` shows: codec, container, sample rate,
channels, bitrate, duration) and its size. Files libav cannot decode as audio
are left out.

| Key | Does |
|---|---|
| `↑`/`↓` (`k`/`j`) | move |
| `enter` (`→`/`l`) | open the folder, or analyze the file |
| `←`/`backspace` (`h`) | go up to the parent folder |
| `/` | filter by name |
| `r` | mark the file as the original to compare against (again to clear) |
| `pgup`/`pgdown` | page through a long folder |
| `b`/`esc` | back to the list from a report; `esc` also cancels a running analysis |
| `q` | quit |

Every audio format is analyzed, and the report asks two separate questions.

**Does it carry a Mist message?** This part runs every stage of
[`make harness`](#development) that one file supports, in the harness's order,
and gives a calibrated probability.

| Stage | What it asks |
|---|---|
| format | Could Mist have written this at all? Mist writes only Ogg Vorbis and lossless audio, so any other lossy file (MP3, AAC, Opus) is 0% for Mist. Its other-tool checks still run |
| chi-square, spa, rs, hcf-com | The classical LSB detectors, on the values Mist embeds into: grid samples for lossless audio, residue indices for Vorbis |
| classifier, markov, rich | The trained wardens, scoring the file with the models the calibration run fitted |
| dead tail | Is the end constant while the start is not, as embedding without filler would leave it? |
| fingerprint | Re-encodes the file with the `ffmpeg` command line at its own settings and compares container and metadata field by field. Context only: any encoder other than ffmpeg differs too. Needs `ffmpeg` and `ffprobe` on `PATH` |
| known cover, sdr | Only with a reference (below) |
| selection, key-aware | Not run: they need the recipient's public key, which `analyze` neither needs nor accepts |
| invariance, perceptual | Not run: they need two embeddings of the original, or ViSQOL/PEAQ |

**Did any other tool hide data in it?** These checks look where steganography
tools and file-joining tricks put data outside the audio itself. None of them is
calibrated, since there is no corpus of other tools' output to calibrate
against, so each reports a level (none, low, medium, high) with the reasons for
it, never a percentage.

| Check | What it looks for |
|---|---|
| container | Bytes after the end of the audio that no tag format accounts for (MP3, AAC, Ogg, WAV, AIFF, MP4), bytes between frames, unknown WAV/AIFF chunks and MP4 atoms, padding that is not empty, files appended to cover art (ID3 `APIC`, FLAC `PICTURE`), large binary `PRIV`/`GEOB` frames, and tag text that reads like base64 or hex. ID3v1, APEv2, Lyrics3 and MusicMatch tags, XMP packets, Content Credentials (`C2PA`), Pro Tools and broadcast chunks, and runs of `0x00`/`0xFF` fill are recognised as ordinary |
| mp3 header bits | The private, copyright, original and emphasis bits of every frame. An encoder sets them once per file; changing from frame to frame they carry one bit per frame |
| mp3 ancillary | The bits between one frame's audio and the next. Encoders leave them zero or write their own name and padding (LAME writes `LAME3.100UUUU…`); anything else, at the entropy of encrypted data, is a payload |
| mp3 granules | Context only: the parity of each granule's length, where MP3Stego hides its bits. An honest encoder's lengths have random parity too, so this cannot be scored without the encoder that made the file |
| silence | Lossless files only: isolated ±1 samples dropped into digital silence, the trace LSB-replacement tools leave. Dither fills silence densely and a fade reaches ±1 in runs, so neither counts |

A tool that changes audio samples as carefully as Mist does leaves nothing
these checks can see; they catch the far more common tricks.

```
  mist · analysis · 02 - Ride the Lightning.mp3
  mp3 · lossy · 44100 Hz · 2ch · 320 kbps · 6m57s · 15.9 MiB

  Mist's own embedding  calibrated
  ✓ format           mp3 is lossy and not Vorbis: Mist cannot write it, so it carries no Mist message

  Any steganography tool  structure and format checks, not calibrated
  ✓ container        nothing hidden found
  ✓ mp3 header bits  nothing hidden found
  ✓ mp3 ancillary    nothing hidden found; 214484 bytes of ancillary data, 0 bytes of it neither zero…
  i mp3 granules     context: 63910 granules, 49.7% of lengths odd; no Xing/Info header, …
  · silence          not run: needs exact samples; a lossy decode is not
  ╭──────────────────────────────────────────────────────────────────────╮
  │  Summary                                                             │
  │  Not found                                                           │
  │    ○ mp3 is lossy and not Vorbis: Mist cannot write it, so it        │
  │      carries no Mist message                                         │
  │    ○ no data hidden outside the audio: container, mp3 header bits,   │
  │      mp3 ancillary                                                   │
  │  Mist message:          0%  Mist cannot write this format            │
  │  Other steganography:   NONE  nothing found by the structure and     │
  │                         format checks                                │
  ╰──────────────────────────────────────────────────────────────────────╯
```

The checks were tuned against 1,851 real files: radio captures, streamed AAC
segments, ads, rips and editor exports. Two were flagged high, both radio files
with genuinely unexplained bytes after the last frame, and one medium, a WAV with
a non-standard chunk. Read high as "data is here that no player reads", not as
proof of a hidden message.

**What the Mist percentage means.** Each detector's score is read against the
calibration built into the binary (`make calibrate`, below): how often clean and
stego files of the same format scored like this one in that run. That gives a
likelihood ratio per detector, capped at 20 to 1. The probability is the
average of their logarithms applied to a 50% prior. It is an average, not a
sum, because the detectors read overlapping features of the same file and
summing would count that evidence several times. **50% means no evidence either
way**, and that is what most files score: Mist is designed so these detectors
stay at chance, and the harness measures that they do. Read a blind result as
"a warden without the original could tell this much", not as proof either way.
The report names the calibration run it used. A lossless codec the calibration
has no entry for borrows another lossless one, and the report says so.

**With the original.** Pass `--reference <file>`, or highlight a file in the
list and press `r` to mark it (a `REF` badge appears; `r` again clears it). The
next analysis then also encodes that original through Mist's own encoder with
nothing embedded and compares its values with the file's. Encoding is
deterministic, so a clean encode of the same original matches exactly, while a
Mist file differs in a small share of values (about 0.13%), each sample by
exactly ±1. Either result decides the Mist probability (1% or 99%) and the
summary says so. A reference that is not the file's original differs in far more
values than Mist ever changes. It is reported and ignored, and the blind result
stands. For Vorbis this also needs the same libvorbis build that made the file.
With a reference, the fingerprint compares against ffmpeg's encode of the
original, which is the harness's own comparison, and `sdr` reports the
signal-to-distortion against it.

`analyze` needs a terminal: it refuses to run with its input or output
redirected.

### serve: a live station

`serve` runs a small radio station. It plays a folder of tracks, a single file or
a remote `http(s)` stream as one continuous Ogg Vorbis stream over HTTP, and hides a message in that stream that
only the holder of the private key can read. An admin can change the message
while the station is on air, without restarting it and without listeners
reconnecting.

```bash
make keys                      # writes keys/mist.pub and keys/mist.key
export MIST_ADMIN_TOKEN=$(openssl rand -hex 16)
mist serve --input ~/Music/station --key keys/mist.pub --data "meet at nine"
mist serve --input https://radio.example.com/live.m3u8 --key keys/mist.pub --data "meet at nine"
```

```
  mist · serve

  listen      http://[::]:8000/stream.ogg
  admin       PUT /admin/message

  → on air…
```

**What it does.**

- **Plays what `--input` names.** A folder plays in a loop (below). A single
  file plays over and over. An `http(s)` URL, any stream FFmpeg reads (Icecast,
  HLS, a plain file on a server), is relayed live; when it ends the station
  opens it again, and when it cannot be opened the station stops.
- **Plays a folder in a loop**, in file-name order. The folder is read again
  each time round, so a track you add plays from the next round. Files that are
  not audio are skipped. One encoder plays every track, so a track whose sample
  rate or channel count differs from the first playable one is skipped too, with
  a warning on stderr. Convert such files first, for example with
  `ffmpeg -i in.flac -ar 44100 -ac 2 out.flac`.
- **Encodes once, for every listener.** The stream is decoded, embedded and
  encoded once. Every listener reads the same encoded pages, so a listener costs a
  socket write, not an encode. Nothing after the encoder transcodes, because a
  second encode would erase the message.
- **Carries the message in every frame.** The audio is cut into 8-second stego
  frames, and each frame carries the current message sealed under its own fresh
  key, as with `embed --reseal`. Each frame can be read on its own. The message
  must fit one frame: roughly 100 to 180 bytes of text in a Vorbis frame of
ordinary music.
- **Plays in real time.** The encoder runs at the pace the audio plays, so the
  stream is live, not a fast download.
- **Lets a listener tune in at any moment.** A new listener first receives the
  codec headers, then audio from the start of the latest stego frame. A recording
  of any 16 seconds of the stream holds at least one whole frame, and therefore
  the message. The station keeps only the last two frames, about 16 seconds of
  audio, in memory. A listener that falls further behind skips ahead to the latest
  frame start rather than making the server hold more.

**Flags and environment.**

| Flag / variable | Default | Meaning |
|---|---|---|
| `--input`, `-i` | required | What to play: a folder (subfolders and files that are not audio are skipped), a file, or an `http(s)` URL |
| `--key`, `-k` | required | Recipient's public key file (hex, as `embed` writes it) |
| `--data`, `-d` | required | Message carried until an admin changes it |
| `--addr` | `:8000` | Address to listen on. Listeners tune in at `/stream.ogg` |
| `MIST_ADMIN_TOKEN` | required | Bearer token for the admin API. It is an environment variable rather than a flag, so it never appears in a process listing |

`make serve INPUT=... KEY=... DATA=... [ADDR=...]` does the same, with
`MIST_ADMIN_TOKEN` set in the environment.

**Listening.** Any player that plays Icecast-style Ogg streams works:

```bash
ffplay http://localhost:8000/stream.ogg
vlc    http://localhost:8000/stream.ogg
```

Browsers that play Ogg Vorbis can open the URL directly.

**Recovering the message.** The recipient records some of the stream and runs
`catch` on the recording, or points `catch` at the stream itself:

```bash
curl -s -m 30 http://localhost:8000/stream.ogg -o heard.ogg
mist catch --input heard.ogg --key keys/mist.key

mist catch --input http://localhost:8000/stream.ogg --key keys/mist.key --timeout 30s
```

The frame a listener joins in is incomplete. `catch` says so once and reads
every whole frame after it.

**Admin API.**

| Request | Body | Responses |
|---|---|---|
| `PUT /admin/message` with `Authorization: Bearer <MIST_ADMIN_TOKEN>` | The new message, as plain text, at most 64 KiB | `204` changed · `400` empty body · `401` missing or wrong token · `413` body too large |

```bash
curl -X PUT -H "Authorization: Bearer $MIST_ADMIN_TOKEN" \
     --data "plans changed: ten" http://localhost:8000/admin/message
```

The new message goes out from the next stego frame the encoder starts, never
part-way through one, so no frame carries half of each. Listeners stay
connected. A recording made across the change reads the old message from frames
before it and the new one from frames after it.

**Stopping.** `Ctrl-C` (or `SIGTERM`/`SIGHUP`) flushes the encoder and ends the
stream. Connected listeners get its last pages, so a recording in progress is a
complete file; any still sending after 5 seconds are cut off. Then `serve`
exits 0.

**Limits of this first version.**

- Ogg Vorbis over HTTP, one mount and one rendition. No HLS, RTSP, RTMP or
  WebRTC yet, and no lossless renditions.
- One input, chosen at start. Switching it means restarting `serve`; there is no
  crossfade between tracks, no fallback and no Icecast source ingest yet. A
  remote stream that drops mid-read stops the station rather than reconnecting.
- No resampling, so all tracks must share the first track's rate and channel
  count.
- A message too large for a frame is not carried, and nothing reports it. Keep
  messages short. `mist estimate` on one of the tracks shows the room a frame
  has (`frame cap`). Low-bitrate speech can leave no room at all. On a 32 kHz
  talk-radio HLS stream no frame held even an 8-byte message (78 bytes sealed),
  so the station played but carried nothing. `mist embed --reseal` on the same
  source says so loudly; use it to check a stream first.
- A track that disappears between the folder being read and it being played
  stops the station, and so does a folder left with nothing playable.
- The admin API accepts up to 64 KiB, far more than a frame holds, so a long
  message is accepted and then never carried.
- Listeners need no credentials, and the admin API has a single token. Put the
  station behind a TLS-terminating proxy if the token crosses a network.

### Interrupting a run

Every command installs a signal handler for `SIGINT`, `SIGTERM` and `SIGHUP`,
which cancels the context it runs under. `catch` stops listening and reports
whatever it recovered up to that point; `embed` abandons the run without writing
an output file or any keys, since a half-embedded carrier is of no use to
anybody; `serve` ends its stream for every listener and goes off air. `SIGKILL` cannot be trapped by any process, so it terminates the tool
immediately as it would anything else.

## Library

Runnable Godoc examples live in the [example](example) package
(`go test ./example`).

### Emitter

```go
pub, priv, err := mist.GenerateKeyPair()

emitter, err := mist.NewEmitter(pub)
stego, err := emitter.EmbedReader(ctx, carrier, mist.Text("hello"))
defer stego.Close()
io.Copy(dst, stego)
```

`Embed(ctx, source, payload)` takes a path or URL, `EmbedReader` an open
`io.Reader`, and `EmbedFile` an `*os.File`. All three return an
`io.ReadCloser` over the finished stego stream, which the caller must close.

`EmbedTo(ctx, source, dst, payload)` writes to any `io.Writer` as the carrier is
read, holding about one stego frame of audio in memory:

```go
emitter, err := mist.NewEmitter(pub, mist.WithFormat("ogg"), mist.WithReseal())
err = emitter.EmbedTo(ctx, "https://radio.example.com/live.ogg", dst, mist.Text("on air"))
```

When `dst` can seek (a file) the container header is completed at the end.
Otherwise, a pipe included, it is left as `ffmpeg` leaves it on a pipe, so a
streamed FLAC states no length and a container that must seek, such as `.m4a`,
fails. A failure, `ErrNoCapacity` included, can leave `dst` written: the carrier
is read once, so a message too big for it is only known at its end. A URL that
reports no duration is treated as live: cancelling `ctx` ends the stream
cleanly and returns nil. `Embed` refuses such a source with `ErrInvalidSource`,
because it returns a finished stream. Network reads give up as soon as `ctx` is
cancelled.

`Broadcast(ctx, program, dst)` is the engine behind `mist serve`. It plays a
`mist.Program`'s tracks back to back as one continuous Ogg Vorbis stream, and
asks the program for its message once per stego frame:

```go
type Program interface {
	Next(ctx context.Context) (string, error) // next track's path or URL; io.EOF ends
	Message() mist.Payload                    // payload for the frame about to be written
}

err = emitter.Broadcast(ctx, program, dst)
```

Timestamps run on across tracks, so frame indices do too. A message change takes
effect at the next frame. Every track must share the first one's rate and
channel count (`ErrCarrier` otherwise), and a lossless target is
`ErrUnsupportedCodec`. Cancelling `ctx` flushes the stream and returns nil.
`Message` may be called from a goroutine other than the caller's.

A `Payload` is a type and bytes. `mist.Text(s)`, `mist.Image(b)` and
`mist.Audio(b)` build the first three; `mist.File(name, b)` also remembers a
file name, and `Payload.FileName()` splits it back into name and content on the
other side. The type is encrypted with the data, and a payload larger than one
frame is spread across several, so a photo fits in a long enough carrier.

```go
file, err := mist.File("report.pdf", pdf)
stego, err := emitter.EmbedReader(ctx, carrier, file)
```

The output format is Ogg Vorbis unless you ask for another:

```go
emitter, err := mist.NewEmitter(pub, mist.WithFormat("song.flac"))
```

`WithFormat` takes what `ffmpeg -f` takes — a container short name, or the
output path whose extension names one — and `WithCodec` is `-c:a`, for the
containers that hold more than one encoder. An unwritable target is
`ErrUnsupportedCodec` from `NewEmitter`, before any carrier is read.
`mist.Formats()` lists what the installed FFmpeg can write, and
`mist.LookupFormat(name, codec)` resolves one without constructing an Emitter —
useful for deriving an output filename from its `Ext`.

`mist.EstimateCapacity(ctx, source, format, codec)` decodes source the way
`Embed` would for that target and reports a `Capacity`, without writing
anything out or needing a recipient key: `Source` (the carrier's own codec,
container, rate, channels, bitrate and duration, straight from libav),
`Frames` and `Usable` (how many have room to contribute), `FrameCapacity`
(the largest plaintext `Embed` writes into one frame unspanned, set by the
first frame with room), and
`TotalCapacity` (the largest plaintext `Embed` could carry overall by
spreading it across every usable frame when it doesn't fit in one).

### Catcher

```go
catcher, err := mist.NewCatcher(priv)
results, err := catcher.Listen(ctx, "https://radio.example.com/live.ogg")
for r := range results {
    fmt.Println(r.FrameIdx, r.Payload.Type, len(r.Payload.Data))
}
if ctx.Err() != nil {
    // stopped by the caller rather than by end of stream
}
```

`Listen` accepts a path or URL and streams results as they are recovered. The
channel closes when the source ends **or** when the context is cancelled; check
`ctx.Err()` afterwards to tell the two apart. `ListenReader` does the same over
an open reader, and `Extract` scans an `*os.File` synchronously and returns a
slice. Prefer `Listen` for live sources: `ListenReader` buffers a non-seekable
reader in full before it starts.

### Options

| Option | Applies to | Purpose |
|---|---|---|
| `WithSenderAuth(priv)` | Emitter | Add an Ed25519 signature over the plaintext |
| `WithFormat(name)` | Emitter | Output container, or the output path naming one (`ffmpeg -f`) |
| `WithCodec(name)` | Emitter | Encoder override for a container holding several (`ffmpeg -c:a`) |
| `WithMaxRetries(n)` | Catcher | Tolerate transient read failures on a live source |
| `WithBackoff(d)` | Catcher | Pause between those retries |
| `WithLogger(*slog.Logger)` | Catcher | Receive diagnostics such as joining mid-frame |
| `WithReseal()` | Emitter | Seal the message again into every frame that holds it, for late listeners |
| `WithEmitProgress(f)` | Emitter | Call `f` after each frame is embedded |
| `WithCatchProgress(f)` | Catcher | Call `f` for each frame scanned and each chunk of a spanned message received |
| `WithPartial()` | Catcher | Return the start of a spanned message cut short, with `Result.Partial` set |

The logger is discarded by default and never receives failed decrypts.
Progress never reports one either: a frame that fails to decrypt is scanned
exactly like a frame that carries nothing. A `Partial` result holds the bytes
that arrived, in order up to the first missing frame, and `Total` is the length
the sender declared. It can never carry a signature.

### Errors

| Sentinel | Meaning |
|---|---|
| `ErrInvalidKey` | Key missing or the wrong size |
| `ErrInvalidPayload` | Payload malformed or too large for a frame |
| `ErrInvalidSource` | Empty, nil or unusable source argument |
| `ErrUnsupportedCodec` | Carrier codec Mist cannot decode, or an output format it cannot embed into |
| `ErrCarrier` | Source could not be opened, demuxed or decoded |
| `ErrNoCapacity` | No frame had room for the message, so nothing was embedded |

`ErrNoCapacity` is deliberately loud. Everything on the *reading* side fails
silently, but an `Embed` that quietly produced a file containing nothing would be
a much worse outcome than an error.

## Choosing a carrier

This matters more than it might seem — **for an Ogg Vorbis output**. A lossless
output has none of the constraints below: every sample can carry a bit, so any
audio will do and the only limit is length. If a carrier is rejected or the
quality cost bothers you, writing FLAC instead of Ogg is usually the answer.

For Vorbis, the payload rides in quantized residues, and quiet or purely tonal
audio simply does not produce many usable ones. A pure
440 Hz sine wave yields so few that an 8-second frame cannot hold even the
64-byte envelope, and `embed` fails with `ErrNoCapacity` rather than writing a
file that silently carries nothing.

Music, speech, and anything with broadband content are all comfortable carriers.
As a rough sense of scale, an 8-second Vorbis frame of ordinary stereo music
holds about 100 to 180 bytes — a sentence or two, not a document. Capacity is
deliberately modest: embedding is confined to the frequencies where it cannot
be heard, and every extra byte is extra distortion.

A message that fits in one frame only ever cares about that frame's own
room, so for it a longer carrier buys nothing — a *richer* one does. A longer
message that needs to spread across several frames is different: it draws on
every usable frame in turn, so there a longer carrier directly means more
room. Either way, if your message does not fit at all, shorten it or pick a
carrier with more high-frequency content.

Capacity depends on the carrier and the target, so there is no fixed per-frame
figure: on two real songs a Vorbis frame held 106 and 176 bytes and a FLAC frame
812 and 890. For the real number ahead of time, without producing any output,
use `mist estimate` (or `EstimateCapacity` from Go); see [estimate](#estimate).

### Audio quality

Mist always decodes and re-encodes, so some loss is unavoidable for a lossy
*output* — but the embedding itself should be inaudible. For Vorbis, Mist keeps
the carrier's quality: it encodes in VBR at the `-q:a` level whose nominal rate is
nearest the source's bitrate scaled by how efficient its codec is (MP3 ×0.75, AAC
×1, Opus ×1.3, Vorbis ×1), and at q8 for a lossless source. A 192 kbps MP3
becomes q5 (160 kbps nominal). The payload is written only above 6 kHz at a low
density. Lossless output keeps the carrier's depth as `ffmpeg` would: a 24-bit or
float source is written at 24 bits wherever the codec allows it.

Measured by `make harness` on 84 carriers (the first five minutes of each,
2026-10-06; full numbers in [REPORT.md](REPORT.md)). SDR is signal-to-distortion
against the decoded carrier, higher is better. The embedding cost is what the
message adds on top of Mist's own re-encode with nothing embedded:

| Output | Mist output SDR, mean (worst) | Embedding cost, mean (worst) |
|---|---|---|
| Ogg Vorbis | 27.6 dB (24.0) | 0.02 dB (0.03) |
| FLAC | 86.7 dB (35.9) | 0.00 dB (0.01) |
| WAV | 71.5 dB (35.9) | 0.01 dB (0.02) |

For Vorbis, the re-encode itself dominates; that is the price of the format,
not of the steganography. A lossless output has no transcode underneath, and
the only change is one step in the last bit of one percent of the samples. Its
worst case, 35.9 dB, is a carrier that a plain re-encode with nothing embedded
already takes to 35.9 dB, so the message adds nothing measurable there.

## Supported formats

**Input is whatever your FFmpeg can decode.** The carrier is decoded to PCM and
re-encoded, so it need not already be in the output format, and Mist keeps no
list of acceptable inputs: it carries libav's own codec id through and asks
libav whether a decoder exists. MP3, FLAC, WAV, Opus, AAC/M4A, ALAC and the rest
all work if your build supports them, and a format yours cannot decode is
reported as `ErrUnsupportedCodec` naming the codec. Sample format does not
matter either — FLAC's integer samples and Vorbis's floats are normalised alike.

**Output is Ogg Vorbis or any lossless codec your FFmpeg can encode.** That
list is not Mist's either: a format qualifies when libav reports an encoder for
it and its codec descriptor carries `AV_CODEC_PROP_LOSSLESS`. `mist formats`
prints what yours offers — typically FLAC, WAV, ALAC, WavPack, TTA, AIFF, CAF,
W64, AU and the raw PCM containers.

The two kinds of output are not two features, they are two hiding places for
the same protocol:

| | Ogg Vorbis | any lossless format |
|---|---|---|
| bits live in | quantized residues | PCM sample LSBs |
| extraction | Huffman-decode, stop before the iMDCT | decode; the samples are unchanged |
| room in an 8-second frame | ~100–180 bytes of music | ~800–900 bytes at 44.1 kHz stereo |
| SDR against the carrier | ~28 dB mean | ~70–87 dB mean |
| carrier must be | broadband; tonal audio may not fit | long enough; silence carries nothing |
| file size | small | large |

Frame layout, keyed positions, density, filler and crypto are identical in both.

A lossy output other than Vorbis is refused. Mist can only hide bits it can
still find afterwards, and it has no way to rewrite an MP3 or AAC bitstream —
`ErrUnsupportedCodec`, raised by `NewEmitter` before the carrier is read.

Two things follow from re-encoding. An Ogg Vorbis input is still decoded and
re-encoded, with the generation loss that implies: Mist owns the whole encode
path and does not patch somebody else's existing bitstream. And a stego file
survives being copied byte for byte, but not being transcoded — converting a
stego FLAC to MP3, or even back to Vorbis, destroys the message.

## Status and limitations

Phases 1 and 2 are complete, and Phase 3, the live server, has started.

- **Phase 1:** crypto, wire framing, the libav cgo layer, Vorbis residue parse
  and rewrite, lossless sample-domain embedding, keyed position selection,
  constant-density embedding, the Emitter, the Catcher, the CLI and the
  `make harness` measurement suite. The lossless path is verified end to end for
  FLAC, WAV, ALAC, WavPack, TTA, AIFF and CAF.
- **Phase 2:** messages spread over several frames, image, audio and file
  payloads, real capacity estimates, progress reporting and partial recovery.
- **Phase 3 so far:** streaming embed in one pass with one frame in memory,
  re-sealing for late listeners, and `mist serve`, the first station.

What changed release by release is in [CHANGELOG.md](CHANGELOG.md).

Known gaps, all recorded in [CLAUDE.md](CLAUDE.md):

- `EmbedReader` still reads a reader that cannot seek into memory first. Live
  sources belong in `EmbedTo` with a URL.
- `mist serve` is the first step of the live server: one input (a folder, a file
  or a remote stream), one Ogg Vorbis mount over HTTP, no crossfade, ingest or other protocols yet. See
  [serve](#serve-a-live-station).
- A late listener lines up with a re-sealed stream only in Ogg Vorbis. Lossless
  streams joined midway are not realigned yet.
- A listener that joins mid-frame cannot align to that frame; it says so once and
  resumes cleanly from the next one.
- A read blocked inside a Go reader, such as a pipe behind `ListenReader`, cannot
  be interrupted and outlives its context until it returns. Network reads from a
  URL give up when the context ends. `Listen`'s channel still closes immediately on cancellation, so
  callers are unaffected.

## Security notes

The design target is a passive warden who knows exactly how Mist works and has
the file, but not the private key — Kerckhoffs's principle, with all security
resting on the key. Encrypting the payload stops it being *read*; the keyed
position selection and constant embedding density are what aim to stop it being
*noticed*.

One consequence is worth spelling out: position selection derives from the
recipient's **public** key, which is not a secret. Anyone holding it can work out
which residues to look at, so everything they would find there must be
indistinguishable from noise — which is why the ciphertext length is masked with
a subkey derived from the ECDH shared secret rather than stored in the clear.

Explicitly **not** goals in Phase 1: surviving a digital-to-analog-to-digital
round trip, surviving re-encoding by a different encoder, embedding into
pre-existing files produced elsewhere, and deniability under coercion
(undetectability and deniability are different guarantees).

**What is and is not claimed.** Mist is not proven undetectable. The measure
used is Cachin's: the system is ε-secure when the relative entropy between
innocent files and Mist's output is at most ε, and by Pinsker's inequality a
detector with AUC *a* proves ε ≥ 2(a − 0.5)². `make harness` can only produce
such lower bounds, from the detectors it runs, so an AUC at chance means those
detectors found nothing, not that nothing exists. The square-root law also
applies: at a fixed 1% rate, detectability grows with the amount of audio a
warden collects, and the harness pools at most six files.

**What the harness measured** on 84 carriers in five kinds of audio (MP3 and Opus
decodes, 16-bit and 24-bit FLAC, and a few WAVs), the first five minutes of each,
against a plain `ffmpeg` encode of the same carrier. File-level AUC, with 95%
intervals bootstrapped by carrier:

- **Over the whole corpus** no detector reaches more than 0.55 on FLAC or WAV. The
  largest is the classifier on FLAC, 0.548 (0.523–0.577), an ε lower bound of 0.005
  (up to 0.012). The warden who knows the public key sits at chance, 0.512
  (0.494–0.535); it scored 1.000 until the ephemeral key was sent as an Elligator 2
  representative.
- **Within one kind of audio** the picture is worse. Trained and scored on a single
  folder, the classifier separates FLAC from 24-bit live recordings (9 carriers)
  with AUC between 0.89 and 1.00, Opus-sourced carriers at 0.98 and MP3-sourced
  ones at 0.94. Chunk by chunk the signal is faint (AUC about 0.51); it shows once
  a file's chunks are averaged. A warden who knows what kind of audio to expect
  can do this, so the whole-corpus numbers understate what a targeted one sees.
- **Ogg Vorbis** is detected more clearly: HCF-COM reaches 0.584 (0.543–0.631),
  ε ≥ 0.014 (up to 0.034), and a warden who pools files does better, 0.60, 0.69
  and 0.78 for 1, 3 and 6 files. That is the square-root law at work. Ogg keeps the
  source's quality, so it also differs from ffmpeg's default q3 (all MP3-sourced
  carriers map to q8, 256 kbps against 112); a warden can read the level from the
  header.
- **A small CNN** trained across the whole corpus finds nothing in FLAC (0.501,
  0.496–0.508) or WAV (0.503) but does find Ogg Vorbis: 0.612 (0.559–0.677), an
  ε lower bound of 0.025 (up to 0.063).
- **Length.** Mist used to keep the decoder delay and padding of an MP3 or Opus
  carrier, so its output ran a few hundred samples longer than ffmpeg's encode on
  41 of the 84 carriers. It now drops them the way ffmpeg does.

**Running a station.** `mist serve` changes who holds what:

- The station encrypts for the recipient, so whoever runs it, and whoever sets
  the message through the admin API, sees the plaintext. The station needs only
  the public key, never the private one.
- The admin token and each new message travel in plain HTTP unless the station
  sits behind a TLS proxy. Anyone who can read that traffic learns the message,
  and that the stream carries one.
- Listeners are anonymous, and the admin endpoint has no rate limit. Keep the
  admin path off the public internet, or restrict it at the proxy.
- The stream must reach listeners unchanged. A relay or CDN that transcodes it,
  even back to Vorbis, destroys the message.

**Known-cover attack.** A warden who has the original carrier, or can get it
(public music), re-encodes it and diffs. The embedded ±1 changes are exactly the
difference that finds, in both domains, with certainty. No embedding that changes
the file prevents this, and the harness cannot measure it. Do not embed into audio
that is publicly available.

## Development

```bash
make build                       # -> bin/mist
make keys                        # X25519 keypair via OpenSSL -> keys/mist.{pub,key}
make embed INPUT=song.mp3 DATA="hello" OUTPUT=out.flac KEY=keys/mist.pub   # RESEAL=1 repeats it every frame
make catch INPUT=out.flac KEY=keys/mist.key TIMEOUT=30s
make formats                     # output formats this FFmpeg build can write
make estimate INPUT=song.mp3 OUTPUT=out.flac   # capacity check, no key needed
make analyze DIR=~/Music REFERENCE=original.wav  # interactive warden; REFERENCE optional
MIST_ADMIN_TOKEN=secret make serve INPUT=~/Music/station KEY=keys/mist.pub DATA="hello"  # live station on :8000
make test                        # verbose: -v -race -cover, full tracebacks
make test LOG=trace              # ...and libav logging turned all the way up
make test-quiet                  # same run, results only
make lint                        # golangci-lint run --timeout=5m
make corpus CORPUS_OUT=/path/outside/repo  # generated PCM corpus plus a sealed holdout
make harness CORPUS="$CORPUS" CORPUS_MANIFEST=testdata/harness/corpus.example.json
make cnn-warden CORPUS="$CORPUS" CORPUS_MANIFEST=testdata/harness/corpus.example.json
make calibrate CORPUS="$CORPUS" CORPUS_MANIFEST=testdata/harness/corpus.example.json
```

`make harness` re-encodes every file in `CORPUS` (or a built-in synthetic set
when it is empty) per output format several ways. There is the canonical
`ffmpeg` encode a warden would compare against: Vorbis at the `-q:a` level Mist
chose, lossless at the frame size Mist's encoder uses. Then come Mist's own
encoder with nothing embedded, and Mist with a hidden message. An `ffmpeg`
encode at its own defaults is reported as a second threat model. It first checks
that Mist's output matches the canonical copy on length, trailing digital zeros,
sample format, nominal bitrate and metadata. Then it reports how well each
detector tells the stego copy from the clean ones: the classical detectors
(chi-square, SPA, RS, HCF-COM), two cross-validated classifiers (general and
second-difference Markov features), a frozen rich-feature model, a selection
test for LSB bias at the positions the public key implies, and a warden who
knows the recipient's public key. It also reports how much embedding costs in
SDR. The confirmatory family, the detectors a claim rests on, is fixed:
HCF-COM, classifier, Markov, key-aware, rich and selection. Point `CORPUS_MANIFEST` at a JSON file of public
ids, categories and lineage groups (see `testdata/harness/corpus.example.json`)
so reports never contain local filenames. Without a manifest, carriers are
renamed `carrier-0001` and grouped as `external`. After `make cnn-warden`, the
report also includes a small CNN
([tools/cnn_warden](tools/cnn_warden/README.md)). `ffmpeg` is taken from
`FFMPEG` / `MIST_FFMPEG` (default: `ffmpeg` on `PATH`). `FORMATS=ogg,flac` or
`FORMATS=all` picks the targets (default: Ogg Vorbis and the verified lossless
set), `JOBS=` sets how many carriers run at once, `MAX_SECONDS=` cuts each
carrier to its first seconds (every carrier is held decoded several times, so
hour-long tracks need it), `HARNESS_OUT=` chooses the output directory,
`BASELINE=` points at an earlier `report.json` to show what changed, and
`MERGE=` joins the `report.json` files of separate runs (one per format, run
side by side) into one report. It writes `report.md`, `report.json`,
`manifest.json` and `scores.json`. It is build-tagged, so `make test` and CI
never run it.

`make calibrate` is a harness run that also writes `calibration.json` (or
`CALIBRATION=`), the reference `mist analyze` reads a single file against. Per
output format it holds every detector's per-file scores on the stego and clean
copies, and the trained wardens refit on every chunk. A trained warden's scores
are out-of-fold scores under the same training rule, so they describe files the
model never saw. Carrier names are not written. The file is embedded at build
time, so rebuild the CLI after recalibrating. It names the harness commit and
corpus it came from, and `analyze` shows that in every report. A run that only
merges reports (`MERGE=`) writes no calibration.

`make test` is deliberately loud: every test and subtest is named, `t.Log`
output is shown, coverage is reported per package, `GOTRACEBACK=all` dumps
every goroutine on a panic, and `MIST_AV_LOG` lets libav report what the codec
layer is doing. Set `MIST_AV_LOG` on the `mist` binary too when a carrier
misbehaves — it defaults to silent so codec chatter never lands in the CLI's
output.

`make keys` writes the raw key bytes as hex, which is the format the CLI reads.
OpenSSL stores X25519 keys as PKCS#8/SPKI DER whose final 32 bytes are the key
itself, so the pair it produces is interchangeable with one `mist embed`
generates for itself.

[CLAUDE.md](CLAUDE.md) is the design reference: package layout, protocol
constants, the invariants the stego layer must preserve, and the conventions
used throughout. Read it before changing anything under `internal/`.

CI runs golangci-lint v2.14.0 and race tests with a coverage badge, matching
[gocue](https://github.com/iSerganov/gocue).

## Ethics

This project exists for legitimate confidential communication, digital
watermarking, and steganography/steganalysis research. It is not designed for,
and should not be used for, concealing illegal content or evading its detection.

## Contributing

Issues, design notes, and pull requests are very welcome — this project is meant
to be learned from and built with. If you are adding to `internal/`, please read
the invariants in [CLAUDE.md](CLAUDE.md) first; several of them are load-bearing
in non-obvious ways, and the tests exist to catch exactly those cases.
