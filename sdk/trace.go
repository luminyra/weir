package weir

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/textproto"
	"sync"
)

// TraceHeader is where an answer of weir's names the trace that weir
// recorded the request under.
const TraceHeader = "X-Weir-Trace-Id"

var (
	// ErrNoTrace is a request through Transport whose context has no Trace.
	// It was not sent, since nobody could be charged for it.
	ErrNoTrace = errors.New("weir: the request's context has no trace")
	// ErrTraceChanged is a request of a Trace that weir recorded an earlier
	// request of under another ID. It was not sent, since the costs of the
	// two could not be found together.
	ErrTraceChanged = errors.New("weir: the trace was recorded under another ID")
)

// Trace is what the costs of one or more calls are found by. Make a new one
// for everything that is charged on its own: all calls of a Trace, those that
// an SDK tries again included, are added up. It is safe for concurrent use.
type Trace struct {
	sent string

	mu       sync.Mutex
	answered bool
	recorded string // when weir's word differs from sent
}

// NewTrace returns a Trace with a random ID.
func NewTrace() *Trace { return &Trace{sent: random(16)} }

// ID is what to ask Client.Costs for: the ID that weir recorded the calls
// under. That is the one Sent, unless something between the app and weir
// replaced it; read ID again once the calls are over.
func (t *Trace) ID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.recorded != "" {
		return t.recorded
	}
	return t.sent
}

// Sent is the ID that the calls are sent with. It never changes. When ID
// differs from it after a call, a proxy in between replaces trace IDs: put
// that right, since a call whose answer never arrives can then not be found.
func (t *Trace) Sent() string { return t.sent }

// Answered reports whether weir answered a call of t, with whatever status.
// When it did and there is still ErrNoRecord two minutes later, the call is
// free by mistake: its weir key is of another application than the token of
// the Client, or refused, or the application lacks durable_usage.
func (t *Trace) Answered() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.answered
}

type traceKey struct{}

// WithTrace returns a context whose requests through a Transport are those
// of t.
func WithTrace(ctx context.Context, t *Trace) context.Context {
	return context.WithValue(ctx, traceKey{}, t)
}

// Transport sends requests to weir with the Trace of their context, as a
// traceparent of their own. The traceparent, tracestate and baggage that a
// request already has are left out, so that those of a user never reach weir,
// also when their headers were copied. So are the headers for the connection
// alone, Connection, Proxy-Connection, Keep-Alive, Te, Trailer,
// Transfer-Encoding and Upgrade, and trailers: a Connection header that names
// traceparent has the next proxy delete it. A request without a Trace fails
// with ErrNoTrace.
//
// It has to be the last to touch the headers: a transport that adds tracing
// of its own, such as OpenTelemetry's, goes around it and not into Base.
type Transport struct {
	// Base sends the requests. Nil is http.DefaultTransport.
	Base http.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	trace, _ := r.Context().Value(traceKey{}).(*Trace)
	if err := trace.usable(); err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	out := r.Clone(r.Context())
	if out.Header == nil {
		out.Header = http.Header{}
	}
	for name := range out.Header {
		// A key set past http.Header's methods may be of any case.
		switch textproto.CanonicalMIMEHeaderKey(name) {
		case "Traceparent", "Tracestate", "Baggage",
			"Connection", "Proxy-Connection", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade":
			delete(out.Header, name)
		}
	}
	out.Trailer = nil
	out.Header.Set("Traceparent", "00-"+trace.sent+"-"+random(8)+"-01")
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(out)
	if resp != nil {
		trace.heard(resp.Header.Get(TraceHeader))
	}
	return resp, err
}

func (t *Trace) usable() error {
	if t == nil || t.sent == "" {
		return ErrNoTrace
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.recorded != "" {
		return fmt.Errorf("%w: sent %s, recorded %s", ErrTraceChanged, t.sent, t.recorded)
	}
	return nil
}

// heard takes note of the trace that an answer names, if it does: one
// that is not weir's, such as a proxy's 502, names none.
func (t *Trace) heard(id string) {
	if !validTrace(id) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.answered = true
	if id != t.sent && t.recorded == "" {
		t.recorded = id
	}
}

// validTrace reports whether id is a W3C trace ID.
func validTrace(id string) bool {
	if len(id) != 32 {
		return false
	}
	zero := true
	for _, c := range []byte(id) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		zero = zero && c == '0'
	}
	return !zero
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}
