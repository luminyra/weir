package meter_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/till/sdk/go/usage"
	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
	"github.com/luminyra/weir/sdk/go/meter"
)

const trace = "4bf92f3577b34da6a3ce929d0e0e4736"

type token struct{}

func (token) Token(context.Context) (string, error) { return "a.b.c", nil }

func newClient(t *testing.T, status int, body string) *weir.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := weir.New(weir.ClientConfig{URL: srv.URL, Insecure: true, Tokens: token{}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// costs is weir's answer for a trace of count requests, of which it lists one
// for each kind and cost.
func costs(status string, count int, total string, kindCost ...string) string {
	var list []string
	withheld := toll.Amount(0)
	for i := 0; i < len(kindCost); i += 2 {
		if kindCost[i] == weir.Withheld {
			n, err := toll.ParseAmount(kindCost[i+1])
			if err != nil {
				panic(err)
			}
			withheld += n
		}
		list = append(list, fmt.Sprintf(`{"id":"r%d","cost_status":%q,"error_kind":%q,"cost":%q}`, i, status, kindCost[i], kindCost[i+1]))
	}
	return fmt.Sprintf(`{"trace_id":%q,"status":%q,"settled":%t,"cost":%q,"withheld_cost":%q,"request_count":%d,"requests":[%s]}`,
		trace, status, status == "exact" || status == "estimated", total, withheld, count, strings.Join(list, ","))
}

func TestRead(t *testing.T) {
	none := `{"code":"NOT_FOUND","details":[{"reason":"WEIR_TRACE_NOT_FOUND"}]}`
	final := func(n int64) usage.Reading { return usage.Reading{Status: usage.Final, Cost: n} }
	for name, test := range map[string]struct {
		status int
		body   string
		cfg    meter.Config
		want   usage.Reading
		err    error
		logs   string
	}{
		"whole":            {200, costs("exact", 1, "0.0081", "", "0.0081"), meter.Config{}, final(8100), nil, ""},
		"rounded up":       {200, costs("exact", 1, "0.000018301", "", "0.000018301"), meter.Config{}, final(19), nil, ""},
		"free":             {200, costs("exact", 1, "0", "", "0"), meter.Config{}, final(0), nil, ""},
		"cut off":          {200, costs("estimated", 1, "0.0001", "canceled", "0.0001"), meter.Config{}, final(100), nil, ""},
		"withheld":         {200, costs("exact", 1, "0.0081", "usage_unavailable", "0.0081"), meter.Config{}, final(0), nil, "cost=0.0081"},
		"one withheld":     {200, costs("exact", 2, "0.0082", "usage_unavailable", "0.0081", "", "0.0001"), meter.Config{}, final(100), nil, "cost=0.0081"},
		"withheld charged": {200, costs("exact", 1, "0.0081", "usage_unavailable", "0.0081"), meter.Config{ChargeWithheld: true}, final(8100), nil, ""},
		"a long trace":     {200, costs("exact", 101, "0.0081", "", "0.0001"), meter.Config{}, final(8100), nil, ""},
		"much withheld":    {200, `{"trace_id":"` + trace + `","status":"exact","settled":true,"cost":"0.1501","withheld_cost":"0.15","request_count":103,"requests":[{"id":"r","cost_status":"exact","cost":"0"}]}`, meter.Config{}, final(100), nil, "cost=0.15"},
		"under way":        {200, costs("pending", 1, "0", "", "0"), meter.Config{}, usage.Reading{Status: usage.Pending}, nil, ""},
		"unknown":          {200, costs("unknown", 1, "0.5", "", "0.5"), meter.Config{}, usage.Reading{Status: usage.Unknown}, nil, ""},
		"no record":        {404, none, meter.Config{}, usage.Reading{Status: usage.Absent}, nil, "durable_usage"},
		"not weir":         {404, `{}`, meter.Config{}, usage.Reading{}, weir.ErrUnexpected, ""},
		"no role":          {403, `{}`, meter.Config{}, usage.Reading{}, weir.ErrForbidden, ""},
		"refused":          {400, `{}`, meter.Config{}, usage.Reading{}, weir.ErrUnexpected, ""},
	} {
		var logs bytes.Buffer
		test.cfg.Price, test.cfg.Logger = meter.RoundUp(toll.Micro), slog.New(slog.NewTextHandler(&logs, nil))
		m, err := meter.New(newClient(t, test.status, test.body), test.cfg, usage.Config{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Read(t.Context(), usage.Charge{ID: "u:1", Ref: trace})
		if got != test.want || !errors.Is(err, test.err) {
			t.Errorf("%s: %+v, %v; want %+v, %v", name, got, err, test.want, test.err)
		}
		if l := logs.String(); !strings.Contains(l, test.logs) || (l == "") != (test.logs == "") {
			t.Errorf("%s: logged %q", name, l)
		}
	}
}

// A Ref that can never be found ends the charge instead of being asked for
// ever.
func TestReadWithoutATrace(t *testing.T) {
	var logs bytes.Buffer
	m, err := meter.New(newClient(t, 500, ""), meter.Config{Price: meter.RoundUp(toll.Cent), Logger: slog.New(slog.NewTextHandler(&logs, nil))}, usage.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Read(t.Context(), usage.Charge{ID: "u:1"}); err != nil || got.Status != usage.Unknown || !strings.Contains(logs.String(), "charge=u:1") {
		t.Errorf("%+v, %v, %s", got, err, &logs)
	}
}

func TestPrice(t *testing.T) {
	for _, test := range []struct{ unit, cost, want toll.Amount }{
		{toll.Cent, 1, 1}, {toll.Cent, toll.Cent, 1}, {toll.Cent, toll.Cent + 1, 2}, {toll.Micro, toll.Dollar, 1_000_000},
		{1, math.MaxInt64, math.MaxInt64}, {2, math.MaxInt64, math.MaxInt64/2 + 1},
	} {
		if got, err := meter.RoundUp(test.unit)(usage.Charge{}, test.cost); got != int64(test.want) || err != nil {
			t.Errorf("%s in units of %s: %d, want %d", test.cost, test.unit, got, test.want)
		}
	}
	bad := errors.New("no rate")
	m, err := meter.New(newClient(t, 200, costs("exact", 1, "0.01", "", "0.01")), meter.Config{
		Price: func(usage.Charge, toll.Amount) (int64, error) { return 7, bad }}, usage.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Read(t.Context(), usage.Charge{Ref: trace}); !errors.Is(err, bad) || got != (usage.Reading{}) {
		t.Errorf("%+v, %v", got, err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a unit of 0 is none")
		}
	}()
	meter.RoundUp(0)
}

func TestNew(t *testing.T) {
	if _, err := meter.New(nil, meter.Config{Price: meter.RoundUp(toll.Cent)}, usage.Config{}); err == nil {
		t.Error("no client")
	}
	if _, err := meter.New(newClient(t, 200, ""), meter.Config{}, usage.Config{}); err == nil {
		t.Error("no price")
	}
	client := newClient(t, 200, "")
	for _, test := range []struct {
		known, unknown time.Duration
		ok             bool
	}{{0, 0, true}, {0, time.Second, true}, {299 * time.Second, 0, true}, {300 * time.Second, 0, false}, {9 * time.Second, 10 * time.Second, true},
		{10 * time.Second, 10 * time.Second, false}, {-1, 0, false}, {0, -1, false}} {
		_, err := meter.New(client, meter.Config{Price: meter.RoundUp(1), KnownAfter: test.known}, usage.Config{UnknownGrace: test.unknown})
		if (err == nil) != test.ok {
			t.Errorf("KnownAfter %s of %s: %v", test.known, test.unknown, err)
		}
	}
}

// A request whose cost weir does not know, as one that broke off, does not
// make the others free.
func TestKnownPart(t *testing.T) {
	unknown := usage.Reading{Status: usage.Unknown}
	for name, test := range map[string]struct {
		body  string
		cfg   meter.Config
		since time.Duration // that the cost has not been known
		want  usage.Reading
	}{
		"at first":      {costs("unknown", 2, "0.0081", "interrupted", "0", "", "0.0081"), meter.Config{}, 0, unknown},
		"soon":          {costs("unknown", 2, "0.0081", "interrupted", "0", "", "0.0081"), meter.Config{}, 230 * time.Second, unknown},
		"by default":    {costs("unknown", 2, "0.0081", "interrupted", "0", "", "0.0081"), meter.Config{}, 240 * time.Second, usage.Reading{Status: usage.Final, Cost: 8100}},
		"earlier":       {costs("unknown", 2, "0.0081", "interrupted", "0", "", "0.0081"), meter.Config{KnownAfter: time.Second}, time.Second, usage.Reading{Status: usage.Final, Cost: 8100}},
		"nothing known": {costs("unknown", 1, "0", "interrupted", "0"), meter.Config{}, time.Hour, unknown},
		"but withheld":  {costs("unknown", 2, "0.0081", "interrupted", "0", "usage_unavailable", "0.0081"), meter.Config{}, time.Hour, unknown},
	} {
		var logs bytes.Buffer
		test.cfg.Price, test.cfg.Logger = meter.RoundUp(toll.Micro), slog.New(slog.NewTextHandler(&logs, nil))
		m, err := meter.New(newClient(t, 200, test.body), test.cfg, usage.Config{})
		if err != nil {
			t.Fatal(err)
		}
		c := usage.Charge{ID: "u:1", Ref: trace}
		if test.since > 0 {
			c.UnknownAt = time.Now().Add(-test.since)
		}
		if got, err := m.Read(t.Context(), c); err != nil || got != test.want {
			t.Errorf("%s: %+v, %v; want %+v", name, got, err, test.want)
		}
		if final := test.want.Status == usage.Final; strings.Contains(logs.String(), "level=WARN") != final || strings.Contains(logs.String(), "known=0.0081") != final {
			t.Errorf("%s: logged %q", name, &logs)
		}
	}
}

// That a charge has no request is logged once, not each time it is asked.
func TestAbsentIsLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	m, err := meter.New(newClient(t, 404, `{"details":[{"reason":"WEIR_TRACE_NOT_FOUND"}]}`),
		meter.Config{Price: meter.RoundUp(1), Logger: slog.New(slog.NewTextHandler(&logs, nil))}, usage.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{{}, time.Now(), time.Now()} {
		if got, err := m.Read(t.Context(), usage.Charge{ID: "u:1", Ref: trace, AbsentAt: at}); err != nil || got.Status != usage.Absent {
			t.Errorf("%+v, %v", got, err)
		}
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Errorf("logged %d times: %s", n, &logs)
	}
}
