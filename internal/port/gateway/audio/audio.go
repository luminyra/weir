// Package audio measures how long a recording plays by reading its
// container, without decoding it: WAV, MP3, AAC in ADTS, MP4 and M4A
// (fragmented ones too), FLAC, Ogg (Opus and Vorbis) and WebM or
// Matroska. It reads its input once, in order, so it can measure an
// upload from a file or a response as it streams by.
package audio

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"time"
)

// Format is a container Duration recognizes.
type Format string

// The formats.
const (
	WAV  Format = "wav"
	MP3  Format = "mp3"
	ADTS Format = "aac"
	MP4  Format = "mp4"
	FLAC Format = "flac"
	Ogg  Format = "ogg"
	WebM Format = "webm"
)

// ErrUnknown reports a recording whose format is not recognized or whose
// length its container does not say.
var ErrUnknown = errors.New("audio: unknown duration")

// maxDuration bounds what a container may claim, a day, so that a corrupt
// header cannot make a request look endless.
const maxDuration = 24 * time.Hour

// Duration reads a recording to its end and returns its format and how
// long it plays, or [ErrUnknown]. It reads all of r unless r fails, so
// that a writer feeding r through a pipe never blocks.
func Duration(r io.Reader) (Format, time.Duration, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	defer func() { _, _ = io.Copy(io.Discard, br) }()
	head, _ := br.Peek(12)
	f := sniff(head)
	var d time.Duration
	var err error
	switch f {
	case WAV:
		d, err = wavDuration(br)
	case MP3:
		d, err = mpegDuration(br)
	case ADTS:
		d, err = adtsDuration(br)
	case MP4:
		d, err = mp4Duration(br)
	case FLAC:
		d, err = flacDuration(br)
	case Ogg:
		d, err = oggDuration(br)
	case WebM:
		d, err = webmDuration(br)
	default:
		return "", 0, ErrUnknown
	}
	if err == nil && (d <= 0 || d > maxDuration) {
		err = ErrUnknown
	}
	if err != nil {
		return f, 0, err
	}
	return f, d, nil
}

// sniff names the format of a recording from its first bytes.
func sniff(b []byte) Format {
	switch {
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		return WAV
	case len(b) >= 8 && string(b[4:8]) == "ftyp":
		return MP4
	case len(b) >= 4 && string(b[:4]) == "fLaC":
		return FLAC
	case len(b) >= 4 && string(b[:4]) == "OggS":
		return Ogg
	case len(b) >= 4 && bytes.Equal(b[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}):
		return WebM
	case len(b) >= 3 && string(b[:3]) == "ID3":
		return MP3
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xF6 == 0xF0:
		return ADTS
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0 && b[1]&0x06 != 0:
		return MP3
	}
	return ""
}

// seconds converts a count of ticks at a rate to a duration, or false
// when the rate is zero or the result is out of range.
func seconds(ticks, rate uint64) (time.Duration, bool) {
	if rate == 0 {
		return 0, false
	}
	s := float64(ticks) / float64(rate)
	if s > maxDuration.Seconds() || math.IsNaN(s) {
		return 0, false
	}
	return time.Duration(s * float64(time.Second)), true
}

func skip(r *bufio.Reader, n int64) error {
	if n < 0 {
		return ErrUnknown
	}
	m, err := io.CopyN(io.Discard, r, n)
	if m < n && err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func wavDuration(r *bufio.Reader) (time.Duration, error) {
	if err := skip(r, 12); err != nil {
		return 0, err
	}
	var byteRate uint32
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return 0, ErrUnknown
		}
		size := binary.LittleEndian.Uint32(hdr[4:])
		switch string(hdr[:4]) {
		case "fmt ":
			if size < 16 {
				return 0, ErrUnknown
			}
			var f [16]byte
			if _, err := io.ReadFull(r, f[:]); err != nil {
				return 0, ErrUnknown
			}
			byteRate = binary.LittleEndian.Uint32(f[8:])
			if err := skip(r, int64(size-16)+int64(size&1)); err != nil {
				return 0, ErrUnknown
			}
		case "data":
			if byteRate == 0 {
				return 0, ErrUnknown
			}
			// A stream that did not know its length says 0 or the most
			// it can: count what is there.
			n, _ := io.Copy(io.Discard, r)
			if size != 0 && size != math.MaxUint32 && int64(size) <= n {
				n = int64(size)
			}
			d, ok := seconds(uint64(n), uint64(byteRate))
			if !ok {
				return 0, ErrUnknown
			}
			return d, nil
		default:
			if err := skip(r, int64(size)+int64(size&1)); err != nil {
				return 0, ErrUnknown
			}
		}
	}
}

// PCM returns how long n bytes of raw 16-bit samples at a rate and a
// number of channels play.
func PCM(n int64, rate, channels int) time.Duration {
	if rate <= 0 || channels <= 0 || n <= 0 {
		return 0
	}
	d, _ := seconds(uint64(n), uint64(rate*channels*2))
	return d
}
