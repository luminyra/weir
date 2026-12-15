package cloud

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
)

// MaxFrame bounds an event stream message. Bedrock's are far smaller.
const MaxFrame = 16 << 20

// Message is one message of an AWS event stream: its string headers, such
// as :event-type, and its payload. Headers of other types are skipped.
type Message struct {
	Headers map[string]string
	Payload []byte
}

// ErrFrame reports a malformed event stream message.
var ErrFrame = errors.New("cloud: malformed event stream message")

// ReadMessage reads one message of the binary event stream encoding:
// a prelude of the total and header lengths and its CRC-32, the headers,
// the payload and the CRC-32 of all that precedes it. It returns io.EOF
// at a clean end and ErrFrame for a broken message.
func ReadMessage(r io.Reader) (Message, error) {
	var prelude [12]byte
	if _, err := io.ReadFull(r, prelude[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return Message{}, fmt.Errorf("%w: truncated prelude", ErrFrame)
		}
		return Message{}, err
	}
	total := binary.BigEndian.Uint32(prelude[0:4])
	hlen := binary.BigEndian.Uint32(prelude[4:8])
	if crc32.ChecksumIEEE(prelude[:8]) != binary.BigEndian.Uint32(prelude[8:12]) {
		return Message{}, fmt.Errorf("%w: prelude checksum", ErrFrame)
	}
	if total < 16 || total > MaxFrame || hlen > total-16 {
		return Message{}, fmt.Errorf("%w: length %d with %d header bytes", ErrFrame, total, hlen)
	}
	frame := make([]byte, total)
	copy(frame, prelude[:])
	if _, err := io.ReadFull(r, frame[12:]); err != nil {
		return Message{}, fmt.Errorf("%w: truncated message", ErrFrame)
	}
	if crc32.ChecksumIEEE(frame[:total-4]) != binary.BigEndian.Uint32(frame[total-4:]) {
		return Message{}, fmt.Errorf("%w: message checksum", ErrFrame)
	}
	headers, err := parseHeaders(frame[12 : 12+hlen])
	if err != nil {
		return Message{}, err
	}
	return Message{Headers: headers, Payload: frame[12+hlen : total-4]}, nil
}

// headerSizes is the value size of the fixed-size header types, by type.
var headerSizes = map[byte]int{0: 0, 1: 0, 2: 1, 3: 2, 4: 4, 5: 8, 8: 8, 9: 16}

func parseHeaders(b []byte) (map[string]string, error) {
	out := map[string]string{}
	for len(b) > 0 {
		n := int(b[0])
		if len(b) < 1+n+1 {
			return nil, fmt.Errorf("%w: header name", ErrFrame)
		}
		name := string(b[1 : 1+n])
		typ := b[1+n]
		b = b[2+n:]
		if size, ok := headerSizes[typ]; ok {
			if len(b) < size {
				return nil, fmt.Errorf("%w: header %s", ErrFrame, name)
			}
			b = b[size:]
			continue
		}
		if typ != 6 && typ != 7 {
			return nil, fmt.Errorf("%w: header type %d", ErrFrame, typ)
		}
		if len(b) < 2 {
			return nil, fmt.Errorf("%w: header %s", ErrFrame, name)
		}
		vlen := int(binary.BigEndian.Uint16(b))
		if len(b) < 2+vlen {
			return nil, fmt.Errorf("%w: header %s", ErrFrame, name)
		}
		if typ == 7 {
			out[name] = string(b[2 : 2+vlen])
		}
		b = b[2+vlen:]
	}
	return out, nil
}

// BedrockSSE turns the event stream of Bedrock's
// InvokeModelWithResponseStream for an Anthropic model into the
// server-sent events the Anthropic Messages API streams: each chunk's
// base64 bytes become one event named by its type. An exception becomes
// an Anthropic error event, after which the stream ends.
func BedrockSSE(body io.ReadCloser) io.ReadCloser {
	return &bedrockSSE{src: body, r: bufio.NewReader(body)}
}

type bedrockSSE struct {
	src  io.ReadCloser
	r    *bufio.Reader
	buf  bytes.Buffer
	done bool
	err  error
}

func (s *bedrockSSE) Close() error { return s.src.Close() }

func (s *bedrockSSE) Read(p []byte) (int, error) {
	for s.buf.Len() == 0 {
		if s.done {
			return 0, s.err
		}
		s.next()
	}
	return s.buf.Read(p)
}

// next converts one message into s.buf, or ends the stream.
func (s *bedrockSSE) next() {
	m, err := ReadMessage(s.r)
	if err != nil {
		s.done = true
		s.err = err
		if errors.Is(err, io.EOF) {
			s.err = io.EOF
		}
		return
	}
	switch m.Headers[":message-type"] {
	case "exception", "error":
		kind := m.Headers[":exception-type"]
		if kind == "" {
			kind = m.Headers[":error-code"]
		}
		var body struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(m.Payload, &body)
		msg := body.Message
		if msg == "" {
			msg = m.Headers[":error-message"]
		}
		type detail struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		s.event("error", struct {
			Type  string `json:"type"`
			Error detail `json:"error"`
		}{"error", detail{anthropicErrorType(kind), strings.TrimSpace(kind + ": " + msg)}})
		s.done, s.err = true, io.EOF
		return
	}
	if m.Headers[":event-type"] != "chunk" {
		return
	}
	var chunk struct {
		Bytes string `json:"bytes"`
	}
	if err := json.Unmarshal(m.Payload, &chunk); err != nil {
		s.done, s.err = true, fmt.Errorf("%w: chunk is not JSON", ErrFrame)
		return
	}
	data, err := base64.StdEncoding.DecodeString(chunk.Bytes)
	if err != nil {
		s.done, s.err = true, fmt.Errorf("%w: chunk bytes are not base64", ErrFrame)
		return
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil || !jsontext.Value(data).IsValid() {
		s.done, s.err = true, fmt.Errorf("%w: chunk event is not JSON", ErrFrame)
		return
	}
	compact := jsontext.Value(bytes.Clone(data))
	_ = compact.Compact()
	s.buf.WriteString("event: " + head.Type + "\ndata: ")
	s.buf.Write(compact)
	s.buf.WriteString("\n\n")
}

func (s *bedrockSSE) event(name string, v any) {
	data, _ := json.Marshal(v)
	s.buf.WriteString("event: " + name + "\ndata: ")
	s.buf.Write(data)
	s.buf.WriteString("\n\n")
}

// anthropicErrorType maps a Bedrock exception to Anthropic's error type.
func anthropicErrorType(exception string) string {
	switch strings.ToLower(exception) {
	case "throttlingexception":
		return "rate_limit_error"
	case "serviceunavailableexception", "modelnotreadyexception":
		return "overloaded_error"
	case "validationexception":
		return "invalid_request_error"
	case "accessdeniedexception":
		return "permission_error"
	case "resourcenotfoundexception":
		return "not_found_error"
	}
	return "api_error"
}
