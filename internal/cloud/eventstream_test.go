package cloud

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"testing"
)

// encode writes a message with string headers, as AWS does.
func encode(headers [][2]string, payload []byte) []byte {
	var h bytes.Buffer
	for _, kv := range headers {
		h.WriteByte(byte(len(kv[0])))
		h.WriteString(kv[0])
		h.WriteByte(7)
		_ = binary.Write(&h, binary.BigEndian, uint16(len(kv[1])))
		h.WriteString(kv[1])
	}
	total := 12 + h.Len() + len(payload) + 4
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(total))
	_ = binary.Write(&b, binary.BigEndian, uint32(h.Len()))
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	b.Write(h.Bytes())
	b.Write(payload)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

func chunk(event string) []byte {
	return encode([][2]string{{":event-type", "chunk"}, {":content-type", "application/json"}, {":message-type", "event"}},
		[]byte(`{"bytes":"`+base64.StdEncoding.EncodeToString([]byte(event))+`","p":"abc"}`))
}

// awsFrame is a message the AWS SDK for Go's eventstream encoder wrote: a
// string, an int32 and a bool header, with a payload.
var awsFrame = []byte{
	0x00, 0x00, 0x00, 0x4c, 0x00, 0x00, 0x00, 0x2f, 0x53, 0xf0, 0x57, 0x78,
	0x0c, 0x63, 0x6f, 0x6e, 0x74, 0x65, 0x6e, 0x74, 0x2d, 0x74, 0x79, 0x70,
	0x65, 0x07, 0x00, 0x10, 0x61, 0x70, 0x70, 0x6c, 0x69, 0x63, 0x61, 0x74,
	0x69, 0x6f, 0x6e, 0x2f, 0x6a, 0x73, 0x6f, 0x6e, 0x05, 0x63, 0x6f, 0x75,
	0x6e, 0x74, 0x04, 0x00, 0x00, 0x00, 0x07, 0x02, 0x6f, 0x6b, 0x00, 0x7b,
	0x27, 0x66, 0x6f, 0x6f, 0x27, 0x3a, 0x27, 0x62, 0x61, 0x72, 0x27, 0x7d,
	0xf1, 0xf6, 0x66, 0xd2,
}

