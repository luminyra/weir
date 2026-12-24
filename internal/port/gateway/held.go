package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// unstored is what a client reads whose usage cannot be stored.
const unstored = "usage cannot be recorded right now"

// heldAnswer holds the end of an answer back until its usage is stored:
// all of a body, and of a stream the events from the one that ends the
// answer on. Audio passes through, since a client knows its end only by
// the end of the response.
type heldAnswer struct {
	http.ResponseWriter
	timeout time.Duration
	stream  bool // an event stream
	through bool // passes through
	status  int
	// held is what the client has not got: a body, or the events of a
	// stream after the last whole one sent.
	held []byte
	// ended says that the event that ends the answer is held.
	ended bool
	// cut says that the client got a part of an answer that must not end
	// as if it were whole.
	cut bool
}

// hold makes w hold the end of the answer to call back, when its
// application charges for its usage. The handler defers cut before it
// defers finish, which stores the usage.
func (g *Gateway) hold(w http.ResponseWriter, d translate.Dialect, call *inference.Call) (held http.ResponseWriter, cut func()) {
	if g.o.Ledger == nil || !call.Caller.Application.DurableUsage {
		return w, func() {}
	}
	h := &heldAnswer{ResponseWriter: w, timeout: g.o.StreamIdleTimeout}
	call.Stored = func(err error) {
		if err == nil {
			h.release()
			return
		}
		if h.stream || h.through {
			h.cut = true
			return
		}
		h.held, h.status = nil, 0
		for _, k := range []string{"Content-Disposition", "Content-Language"} {
			h.Header().Del(k)
		}
		call.Record.Status = g.fail(w, d, translate.KindOverloaded, http.StatusServiceUnavailable, unstored, time.Second)
	}
	return h, func() {
		if h.cut {
			panic(http.ErrAbortHandler) // the client sees the answer break off
		}
	}
}

// Unwrap lets an http.ResponseController set deadlines.
func (h *heldAnswer) Unwrap() http.ResponseWriter { return h.ResponseWriter }

func (h *heldAnswer) WriteHeader(status int) {
	if status < 200 {
		h.ResponseWriter.WriteHeader(status)
		return
	}
	if h.status != 0 {
		return
	}
	h.status = status
	h.stream = isEventStream(h.Header())
	ct := strings.ToLower(h.Header().Get("Content-Type"))
	h.through = strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "application/octet-stream")
	if h.through {
		// The length would tell the client the end before it comes.
		h.Header().Del("Content-Length")
	}
	if h.stream || h.through {
		h.ResponseWriter.WriteHeader(status)
	}
}

func (h *heldAnswer) Write(p []byte) (int, error) {
	if h.status == 0 {
		h.WriteHeader(http.StatusOK)
	}
	if h.through {
		return h.ResponseWriter.Write(p)
	}
	from := max(len(h.held)-3, 0) // the end of an event may span two writes
	h.held = append(h.held, p...)
	if !h.stream || h.ended {
		return len(p), nil
	}
	sent := 0
	for !h.ended {
		n := eventEnd(h.held[from:])
		if n < 0 {
			break
		}
		end := from + n
		if endsAnswer(h.held[sent:end]) {
			h.ended = true
			break
		}
		sent, from = end, end
	}
	if sent == 0 {
		return len(p), nil
	}
	_, err := h.ResponseWriter.Write(h.held[:sent])
	h.held = append(h.held[:0], h.held[sent:]...)
	return len(p), err
}

// FlushError flushes what the client may have.
func (h *heldAnswer) FlushError() error {
	if h.stream || h.through {
		return http.NewResponseController(h.ResponseWriter).Flush()
	}
	return nil
}

// release sends what is held.
func (h *heldAnswer) release() {
	if h.status == 0 || h.through {
		return
	}
	if !h.stream {
		h.ResponseWriter.WriteHeader(h.status)
	}
	w := newStreamWriter(h.ResponseWriter, h.timeout)
	if _, err := w.Write(h.held); err == nil && h.stream {
		_ = w.Flush()
	}
	h.held = nil
}

// eventEnd is the length of b up to the end of its first event, or -1.
func eventEnd(b []byte) int {
	end := -1
	for _, blank := range []string{"\n\n", "\n\r\n"} {
		if i := bytes.Index(b, []byte(blank)); i >= 0 && (end < 0 || i+len(blank) < end) {
			end = i + len(blank)
		}
	}
	return end
}

// endsAnswer reports whether an event tells the client that the answer is
// whole, in any API weir serves as a stream.
func endsAnswer(event []byte) bool {
	var data []byte
	for line := range bytes.Lines(event) {
		if rest, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(data, rest...)
		}
	}
	data = bytes.TrimSpace(data)
	if string(data) == "[DONE]" {
		return true
	}
	var e struct {
		Type    string `json:"type"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Candidates []struct {
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		Delta jsontext.Value `json:"delta"` // a string in some events
	}
	_ = json.Unmarshal(data, &e)
	switch e.Type {
	case "message_stop", "response.completed", "response.incomplete", "response.failed",
		"transcript.text.done", "speech.audio.done", "image_generation.completed", "image_edit.completed":
		return true
	}
	for _, c := range e.Choices {
		if c.FinishReason != "" {
			return true
		}
	}
	for _, c := range e.Candidates {
		if c.FinishReason != "" {
			return true
		}
	}
	var delta struct {
		StopReason string `json:"stop_reason"`
	}
	return e.Delta.Kind() == '{' && json.Unmarshal(e.Delta, &delta) == nil && delta.StopReason != ""
}
