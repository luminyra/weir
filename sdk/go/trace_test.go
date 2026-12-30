package weir_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	weir "github.com/luminyra/weir/sdk/go"
)

const users = "4bf92f3577b34da6a3ce929d0e0e4736" // a trace ID that a user sent

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// answer is a Base that records what it got and names trace in its answers,
// or the one it was sent when trace is empty.
func answer(got *[]http.Header, trace string) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		*got = append(*got, r.Header)
		h := http.Header{}
		h.Set(weir.TraceHeader, trace)
		if trace == "" {
			h.Set(weir.TraceHeader, strings.Split(r.Header.Get("Traceparent"), "-")[1])
		}
		return &http.Response{StatusCode: 200, Header: h, Body: http.NoBody}, nil
	}
}

func request(ctx context.Context, body io.Reader) *http.Request {
	return httptest.NewRequestWithContext(ctx, "POST", "http://weir.test/v1/messages", body)
}

func TestTransportLeavesOutTheUsersTrace(t *testing.T) {
	var got []http.Header
	trace := weir.NewTrace()
	r := request(weir.WithTrace(t.Context(), trace), nil)
	r.Header.Set("Traceparent", "00-"+users+"-00f067aa0ba902b7-01")
	r.Header["traceparent"] = []string{"00-" + users + "-00f067aa0ba902b7-01"}
	r.Header["TRACESTATE"] = []string{"a=b"}
	r.Header.Set("Baggage", "user=1")
	// They would have a proxy take the app's own away, or are for this
	// connection alone.
	r.Header.Set("Connection", "keep-alive, traceparent")
	r.Header["connection"] = []string{"Traceparent"}
	for _, name := range []string{"Proxy-Connection", "Keep-Alive", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		r.Header.Set(name, "traceparent")
	}
	r.Trailer = http.Header{"Traceparent": {"00-" + users + "-00f067aa0ba902b7-01"}}
	r.Header.Set("X-Api-Key", "k")
	before := r.Header.Clone()
	base := answer(&got, "")
	transport := &weir.Transport{Base: roundTrip(func(r *http.Request) (*http.Response, error) {
		if len(r.Trailer) != 0 {
			t.Errorf("trailers %v", r.Trailer)
		}
		return base(r)
	})}
	if trace.Answered() {
		t.Error("answered before the call")
	}
	for range 2 { // an SDK tries again with the same request
		if _, err := transport.RoundTrip(r); err != nil {
			t.Fatal(err)
		}
	}
	form := regexp.MustCompile("^00-" + trace.Sent() + "-[0-9a-f]{16}-01$")
	for _, h := range got {
		if len(h) != 2 || h.Get("X-Api-Key") != "k" || len(h["Traceparent"]) != 1 || !form.MatchString(h.Get("Traceparent")) {
			t.Errorf("sent %v", h)
		}
	}
	if len(got) != 2 || got[0].Get("Traceparent") == got[1].Get("Traceparent") {
		t.Error("two tries have the same parent")
	}
	if len(r.Header) != len(before) || r.Header.Get("Traceparent") != before.Get("Traceparent") {
		t.Errorf("the caller's request was changed to %v", r.Header)
	}
	if !trace.Answered() || trace.ID() != trace.Sent() || trace.Sent() == users || trace.Sent() == weir.NewTrace().Sent() {
		t.Errorf("ID %s, sent %s", trace.ID(), trace.Sent())
	}
}

type closing struct {
	io.Reader
	closed bool
}

func (c *closing) Close() error { c.closed = true; return nil }

func TestTransportWithoutATrace(t *testing.T) {
	var got []http.Header
	transport := &weir.Transport{Base: answer(&got, "")}
	for name, ctx := range map[string]context.Context{"none": t.Context(), "nil": weir.WithTrace(t.Context(), nil), "zero": weir.WithTrace(t.Context(), new(weir.Trace))} {
		body := &closing{Reader: strings.NewReader("{}")}
		r := request(ctx, nil)
		r.Body = body
		if _, err := transport.RoundTrip(r); !errors.Is(err, weir.ErrNoTrace) || len(got) != 0 || !body.closed {
			t.Errorf("%s: %v, %d sent, body closed: %t", name, err, len(got), body.closed)
		}
	}
	if _, err := transport.RoundTrip((&http.Request{}).WithContext(t.Context())); !errors.Is(err, weir.ErrNoTrace) {
		t.Error(err)
	}
}

func TestTransportFollowsWeirsWord(t *testing.T) {
	var got []http.Header
	const other = "0af7651916cd43dd8448eb211c80319c"
	for name, test := range map[string]struct{ says, id string }{
		"another":   {other, other},
		"nothing":   {" ", ""},
		"no trace":  {"nope", ""},
		"uppercase": {strings.ToUpper(other), ""},
		"zeros":     {strings.Repeat("0", 32), ""},
	} {
		trace := weir.NewTrace()
		transport := &weir.Transport{Base: answer(&got, test.says)}
		if _, err := transport.RoundTrip(request(weir.WithTrace(t.Context(), trace), nil)); err != nil {
			t.Fatal(err)
		}
		if trace.Answered() != (test.id != "") {
			t.Errorf("%s: answered: %t", name, trace.Answered())
		}
		want := test.id
		if want == "" {
			want = trace.Sent()
		}
		if trace.ID() != want {
			t.Errorf("%s: ID %s, want %s", name, trace.ID(), want)
		}
		_, err := transport.RoundTrip(request(weir.WithTrace(t.Context(), trace), nil))
		if changed := trace.ID() != trace.Sent(); errors.Is(err, weir.ErrTraceChanged) != changed {
			t.Errorf("%s: the next call: %v", name, err)
		}
	}
}

// Calls under way at once may each come back under another ID. The first is
// kept, so that ID does not change once it has been read.
func TestTransportKeepsTheFirstWord(t *testing.T) {
	trace := weir.NewTrace()
	ctx := weir.WithTrace(t.Context(), trace)
	first, second := strings.Repeat("1", 32), strings.Repeat("2", 32)
	outer := &weir.Transport{Base: roundTrip(func(r *http.Request) (*http.Response, error) {
		var got []http.Header
		// Another call begins and ends while this one is under way.
		if _, err := (&weir.Transport{Base: answer(&got, first)}).RoundTrip(request(ctx, nil)); err != nil {
			t.Error(err)
		}
		return answer(&got, second)(r)
	})}
	if _, err := outer.RoundTrip(request(ctx, nil)); err != nil || trace.ID() != first {
		t.Errorf("ID %s, %v", trace.ID(), err)
	}
}

// The zero Transport works, also for a request made by hand.
func TestTransportOnTheWire(t *testing.T) {
	trace := weir.NewTrace()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if v := r.Header.Values("Traceparent"); len(v) != 1 || !strings.Contains(v[0], trace.Sent()) {
			t.Errorf("got %q", v)
		}
	}))
	defer srv.Close()
	r, _ := http.NewRequestWithContext(weir.WithTrace(t.Context(), trace), "GET", srv.URL, nil)
	r.Header = nil
	resp, err := (&weir.Transport{}).RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	srv.Close()
	r, _ = http.NewRequestWithContext(weir.WithTrace(t.Context(), trace), "GET", srv.URL, nil)
	if _, err := (&weir.Transport{}).RoundTrip(r); err == nil {
		t.Error("nobody answered, without an error")
	}
}
