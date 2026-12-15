package audio

import (
	"bufio"
	"encoding/binary"
	"io"
	"math"
	"math/bits"
	"time"
)

// Matroska element IDs that webmDuration reads.
const (
	idSegment       = 0x18538067
	idInfo          = 0x1549A966
	idTimecodeScale = 0x2AD7B1
	idDuration      = 0x4489
	idCluster       = 0x1F43B675
	idTimecode      = 0xE7
	idSimpleBlock   = 0xA3
	idBlockGroup    = 0xA0
	idBlock         = 0xA1
)

// unknownSize is the size of an element whose writer did not know it,
// as a live recorder writes its segment and clusters.
const unknownSize = -1

// readVint reads an EBML variable-length integer: with mask an element
// size, whose marker bit is cleared, else an ID, which keeps it.
func readVint(r *bufio.Reader, size bool) (int64, error) {
	b, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	n := 1
	for m := byte(0x80); n <= 8 && b&m == 0; m >>= 1 {
		n++
	}
	if n > 8 {
		return 0, ErrUnknown
	}
	v := uint64(b)
	if size {
		v &= uint64(0xFF >> n)
	}
	all := v == uint64(0xFF>>n)
	for range n - 1 {
		c, err := r.ReadByte()
		if err != nil {
			return 0, ErrUnknown
		}
		v = v<<8 | uint64(c)
		all = all && c == 0xFF
	}
	if size && all {
		return unknownSize, nil
	}
	if v > math.MaxInt64 {
		return 0, ErrUnknown
	}
	return int64(v), nil
}

// webmDuration reads a WebM or Matroska file's Duration, or when the
// recorder left it out, the timecode of its last block. It walks the
// elements in order, entering the segment, its info, clusters and block
// groups rather than skipping them, which also handles the elements of
// unknown size live recorders write.
func webmDuration(r *bufio.Reader) (time.Duration, error) {
	scale := uint64(1_000_000) // nanoseconds per tick
	var duration float64
	var cluster, last uint64
	blocks := 0
loop:
	for {
		id, err := readVint(r, false)
		if err != nil {
			break
		}
		size, err := readVint(r, true)
		if err != nil {
			break
		}
		switch id {
		case idSegment, idInfo, idCluster, idBlockGroup:
			continue
		case idTimecodeScale, idTimecode:
			v, err := readUint(r, size)
			if err != nil {
				return 0, ErrUnknown
			}
			if id == idTimecode {
				cluster = v
			} else if v > 0 {
				scale = v
			}
			continue
		case idDuration:
			if size != 4 && size != 8 {
				return 0, ErrUnknown
			}
			b := make([]byte, size)
			if _, err := io.ReadFull(r, b); err != nil {
				return 0, ErrUnknown
			}
			if size == 4 {
				duration = float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
			} else {
				duration = math.Float64frombits(binary.BigEndian.Uint64(b))
			}
			continue
		case idSimpleBlock, idBlock:
			if size < 4 {
				return 0, ErrUnknown
			}
			// The track number, a vint, then a signed 16-bit timecode
			// relative to the cluster's.
			c, err := r.Peek(1)
			if err != nil || c[0] == 0 {
				return 0, ErrUnknown
			}
			n := bits.LeadingZeros8(c[0]) + 1
			if err := skip(r, int64(n)); err != nil {
				return 0, ErrUnknown
			}
			var tc [2]byte
			if _, err := io.ReadFull(r, tc[:]); err != nil {
				return 0, ErrUnknown
			}
			n += 2
			rel := int64(int16(binary.BigEndian.Uint16(tc[:])))
			if at := int64(cluster) + rel; at > 0 && uint64(at) > last {
				last = uint64(at)
			}
			blocks++
			if err := skip(r, size-int64(n)); err != nil {
				break loop
			}
			continue
		}
		if size == unknownSize {
			return 0, ErrUnknown
		}
		if err := skip(r, size); err != nil {
			break
		}
	}
	if duration > 0 {
		d := time.Duration(duration * float64(scale))
		if d > 0 && d <= maxDuration {
			return d, nil
		}
	}
	if blocks == 0 || last == 0 {
		return 0, ErrUnknown
	}
	if last > uint64(maxDuration)/scale {
		return 0, ErrUnknown
	}
	return time.Duration(last * scale), nil
}

// readUint reads an unsigned integer element of up to eight bytes.
func readUint(r *bufio.Reader, size int64) (uint64, error) {
	if size < 0 || size > 8 {
		return 0, ErrUnknown
	}
	var v uint64
	for range size {
		c, err := r.ReadByte()
		if err != nil {
			return 0, ErrUnknown
		}
		v = v<<8 | uint64(c)
	}
	return v, nil
}
