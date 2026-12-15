package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"
	"testing/iotest"
	"time"
)

// wavFile is a 16-bit mono WAV of n samples at rate, its data size as
// given, or the real one when size is negative.
func wavFile(rate, n int, size int64, extra ...[]byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+2*n))
	b.WriteString("WAVE")
	b.WriteString("LIST")
	_ = binary.Write(&b, binary.LittleEndian, uint32(3))
	b.WriteString("abc\x00") // odd size, padded
	b.WriteString("fmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(18))
	_ = binary.Write(&b, binary.LittleEndian, []uint16{1, 1})
	_ = binary.Write(&b, binary.LittleEndian, []uint32{uint32(rate), uint32(rate * 2)})
	_ = binary.Write(&b, binary.LittleEndian, []uint16{2, 16, 0})
	b.WriteString("data")
	if size < 0 {
		size = int64(2 * n)
	}
	_ = binary.Write(&b, binary.LittleEndian, uint32(size))
	b.Write(make([]byte, 2*n))
	for _, e := range extra {
		b.Write(e)
	}
	return b.Bytes()
}

// mp3File is an ID3 tag, then frames MPEG-1 layer III frames at 128
// kbit/s and 44.1 kHz, then garbage and an ID3v1 tag.
func mp3File(frames int) []byte {
	var b bytes.Buffer
	b.WriteString("ID3\x04\x00\x00\x00\x00\x00\x0A")
	b.Write(make([]byte, 10))
	frame := make([]byte, 417) // 144*128000/44100
	copy(frame, []byte{0xFF, 0xFB, 0x90, 0x00})
	for range frames {
		b.Write(frame)
	}
	b.WriteString("junk")
	b.WriteString("TAG")
	b.Write(make([]byte, 125))
	return b.Bytes()
}

// box is an MP4 box.
func box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(out, typ...), body...)
}

func u32(vs ...uint32) []byte {
	var out []byte
	for _, v := range vs {
		out = binary.BigEndian.AppendUint32(out, v)
	}
	return out
}

// fragmented is a fragmented MP4 whose movie header has no duration: one
// track at 48 kHz, a default sample duration of 1,024, and two fragments
// of 50 samples, the second with explicit durations.
func fragmented() []byte {
	mvhd := box("mvhd", u32(0, 0, 0, 1000, 0))
	tkhd := box("tkhd", u32(0, 0, 0, 7))
	mdhd := box("mdhd", u32(0, 0, 0, 48000, 0))
	moov := box("moov", mvhd, box("trak", tkhd, box("mdia", mdhd)), box("mvex", box("trex", u32(0, 7, 1, 1024, 0, 0))))
	frag1 := box("moof", box("traf", box("tfhd", u32(0x000002, 7, 1)), box("trun", u32(0x000001, 50, 0))))
	per := u32(0x000300, 50)
	for range 50 {
		per = append(per, u32(1024, 10)...)
	}
	frag2 := box("moof", box("traf", box("tfhd", u32(0x000008, 7, 1024)), box("trun", per)))
	return bytes.Join([][]byte{box("ftyp", []byte("iso5\x00\x00\x00\x00")), moov, frag1, box("mdat", make([]byte, 30)), frag2, u32(0, 0x6d646174)}, nil)
}

// oggPage is an Ogg page of one packet.
func oggPage(serial uint32, granule uint64, packet []byte) []byte {
	var b bytes.Buffer
	b.WriteString("OggS\x00\x00")
	_ = binary.Write(&b, binary.LittleEndian, granule)
	_ = binary.Write(&b, binary.LittleEndian, []uint32{serial, 0, 0})
	var segs []byte
	n := len(packet)
	for n >= 255 {
		segs = append(segs, 255)
		n -= 255
	}
	segs = append(segs, byte(n))
	b.WriteByte(byte(len(segs)))
	b.Write(segs)
	b.Write(packet)
	return b.Bytes()
}

func opusFile() []byte {
	head := append([]byte("OpusHead\x01\x01"), 0x38, 0x01) // pre-skip 312
	head = append(head, make([]byte, 7)...)
	return bytes.Join([][]byte{
		oggPage(1, 0, head),
		oggPage(1, 0, []byte("OpusTags")),
		oggPage(2, 999_999, []byte("other stream")),
		oggPage(1, 48000+312, make([]byte, 300)),
		oggPage(1, 96000+312, make([]byte, 30)),
	}, nil)
}

