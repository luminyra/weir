package gateway

import (
	"bytes"
	"context"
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
// all of a body, and of a stream the events that end the answer, or one of
// its choices, and what follows them. Audio passes through, since a client
// knows its end only by the end of the response.
type heldAnswer struct {
	http.ResponseWriter
	// client is done when the client left: the answer then goes nowhere,
	// which must not end it, since weir may read on for its usage.
	client  context.Context
	timeout time.Duration
	stream  bool // an event stream
	through bool // passes through
	status  int
	// held is what the client gets last: a body, or the events of a stream
	// that end its choices.
	held []byte
	// part is a stream's event that is not whole yet.
	part []byte
	// choices are the choices of the answer whose end is held, and ended
	// says that so is the end of the answer.
	choices map[int]bool
	ended   bool
	// cut says that the client got a part of an answer that must not end
	// as if it were whole.
	cut bool
}

// hold makes w hold the end of the answer to call back, when its
// application charges for its usage. The handler defers cut before it
// defers finish, which stores the usage.
func (g *Gateway) hold(client context.Context, w http.ResponseWriter, d translate.Dialect, call *inference.Call) (held http.ResponseWriter, cut func()) {
	if !call.Durable(g.o.Ledger) {
		return w, func() {}
	}
	h := &heldAnswer{ResponseWriter: w, client: client, timeout: g.o.StreamIdleTimeout}
	call.Stored = func(err error) {
		if err == nil {
			h.release()
			return
		}
		if h.stream || h.through {
			h.cut = true
			return
		}
		h.held, h.part, h.status = nil, nil, 0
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
	switch {
	case h.through:
		_, err := h.ResponseWriter.Write(p)
		return len(p), h.lost(err)
	case !h.stream || h.ended:
		h.held = append(h.held, p...)
		return len(p), nil
	}
	from := max(len(h.part)-3, 0) // the end of an event may span two writes
	h.part = append(h.part, p...)
	var pass []byte
	start := 0
	for !h.ended {
		n := eventEnd(h.part[from:])
		if n < 0 {
			break
		}
		event := h.part[start : from+n]
		if h.holds(event) {
			h.held = append(h.held, event...)
		} else {
			pass = append(pass, event...)
		}
		start += len(event)
		from = start
	}
	rest := h.part[start:]
	if h.ended {
		h.held = append(h.held, rest...)
		rest = nil
	}
	h.part = append(h.part[:0], rest...)
	if len(pass) == 0 {
		return len(p), nil
	}
	_, err := h.ResponseWriter.Write(pass)
	return len(p), h.lost(err)
}

// lost is an error of writing to the client, none once it left.
func (h *heldAnswer) lost(err error) error {
	if err != nil && h.client != nil && h.client.Err() != nil {
		return nil
	}
	return err
}

// FlushError flushes what the client may have.
func (h *heldAnswer) FlushError() error {
	if h.stream || h.through {
		return h.lost(http.NewResponseController(h.ResponseWriter).Flush())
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
	if _, err := w.Write(append(h.held, h.part...)); err == nil && h.stream {
		_ = w.Flush()
	}
	h.held, h.part = nil, nil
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

// holds reports whether an event of a stream, in any API weir serves,
// belongs to the end of the answer or of one of its choices.
func (h *heldAnswer) holds(event []byte) bool {
	var data []byte
	for line := range bytes.Lines(event) {
		if rest, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(data, rest...)
		}
	}
	if data = bytes.TrimSpace(data); len(data) == 0 {
		return false // a comment that keeps the connection alive
	}
	if string(data) == "[DONE]" {
		h.ended = true
		return true
	}
	type choice struct {
		Index        int    `json:"index"`
		Reason       string `json:"finish_reason"`
		GeminiReason string `json:"finishReason"`
	}
	var e struct {
		Type       string         `json:"type"`
		Choices    []choice       `json:"choices"`
		Candidates []choice       `json:"candidates"`
		Delta      jsontext.Value `json:"delta"` // a string in some events
	}
	_ = json.Unmarshal(data, &e)
	switch e.Type {
	case "message_stop", "response.completed", "response.incomplete", "response.failed",
		"transcript.text.done", "speech.audio.done":
		h.ended = true
		return true
	case "image_generation.completed", "image_edit.completed":
		return true // one image; others may follow
	}
	choices := append(e.Choices, e.Candidates...)
	hold := len(choices) == 0 && len(h.choices) > 0 // the usage of them all
	for _, c := range choices {
		if c.Reason != "" || c.GeminiReason != "" {
			if h.choices == nil {
				h.choices = map[int]bool{}
			}
			h.choices[c.Index] = true
		}
		hold = hold || h.choices[c.Index]
	}
	var delta struct {
		StopReason string `json:"stop_reason"`
	}
	if e.Delta.Kind() == '{' && json.Unmarshal(e.Delta, &delta) == nil && delta.StopReason != "" {
		h.ended = true
		return true
	}
	return hold
}
