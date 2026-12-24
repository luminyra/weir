package gateway

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/toll"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// asked is a stream for an end user, the answer to which ends soon when it
// asks to reason and never otherwise.
func asked(user string, reason bool) string {
	effort := ""
	if reason {
		effort = `"reasoning_effort":"high",`
	}
	return fmt.Sprintf(`{"model":"chat","stream":true,%s"user":%q,"messages":[{"role":"user","content":"hi"}]}`, effort, user)
}

func thinksIfAsked(w http.ResponseWriter, r *http.Request, body []byte) {
	d := time.Minute
	if bytes.Contains(body, []byte("reasoning_effort")) {
		d = 200 * time.Millisecond
	}
	thinks(d)(w, r, body)
}

func (e *env) leaveAll(n int, body string) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { e.leave("/v1/chat/completions", body, "word", 5*time.Second) })
	}
	wg.Wait()
}

// ended waits for n records and a little for more, and returns them.
func (e *env) ended(n int) []usage.Record {
	e.t.Helper()
	e.recorded(n)
	time.Sleep(100 * time.Millisecond)
	e.rec.mu.Lock()
	defer e.rec.mu.Unlock()
	return append([]usage.Record(nil), e.rec.recs...)
}

// One user who leaves many slow answers takes none of the places in which
// weir reads on for the others, and admins hear of it.
func TestOneUserCannotTakeAllPlaces(t *testing.T) {
	for name, endUsers := range map[string]bool{"end users": true, "keys": false} {
		t.Run(name, func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
			if err != nil {
				t.Fatal(err)
			}
			var logs syncBuffer
			e := lingerEnv(t, 20*time.Second, 0, thinksIfAsked, func(o *Options) {
				o.Metrics, o.Logger = m, slog.New(slog.NewTextHandler(&logs, nil))
			})
			k := e.keyRec
			k.EndUsers = endUsers
			e.setKey(k)
			e.leaveAll(100, asked("filler", false))
			if n := len(e.ended(95)); n != 95 {
				t.Fatalf("%d of 100 ended, not 95", n)
			}
			if !endUsers {
				e.key, k = e.newKey(e.member.ID, false)
				e.setKey(k)
			}
			e.leave("/v1/chat/completions", asked("another", true), "word", 5*time.Second)
			if rec := e.recorded(96); rec.CostStatus != usage.CostExact || rec.OutputTokens != 2005 {
				t.Errorf("another user's %+v", rec)
			}
			if out := logs.String(); strings.Count(out, "is not read on") != 1 || !strings.Contains(out, "limit=user") || strings.Contains(out, "filler") {
				t.Errorf("logged %s", out)
			}
			var rm metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &rm); err != nil {
				t.Fatal(err)
			}
			refused := int64(0)
			for _, sm := range rm.ScopeMetrics {
				for _, md := range sm.Metrics {
					if md.Name == "weir.linger.refused" {
						for _, p := range md.Data.(metricdata.Sum[int64]).DataPoints {
							if v, _ := p.Attributes.Value("limit"); v.AsString() == "user" {
								refused += p.Value
							}
						}
					}
				}
			}
			if refused != 95 {
				t.Errorf("counted %d", refused)
			}
			e.gw.StopLingering()
			e.ended(101)
		})
	}
}

// An application's answers read on hold at most half of a credential's
// slots, which other applications may wait for.
func TestReadingOnLeavesSlotsOfACredential(t *testing.T) {
	up := newFake(t, thinks(time.Minute))
	p := capped("oa", up.srv.URL+"/v1", 0)
	p.Credentials[0].MaxConcurrency = 6
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))}, func(o *Options) {
		o.Ledger, o.LingerTimeout, o.CredentialSlots = recorderLedger{o.Recorder}, 20*time.Second, &losingSlots{}
	})
	e.keys.durable = true
	k := e.keyRec
	k.EndUsers = true
	e.setKey(k)
	for i := range 6 {
		e.leave("/v1/chat/completions", asked(fmt.Sprint("u", i), false), "word", 5*time.Second)
	}
	if n := len(e.ended(3)); n != 3 {
		t.Errorf("%d of 6 ended, not 3", n)
	}
	e.gw.StopLingering()
	e.ended(6)
}

// What weir does not read on costs what the model may have written unseen
// in its time, and no more than the client let it write.
func TestUnseenReasoningIsGuessed(t *testing.T) {
	const ask = `{"model":"chat","stream":%v,%s"messages":[{"role":"user","content":"hi"}]}`
	const reason, short = `"reasoning_effort":"high",`, `"reasoning_effort":"high","max_tokens":150,`
	for name, tt := range map[string]struct {
		durable, stream bool
		more            string
		least, most     int64
	}{
		"stream":           {true, true, reason, 220, 500},
		"whole":            {true, false, reason, 220, 500},
		"up to its limit":  {true, true, short, 150, 150},
		"does not reason":  {true, true, "", 1, 1},
		"another app":      {false, true, reason, 1, 1},
		"another app's, 2": {false, false, reason, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := lingerEnv(t, 0, 0, func(w http.ResponseWriter, r *http.Request, body []byte) {
				if isStream(body) {
					writeSSE(w, strings.TrimSpace(fmt.Sprintf(chunk, "word")))
				}
				<-r.Context().Done()
			})
			e.keys.durable = tt.durable
			e.leave("/v1/chat/completions", fmt.Sprintf(ask, tt.stream, tt.more), "never", 1200*time.Millisecond)
			rec := e.recorded(1)
			if rec.OutputTokens < tt.least || rec.OutputTokens > tt.most || rec.CostStatus != usage.CostEstimated || rec.CostMayBeLow != (tt.more != "") {
				t.Errorf("record %+v", rec)
			}
			if want := toll.Amount(rec.InputTokens*3000 + rec.OutputTokens*15000); rec.Cost != want {
				t.Errorf("cost %s, want %s", rec.Cost, want)
			}
		})
	}
}

// A model that writes at its pace is charged for that alone.
func TestVisibleTextIsNotGuessed(t *testing.T) {
	e := lingerEnv(t, 0, 0, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		for r.Context().Err() == nil {
			_, _ = io.WriteString(w, strings.TrimSpace(fmt.Sprintf(chunk, "word"))+"\n\n")
			_ = http.NewResponseController(w).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	e.leave("/v1/chat/completions", asked("u", true), "never", 1500*time.Millisecond)
	if rec := e.recorded(1); rec.OutputTokens < 5 || rec.OutputTokens > 20 || !rec.CostMayBeLow {
		t.Errorf("record %+v", rec)
	}
}