func vorbisFile() []byte {
	head := append([]byte("\x01vorbis\x00\x00\x00\x00\x01"), u32le(22050)...)
	head = append(head, make([]byte, 14)...)
	return bytes.Join([][]byte{oggPage(1, 0, head), oggPage(1, 22050*3, []byte{1})}, nil)
}

func oggFLACFile() []byte {
	info := make([]byte, 34)
	binary.BigEndian.PutUint64(info[10:], uint64(16000)<<44|uint64(1)<<41|uint64(15)<<36)
	head := append([]byte("\x7fFLAC\x01\x00\x00\x01fLaC\x00\x00\x00\x22"), info...)
	return bytes.Join([][]byte{oggPage(1, 0, head), oggPage(1, 8000, []byte{1})}, nil)
}

func u32le(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

// ebml is a Matroska element, with an eight-byte size or the unknown size.
func ebml(id []byte, body []byte, unknown bool) []byte {
	out := append([]byte{}, id...)
	if unknown {
		out = append(out, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	} else {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(body)))
		out = append(append(out, 0x01), size[1:]...)
	}
	return append(out, body...)
}

func block(track byte, rel int16) []byte {
	return append([]byte{0x80 | track, byte(uint16(rel) >> 8), byte(rel), 0x80}, 1, 2, 3)
}

// webmFile is a live recording: unknown-size segment and clusters, no
// Duration, blocks up to 2.5 s.
func webmFile(duration []byte) []byte {
	header := ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte{0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}, false)
	infoBody := ebml([]byte{0x2A, 0xD7, 0xB1}, []byte{0x0F, 0x42, 0x40}, false) // 1 ms
	if duration != nil {
		infoBody = append(infoBody, ebml([]byte{0x44, 0x89}, duration, false)...)
	}
	info := ebml([]byte{0x15, 0x49, 0xA9, 0x66}, infoBody, false)
	tracks := ebml([]byte{0x16, 0x54, 0xAE, 0x6B}, make([]byte, 10), false)
	c1 := ebml([]byte{0x1F, 0x43, 0xB6, 0x75}, nil, true)
	c1 = append(c1, ebml([]byte{0xE7}, []byte{0x00}, false)...)
	c1 = append(c1, ebml([]byte{0xA3}, block(1, 0), false)...)
	c1 = append(c1, ebml([]byte{0xA3}, block(1, 980), false)...)
	c2 := ebml([]byte{0x1F, 0x43, 0xB6, 0x75}, nil, true)
	c2 = append(c2, ebml([]byte{0xE7}, []byte{0x07, 0xD0}, false)...) // 2000
	c2 = append(c2, ebml([]byte{0xA0}, ebml([]byte{0xA1}, block(1, 500), false), false)...)
	c2 = append(c2, ebml([]byte{0xA3}, block(1, -20), false)...)
	seg := ebml([]byte{0x18, 0x53, 0x80, 0x67}, nil, true)
	return bytes.Join([][]byte{header, seg, info, tracks, c1, c2}, nil)
}

func TestDuration(t *testing.T) {
	read := func(name string) []byte {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	f64 := binary.BigEndian.AppendUint64(nil, math.Float64bits(3000))
	f32 := binary.BigEndian.AppendUint32(nil, math.Float32bits(1500))
	for _, c := range []struct {
		name   string
		data   []byte
		format Format
		want   time.Duration
		slack  time.Duration
	}{
		{"wav", wavFile(16000, 24000, -1, []byte("trailing")), WAV, 1500 * time.Millisecond, 0},
		{"wav stream", wavFile(8000, 8000, math.MaxUint32), WAV, time.Second, 0},
		{"mp3", mp3File(100), MP3, 100 * 1152 * time.Second / 44100, time.Millisecond},
		{"mp3 bare", mp3File(10)[20:], MP3, 10 * 1152 * time.Second / 44100, time.Millisecond},
		{"aac adts", read("tone.aac"), ADTS, 2500 * time.Millisecond, 200 * time.Millisecond},
		{"m4a", read("tone.m4a"), MP4, 2500 * time.Millisecond, 200 * time.Millisecond},
		{"fragmented mp4", fragmented(), MP4, 100 * 1024 * time.Second / 48000, time.Millisecond},
		{"flac", read("tone.flac"), FLAC, 2500 * time.Millisecond, 0},
		{"opus", opusFile(), Ogg, 2 * time.Second, 0},
		{"vorbis", vorbisFile(), Ogg, 3 * time.Second, 0},
		{"ogg flac", oggFLACFile(), Ogg, 500 * time.Millisecond, 0},
		{"webm live", webmFile(nil), WebM, 2500 * time.Millisecond, 0},
		{"webm duration", webmFile(f64), WebM, 3 * time.Second, 0},
		{"webm float32 duration", webmFile(f32), WebM, 1500 * time.Millisecond, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, d, err := Duration(iotest.HalfReader(bytes.NewReader(c.data)))
			if err != nil || f != c.format || d < c.want-c.slack || d > c.want+c.slack {
				t.Fatalf("Duration = %s %v %v, want %s %v", f, d, err, c.format, c.want)
			}
		})
	}
}

