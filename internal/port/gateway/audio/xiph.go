package audio

import (
	"bufio"
	"encoding/binary"
	"io"
	"time"
)

// flacDuration reads the total samples and sample rate of a FLAC file's
// STREAMINFO block.
func flacDuration(r *bufio.Reader) (time.Duration, error) {
	if err := skip(r, 4); err != nil {
		return 0, ErrUnknown
	}
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || h[0]&0x7F != 0 {
		return 0, ErrUnknown
	}
	var info [18]byte
	if _, err := io.ReadFull(r, info[:]); err != nil {
		return 0, ErrUnknown
	}
	return streamInfo(info[10:])
}

// streamInfo reads the sample rate and total samples from the eight
// bytes at offset 10 of a FLAC STREAMINFO block.
func streamInfo(b []byte) (time.Duration, error) {
	v := binary.BigEndian.Uint64(b)
	rate, total := v>>44, v&(1<<36-1)
	d, ok := seconds(total, rate)
	if !ok || total == 0 {
		return 0, ErrUnknown
	}
	return d, nil
}

// oggDuration reads the pages of an Ogg stream: the codec and sample
// rate from the first packet of the first logical stream, and its
// duration from the granule position of its last page.
func oggDuration(r *bufio.Reader) (time.Duration, error) {
	var serial uint32
	var rate, preSkip, granule uint64
	first := true
	for {
		var h [27]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			break
		}
		if string(h[:4]) != "OggS" {
			if first {
				return 0, ErrUnknown
			}
			break
		}
		segs := make([]byte, h[26])
		if _, err := io.ReadFull(r, segs); err != nil {
			break
		}
		n := 0
		for _, s := range segs {
			n += int(s)
		}
		pageSerial := binary.LittleEndian.Uint32(h[14:])
		pos := binary.LittleEndian.Uint64(h[6:])
		if first {
			first = false
			serial = pageSerial
			body := make([]byte, n)
			if _, err := io.ReadFull(r, body); err != nil {
				return 0, ErrUnknown
			}
			switch {
			case len(body) >= 12 && string(body[:8]) == "OpusHead":
				rate, preSkip = 48000, uint64(binary.LittleEndian.Uint16(body[10:]))
			case len(body) >= 16 && string(body[:7]) == "\x01vorbis":
				rate = uint64(binary.LittleEndian.Uint32(body[12:]))
			case len(body) >= 17+18 && string(body[:5]) == "\x7fFLAC" && string(body[9:13]) == "fLaC":
				// The mapping header, "fLaC", a metadata block header,
				// then STREAMINFO; granules count samples.
				rate = binary.BigEndian.Uint64(body[17+10:]) >> 44
			default:
				return 0, ErrUnknown
			}
			continue
		}
		if pageSerial == serial && pos != 1<<64-1 {
			granule = pos
		}
		if err := skip(r, int64(n)); err != nil {
			break
		}
	}
	if granule <= preSkip {
		return 0, ErrUnknown
	}
	d, ok := seconds(granule-preSkip, rate)
	if !ok {
		return 0, ErrUnknown
	}
	return d, nil
}
