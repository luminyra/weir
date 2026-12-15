package audio

import (
	"bufio"
	"io"
	"time"
)

// MPEG audio bitrates in kbit/s by version group and layer, and sample
// rates by version.
var (
	bitrates = [2][3][16]int{
		{ // MPEG-1: layers I, II, III
			{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0},
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},
			{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},
		},
		{ // MPEG-2 and 2.5
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
		},
	}
	sampleRates = map[byte][3]int{
		3: {44100, 48000, 32000}, // MPEG-1
		2: {22050, 24000, 16000}, // MPEG-2
		0: {11025, 12000, 8000},  // MPEG-2.5
	}
)

// maxResync is how far mpegDuration looks for the next frame after one
// that does not parse, such as past a trailing tag.
const maxResync = 64 << 10

// mpegFrame parses a 4-byte MPEG audio frame header: its length in bytes
// and its samples at its sample rate.
func mpegFrame(h []byte) (length, samples, rate int, ok bool) {
	if h[0] != 0xFF || h[1]&0xE0 != 0xE0 {
		return 0, 0, 0, false
	}
	version := (h[1] >> 3) & 3
	layer := (h[1] >> 1) & 3 // 3 is layer I, 1 is layer III
	bi, si, pad := h[2]>>4, (h[2]>>2)&3, int(h[2]>>1)&1
	rates, okVersion := sampleRates[version]
	if !okVersion || layer == 0 || bi == 0 || bi == 15 || si == 3 {
		return 0, 0, 0, false
	}
	group := 0
	if version != 3 {
		group = 1
	}
	li := 3 - int(layer) // 0 for layer I
	kbps := bitrates[group][li][bi]
	rate = rates[si]
	switch {
	case li == 0:
		samples = 384
		length = (12*kbps*1000/rate + pad) * 4
	case li == 2 && group == 1:
		samples = 576
		length = 72*kbps*1000/rate + pad
	default:
		samples = 1152
		length = 144*kbps*1000/rate + pad
	}
	return length, samples, rate, length > 4
}

// mpegDuration sums the frames of an MP3 file after its ID3v2 tag.
func mpegDuration(r *bufio.Reader) (time.Duration, error) {
	if h, err := r.Peek(10); err == nil && string(h[:3]) == "ID3" {
		size := int64(h[6]&0x7F)<<21 | int64(h[7]&0x7F)<<14 | int64(h[8]&0x7F)<<7 | int64(h[9]&0x7F)
		if h[5]&0x10 != 0 {
			size += 10 // footer
		}
		if err := skip(r, 10+size); err != nil {
			return 0, ErrUnknown
		}
	}
	var total time.Duration
	frames, lost := 0, 0
	for {
		h, err := r.Peek(4)
		if len(h) < 4 {
			break
		}
		length, samples, rate, ok := mpegFrame(h)
		if !ok {
			if _, err := r.Discard(1); err != nil {
				break
			}
			if lost++; lost > maxResync {
				break
			}
			continue
		}
		lost = 0
		if err := skip(r, int64(length)); err != nil && frames == 0 {
			return 0, ErrUnknown
		}
		frames++
		total += time.Duration(samples) * time.Second / time.Duration(rate)
		if err != nil {
			break
		}
	}
	if frames == 0 {
		return 0, ErrUnknown
	}
	return total, nil
}

// ADTS sample rates by index.
var adtsRates = [16]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// adtsDuration sums the frames of an AAC stream in ADTS, 1,024 samples
// per raw data block.
func adtsDuration(r *bufio.Reader) (time.Duration, error) {
	var total time.Duration
	frames := 0
	for {
		h, _ := r.Peek(7)
		if len(h) < 7 || h[0] != 0xFF || h[1]&0xF6 != 0xF0 {
			break
		}
		rate := adtsRates[(h[2]>>2)&0xF]
		length := int(h[3]&3)<<11 | int(h[4])<<3 | int(h[5]>>5)
		blocks := int(h[6]&3) + 1
		if rate == 0 || length < 7 {
			break
		}
		if _, err := r.Discard(length); err != nil {
			if err == io.EOF && frames > 0 {
				break
			}
			return 0, ErrUnknown
		}
		frames++
		total += time.Duration(blocks*1024) * time.Second / time.Duration(rate)
	}
	if frames == 0 {
		return 0, ErrUnknown
	}
	return total, nil
}