// deep nests a movie header in n movie boxes.
func deep(n int) []byte {
	b := box("mvhd", u32(0, 0, 0, 1, 5))
	for range n {
		b = box("moov", b)
	}
	return append(box("ftyp", nil), b...)
}

func TestDurationUnknown(t *testing.T) {
	big := make([]byte, 34)
	binary.BigEndian.PutUint64(big[10:], uint64(1)<<44|uint64(1<<36-1)) // 1 Hz, years long
	for name, data := range map[string][]byte{
		"empty":           nil,
		"text":            []byte("not audio at all"),
		"wav no fmt":      []byte("RIFF\x00\x00\x00\x00WAVEdata\x04\x00\x00\x00\x00\x00\x00\x00"),
		"wav cut":         []byte("RIFF\x00\x00\x00\x00WAVEfmt "),
		"wav short fmt":   []byte("RIFF\x00\x00\x00\x00WAVEfmt \x04\x00\x00\x00abcd"),
		"wav empty":       wavFile(8000, 0, -1),
		"mp3 tag only":    []byte("ID3\x04\x00\x00\x00\x00\x00\x00"),
		"mp3 cut tag":     []byte("ID3\x04\x00\x00\x00\x00\x01\x00abc"),
		"mp3 bad frames":  append([]byte{0xFF, 0xFB, 0xF0, 0x00}, make([]byte, 100)...),
		"adts cut":        []byte{0xFF, 0xF1, 0x50, 0x80, 0x20, 0x1F, 0xFC},
		"adts bad rate":   []byte{0xFF, 0xF1, 0x7C, 0x80, 0x01, 0x1F, 0xFC},
		"mp4 no header":   box("ftyp", []byte("M4A ")),
		"mp4 bad box":     append(box("ftyp", []byte("M4A ")), u32(4, 0x6d6f6f76)...),
		"mp4 deep":        deep(10),
		"mp4 short mvhd":  bytes.Join([][]byte{box("ftyp", nil), box("moov", box("mvhd", u32(0)))}, nil),
		"flac no info":    []byte("fLaC\x84\x00\x00\x00"),
		"flac cut":        []byte("fLaC\x00\x00\x00\x22abc"),
		"flac too long":   append([]byte("fLaC\x00\x00\x00\x22"), big...),
		"ogg unknown":     oggPage(1, 0, []byte("Speex   ")),
		"ogg no granule":  oggPage(1, 0, append([]byte("OpusHead\x01\x01\x38\x01"), make([]byte, 7)...)),
		"ogg cut":         []byte("OggS\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x05"),
		"webm empty":      ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil, false),
		"webm bad dur":    bytes.Join([][]byte{ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil, false), ebml([]byte{0x44, 0x89}, []byte{1, 2}, false)}, nil),
		"webm unknown":    bytes.Join([][]byte{ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil, false), ebml([]byte{0x16, 0x54, 0xAE, 0x6B}, nil, true)}, nil),
		"webm big scale":  bytes.Join([][]byte{ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil, false), ebml([]byte{0x2A, 0xD7, 0xB1}, []byte{0, 0, 0, 0, 0, 0, 0, 0, 1}, false)}, nil),
		"webm short blk":  bytes.Join([][]byte{ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil, false), ebml([]byte{0xA3}, []byte{0x81}, false)}, nil),
		"webm zero track": bytes.Join([][]byte{ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil, false), ebml([]byte{0xA3}, []byte{0, 0, 0, 0}, false)}, nil),
		"webm bad vint":   []byte{0x1A, 0x45, 0xDF, 0xA3, 0x00},
	} {
		t.Run(name, func(t *testing.T) {
			if _, d, err := Duration(bytes.NewReader(data)); !errors.Is(err, ErrUnknown) {
				t.Fatalf("Duration = %v %v, want ErrUnknown", d, err)
			}
		})
	}
}