func TestReadMessage(t *testing.T) {
	m, err := ReadMessage(bytes.NewReader(awsFrame))
	if err != nil || m.Headers["content-type"] != "application/json" || string(m.Payload) != "{'foo':'bar'}" {
		t.Fatalf("%+v %v", m, err)
	}
	// Every header type.
	var h bytes.Buffer
	for typ, size := range map[byte]int{0: 0, 1: 0, 2: 1, 3: 2, 4: 4, 5: 8, 8: 8, 9: 16} {
		h.WriteByte(1)
		h.WriteByte('a' + typ)
		h.WriteByte(typ)
		h.Write(make([]byte, size))
	}
	h.Write([]byte{1, 'z', 6, 0, 2, 'h', 'i'})
	frame := rawFrame(h.Bytes(), []byte("p"))
	if m, err := ReadMessage(bytes.NewReader(frame)); err != nil || len(m.Headers) != 0 || string(m.Payload) != "p" {
		t.Errorf("typed headers: %+v %v", m, err)
	}

	if _, err := ReadMessage(bytes.NewReader(nil)); err != io.EOF {
		t.Errorf("empty: %v", err)
	}
	broken := map[string][]byte{
		"short prelude":   awsFrame[:5],
		"prelude crc":     flip(awsFrame, 9),
		"message crc":     flip(awsFrame, len(awsFrame)-1),
		"truncated":       awsFrame[:30],
		"bad header type": rawFrame([]byte{1, 'a', 42}, nil),
		"header name":     rawFrame([]byte{9, 'a'}, nil),
		"string header":   rawFrame([]byte{1, 'a', 7, 0, 9, 'x'}, nil),
		"string length":   rawFrame([]byte{1, 'a', 7, 0}, nil),
		"fixed header":    rawFrame([]byte{1, 'a', 5, 0}, nil),
		"lengths":         lengths(100, 200),
		"huge":            lengths(MaxFrame+1, 0),
	}
	for name, b := range broken {
		if _, err := ReadMessage(bytes.NewReader(b)); !errors.Is(err, ErrFrame) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func rawFrame(headers, payload []byte) []byte {
	total := 12 + len(headers) + len(payload) + 4
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(total))
	_ = binary.Write(&b, binary.BigEndian, uint32(len(headers)))
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	b.Write(headers)
	b.Write(payload)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

func lengths(total, hlen uint32) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, total)
	_ = binary.Write(&b, binary.BigEndian, hlen)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

func flip(b []byte, i int) []byte {
	c := bytes.Clone(b)
	c[i] ^= 0xff
	return c
}

func TestBedrockSSE(t *testing.T) {
	var src bytes.Buffer
	src.Write(chunk(`{"type":"message_start","message":{"id":"m","model":"anthropic.claude"}}`))
	src.Write(encode([][2]string{{":event-type", "initial-response"}, {":message-type", "event"}}, []byte(`{}`)))
	src.Write(chunk("{\n \"type\": \"message_stop\"\n}"))
	out, err := io.ReadAll(BedrockSSE(io.NopCloser(&src)))
	want := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"anthropic.claude\"}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	if err != nil || string(out) != want {
		t.Fatalf("%q %v", out, err)
	}

	src.Reset()
	src.Write(chunk(`{"type":"ping"}`))
	src.Write(encode([][2]string{{":exception-type", "throttlingException"}, {":message-type", "exception"}}, []byte(`{"message":"slow down"}`)))
	src.Write(chunk(`{"type":"never"}`))
	out, err = io.ReadAll(BedrockSSE(io.NopCloser(&src)))
	if err != nil || !strings.Contains(string(out), `"type":"rate_limit_error","message":"throttlingException: slow down"`) || strings.Contains(string(out), "never") {
		t.Fatalf("%s %v", out, err)
	}
	src.Reset()
	src.Write(encode([][2]string{{":error-code", "InternalFailure"}, {":error-message", "boom"}, {":message-type", "error"}}, nil))
	if out, _ := io.ReadAll(BedrockSSE(io.NopCloser(&src))); !strings.Contains(string(out), `"api_error","message":"InternalFailure: boom"`) {
		t.Errorf("%s", out)
	}

	for name, frame := range map[string][]byte{
		"not json":      encode([][2]string{{":event-type", "chunk"}}, []byte(`x`)),
		"not base64":    encode([][2]string{{":event-type", "chunk"}}, []byte(`{"bytes":"!!"}`)),
		"event no json": encode([][2]string{{":event-type", "chunk"}}, []byte(`{"bytes":"`+base64.StdEncoding.EncodeToString([]byte("nope"))+`"}`)),
		"broken frame":  awsFrame[:20],
	} {
		r := BedrockSSE(io.NopCloser(bytes.NewReader(frame)))
		if _, err := io.ReadAll(r); !errors.Is(err, ErrFrame) {
			t.Errorf("%s: %v", name, err)
		}
		_ = r.Close()
	}
	for e, want := range map[string]string{"ServiceUnavailableException": "overloaded_error", "validationException": "invalid_request_error",
		"accessDeniedException": "permission_error", "resourceNotFoundException": "not_found_error", "modelNotReadyException": "overloaded_error"} {
		if got := anthropicErrorType(e); got != want {
			t.Errorf("%s: %s", e, got)
		}
	}
}

func FuzzReadMessage(f *testing.F) {
	f.Add(awsFrame)
	f.Add(chunk(`{"type":"ping"}`))
	f.Add([]byte{0, 0, 0, 16, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		r := bytes.NewReader(data)
		for {
			m, err := ReadMessage(r)
			if err != nil {
				return
			}
			again, err := ReadMessage(bytes.NewReader(encodeMessage(m)))
			if err != nil || !bytes.Equal(again.Payload, m.Payload) {
				t.Fatalf("round trip: %v", err)
			}
		}
	})
}

func FuzzBedrockSSE(f *testing.F) {
	f.Add(chunk(`{"type":"ping"}`))
	f.Add(awsFrame)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = io.ReadAll(BedrockSSE(io.NopCloser(bytes.NewReader(data))))
	})
}

func encodeMessage(m Message) []byte {
	var hs [][2]string
	for k, v := range m.Headers {
		hs = append(hs, [2]string{k, v})
	}
	return encode(hs, m.Payload)
}
