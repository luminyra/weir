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

	"github.com/luminyra/till/sdk/usage"
	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk"
	"github.com/luminyra/weir/sdk/meter"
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
	for i := 0; i < len(kindCost); i += 2 {
		list = append(list, fmt.Sprintf(`{"id":"r%d","cost_status":%q,"error_kind":%q,"cost":%q}`, i, status, kindCost[i], kindCost[i+1]))
	}
	return fmt.Sprintf(`{"trace_id":%q,"status":%q,"settled":%t,"cost":%q,"request_count":%d,"requests":[%s]}`,
		trace, status, status == "exact" || status == "estimated", total, count, strings.Join(list, ","))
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
		"a long trace":     {200, costs("exact", 101, "0.0081", "", "0.0001"), meter.Config{}, final(8100), nil, "requests=101"},
		"under way":        {200, costs("pending", 1, "0", "", "0"), meter.Config{}, usage.Reading{Status: usage.Pending}, nil, ""},
		"unknown":          {200, costs("unknown", 1, "0.5", "", "0.5"), meter.Config{}, usage.Reading{Status: usage.Unknown}, nil, ""},
		"no record":        {404, none, meter.Config{}, usage.Reading{Status: usage.Absent}, nil, ""},
		"not weir":         {404, `{}`, meter.Config{}, usage.Reading{}, weir.ErrUnexpected, ""},
		"no role":          {403, `{}`, meter.Config{}, usage.Reading{}, weir.ErrForbidden, ""},
		"refused":          {400, `{}`, meter.Config{}, usage.Reading{Status: usage.Unknown}, nil, "level=ERROR"},
	} {
		var logs bytes.Buffer
		test.cfg.Price, test.cfg.Logger = meter.RoundUp(toll.Micro), slog.New(slog.NewTextHandler(&logs, nil))
		m, err := meter.New(newClient(t, test.status, test.body), test.cfg)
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
	m, err := meter.New(newClient(t, 500, ""), meter.Config{Price: meter.RoundUp(toll.Cent), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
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
		Price: func(usage.Charge, toll.Amount) (int64, error) { return 7, bad }})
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
	if _, err := meter.New(nil, meter.Config{Price: meter.RoundUp(toll.Cent)}); err == nil {
		t.Error("no client")
	}
	if _, err := meter.New(newClient(t, 200, ""), meter.Config{}); err == nil {
		t.Error("no price")
	}
}