// TestDurationDrains checks that Duration reads its input to the end,
// which a pipe's writer relies on.
func TestDurationDrains(t *testing.T) {
	data := append(webmFile(binary.BigEndian.AppendUint64(nil, math.Float64bits(3000))), make([]byte, 1<<20)...)
	pr, pw := io.Pipe()
	go func() {
		_, err := pw.Write(data)
		pw.CloseWithError(err)
	}()
	if _, d, err := Duration(pr); err != nil || d != 3*time.Second {
		t.Fatalf("Duration = %v %v", d, err)
	}
	pr2, pw2 := io.Pipe()
	go func() {
		_, err := pw2.Write(append([]byte("not audio"), make([]byte, 1<<20)...))
		pw2.CloseWithError(err)
	}()
	if _, _, err := Duration(pr2); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
}

func TestPCM(t *testing.T) {
	if d := PCM(48000, 24000, 1); d != time.Second {
		t.Errorf("PCM = %v", d)
	}
	if d := PCM(10, 0, 1); d != 0 {
		t.Errorf("PCM without a rate = %v", d)
	}
}

func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

func TestDurationVariants(t *testing.T) {
	frames := func(h []byte, length, n int) []byte {
		f := make([]byte, length)
		copy(f, h)
		return bytes.Repeat(f, n)
	}
	v1 := bytes.Join([][]byte{box("ftyp", nil), box("moov",
		box("mvhd", u32(1<<24), u64(0), u64(0), u32(1000), u64(4000)),
		box("trak", box("tkhd", u32(1<<24), u64(0), u64(0), u32(3))),
	)}, nil)
	mehd := bytes.Join([][]byte{box("ftyp", nil), box("moov",
		box("mvhd", u32(0, 0, 0, 1000, 0)),
		box("mvex", box("mehd", u32(1<<24), u64(1500))),
	)}, nil)
	mehd0 := bytes.Join([][]byte{box("ftyp", nil), box("moov",
		box("mvhd", u32(0, 0, 0, 1000, 0xFFFFFFFF)),
		box("mvex", box("mehd", u32(0, 750))),
	)}, nil)
	large := append(box("ftyp", nil), u32(1, 0x6d6f6f76)...) // a 64-bit size
	inner := box("mvhd", u32(0, 0, 0, 10, 20))
	large = append(large, u64(uint64(16+len(inner)))...)
	large = append(large, inner...)
	for _, c := range []struct {
		name string
		data []byte
		want time.Duration
	}{
		{"mp4 version 1", v1, 4 * time.Second},
		{"mp4 fragment duration", mehd, 1500 * time.Millisecond},
		{"mp4 fragment duration v0", mehd0, 750 * time.Millisecond},
		{"mp4 large box", large, 2 * time.Second},
		// MPEG-1 layer I at 32 kbit/s and 32 kHz: 384 samples a frame.
		{"mp3 layer 1", frames([]byte{0xFF, 0xFF, 0x18, 0}, 48, 100), 100 * 384 * time.Second / 32000},
		// MPEG-1 layer II at 32 kbit/s and 48 kHz: 1,152 samples.
		{"mp3 layer 2", frames([]byte{0xFF, 0xFD, 0x14, 0}, 96, 50), 50 * 1152 * time.Second / 48000},
		// MPEG-2 layer III at 8 kbit/s and 16 kHz: 576 samples.
		{"mp3 mpeg 2", frames([]byte{0xFF, 0xF3, 0x18, 0}, 36, 40), 40 * 576 * time.Second / 16000},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, d, err := Duration(bytes.NewReader(c.data))
			if err != nil || d < c.want-time.Millisecond || d > c.want+time.Millisecond {
				t.Fatalf("Duration = %v %v, want %v", d, err, c.want)
			}
		})
	}
}
