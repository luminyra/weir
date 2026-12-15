package audio

import (
	"bufio"
	"encoding/binary"
	"io"
	"time"
)

// mp4State is what mp4Duration gathers from the boxes of a file.
type mp4State struct {
	// movie is the movie header's duration at its timescale.
	movie, movieScale uint64
	// fragment is the movie extends header's fragment duration.
	fragment uint64
	// scales are the media timescales by track ID, and defaults the
	// default sample durations of track extends boxes.
	scales, defaults map[uint32]uint64
	// sums are the sample durations of the fragments by track ID.
	sums  map[uint32]uint64
	track uint32 // the track whose boxes are being read
	// fragTrack and fragDefault are the track and default sample
	// duration of the track fragment being read.
	fragTrack   uint32
	fragDefault uint64
}

// containers are the boxes mp4Duration reads inside.
var containers = map[string]bool{"moov": true, "trak": true, "mdia": true, "mvex": true, "moof": true, "traf": true}

// mp4Duration reads an MP4 or M4A file's movie header, or for a
// fragmented file the durations of its fragments' samples.
func mp4Duration(r *bufio.Reader) (time.Duration, error) {
	s := &mp4State{scales: map[uint32]uint64{}, defaults: map[uint32]uint64{}, sums: map[uint32]uint64{}}
	// A file cut short still has the headers read before the cut.
	_ = s.boxes(r, -1, 0)
	if s.movie > 0 {
		if d, ok := seconds(s.movie, s.movieScale); ok {
			return d, nil
		}
	}
	if s.fragment > 0 {
		if d, ok := seconds(s.fragment, s.movieScale); ok {
			return d, nil
		}
	}
	var best time.Duration
	for id, sum := range s.sums {
		if d, ok := seconds(sum, s.scales[id]); ok && d > best {
			best = d
		}
	}
	if best == 0 {
		return 0, ErrUnknown
	}
	return best, nil
}

// boxes reads boxes until limit bytes are read, or to the end of r with
// a negative limit.
func (s *mp4State) boxes(r *bufio.Reader, limit int64, depth int) error {
	if depth > 8 {
		return ErrUnknown
	}
	for limit != 0 {
		var h [8]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			if err == io.EOF && limit < 0 {
				return io.EOF
			}
			return ErrUnknown
		}
		size, typ, head := int64(binary.BigEndian.Uint32(h[:4])), string(h[4:]), int64(8)
		switch size {
		case 1:
			var big [8]byte
			if _, err := io.ReadFull(r, big[:]); err != nil {
				return ErrUnknown
			}
			size, head = int64(binary.BigEndian.Uint64(big[:])), 16
		case 0:
			if limit >= 0 {
				size = limit
			} else {
				size = 1 << 62 // to the end
			}
		}
		body := size - head
		if body < 0 || limit >= 0 && size > limit {
			return ErrUnknown
		}
		if limit > 0 {
			limit -= size
		}
		if containers[typ] {
			if typ == "traf" {
				s.fragTrack, s.fragDefault = 0, 0
			}
			if err := s.boxes(r, body, depth+1); err != nil {
				return err
			}
			continue
		}
		if err := s.leaf(r, typ, body); err != nil {
			if err == io.ErrUnexpectedEOF && size >= 1<<62 {
				return io.EOF
			}
			return err
		}
	}
	return nil
}

// leaf reads the boxes whose fields mp4Duration needs and skips others.
func (s *mp4State) leaf(r *bufio.Reader, typ string, n int64) error {
	read := func(want int64) ([]byte, error) {
		if n < want || want > 64 {
			return nil, ErrUnknown
		}
		b := make([]byte, want)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, ErrUnknown
		}
		n -= want
		return b, nil
	}
	be32 := binary.BigEndian.Uint32
	be64 := binary.BigEndian.Uint64
	switch typ {
	case "mvhd", "mdhd":
		b, err := read(4)
		if err != nil {
			return err
		}
		var scale, dur uint64
		if b[0] == 1 {
			if b, err = read(28); err != nil {
				return err
			}
			scale, dur = uint64(be32(b[16:])), be64(b[20:])
		} else {
			if b, err = read(16); err != nil {
				return err
			}
			scale, dur = uint64(be32(b[8:])), uint64(be32(b[12:]))
		}
		if dur == 0xFFFFFFFF || dur == 1<<64-1 {
			dur = 0 // unknown
		}
		if typ == "mvhd" {
			s.movie, s.movieScale = dur, scale
		} else {
			s.scales[s.track] = scale
		}
	case "tkhd":
		b, err := read(4)
		if err != nil {
			return err
		}
		off := 8
		if b[0] == 1 {
			off = 16
		}
		if b, err = read(int64(off + 4)); err != nil {
			return err
		}
		s.track = be32(b[off:])
	case "mehd":
		b, err := read(4)
		if err != nil {
			return err
		}
		if b[0] == 1 {
			if b, err = read(8); err != nil {
				return err
			}
			s.fragment = be64(b)
		} else {
			if b, err = read(4); err != nil {
				return err
			}
			s.fragment = uint64(be32(b))
		}
	case "trex":
		b, err := read(20)
		if err != nil {
			return err
		}
		s.defaults[be32(b[4:])] = uint64(be32(b[12:]))
	case "tfhd":
		b, err := read(8)
		if err != nil {
			return err
		}
		flags := be32(b) & 0xFFFFFF
		s.fragTrack, s.fragDefault = be32(b[4:]), s.defaults[be32(b[4:])]
		skipBytes := int64(0)
		if flags&0x1 != 0 {
			skipBytes += 8 // base data offset
		}
		if flags&0x2 != 0 {
			skipBytes += 4 // sample description index
		}
		if flags&0x8 != 0 {
			if skipBytes > 0 {
				if _, err := read(skipBytes); err != nil {
					return err
				}
			}
			if b, err = read(4); err != nil {
				return err
			}
			s.fragDefault = uint64(be32(b))
		}
	case "trun":
		b, err := read(8)
		if err != nil {
			return err
		}
		flags, count := be32(b)&0xFFFFFF, uint64(be32(b[4:]))
		if flags&0x1 != 0 {
			if _, err := read(4); err != nil {
				return err
			}
		}
		if flags&0x4 != 0 {
			if _, err := read(4); err != nil {
				return err
			}
		}
		if flags&0x100 == 0 {
			s.sums[s.fragTrack] += count * s.fragDefault
			break
		}
		per := int64(0)
		for _, f := range []uint32{0x100, 0x200, 0x400, 0x800} {
			if flags&f != 0 {
				per += 4
			}
		}
		if count*uint64(per) > uint64(n) {
			return ErrUnknown
		}
		for range count {
			e, err := read(per)
			if err != nil {
				return err
			}
			s.sums[s.fragTrack] += uint64(be32(e))
		}
	}
	return skip(r, n)
}
