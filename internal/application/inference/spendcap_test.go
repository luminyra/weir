package inference

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/resil"
	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// fakeSpend answers a fixed spending per credential label, in the first
// bucket.
type fakeSpend struct {
	spent map[string]toll.Amount
	asked int
}

func (f *fakeSpend) CredentialSpend(_ context.Context, provider, credential string, _ time.Time, _ time.Duration, n int) ([]toll.Amount, error) {
	f.asked++
	out := make([]toll.Amount, n)
	out[0] = f.spent[provider+"/"+credential]
	return out, nil
}

func TestRated(t *testing.T) {
	if Rated(1000, nil) != 1000 || Rated(1000, &upstream.Credential{}) != 1000 {
		t.Error("no rate")
	}
	if got := Rated(1001, &upstream.Credential{PriceRate: "0.5"}); got != 501 {
		t.Errorf("half %d", got)
	}
	if got := Rated(10*toll.Dollar, &upstream.Credential{PriceRate: "1.2"}); got != 12*toll.Dollar {
		t.Errorf("1.2 %d", got)
	}
}

func TestSpendCapRests(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	capped := upstream.Credential{ID: uuid.NewV7(), Label: "a", SpendCap: &upstream.SpendCap{Amount: "5", Window: "day"}}
	free := upstream.Credential{ID: uuid.NewV7(), Label: "b"}
	p := upstream.Provider{Name: "p", Credentials: []upstream.Credential{capped, free}}
	st := &State{upstreams: map[string]*Upstream{"p": {Provider: p, Pool: p.Credentials}}}
	r, err := NewRouter(st, RouterOptions{Now: clock, Outlier: resil.OutlierConfig[string]{}})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSpend{spent: map[string]toll.Amount{"p/a": 4 * toll.Dollar}}
	var alerts []string
	caps := r.NewSpendCaps(SpendCapOptions{Reader: f, Capped: func(_ context.Context, prov, cred string, spent, max toll.Amount, window string, until time.Time) {
		alerts = append(alerts, prov+"/"+cred+" "+spent.String()+" "+until.Format(time.RFC3339))
	}})
	caps.Round(t.Context())
	if f.asked != 1 {
		t.Fatalf("summed %d credentials, want only the capped one", f.asked)
	}
	cands := Credentials(st.upstreams["p"], routing.Target{Provider: "p", Model: "m"}, upstream.Endpoint{})
	if ok, _, _ := r.Health().Available(cands[0]); !ok {
		t.Fatal("under its cap")
	}
	if spent, until, ok := r.SpendStatus(capped); !ok || spent != 4*toll.Dollar || !until.IsZero() {
		t.Errorf("status %v %v %v", spent, until, ok)
	}
	// This instance counts what it served at once.
	r.AddSpend("P", "a", now, toll.Dollar)
	ok, until, rl, reason := r.Health().availability(cands[0])
	tomorrow := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if ok || reason != "credential_spend_cap" || !rl || !until.Equal(tomorrow) {
		t.Errorf("at its cap: %v %v %v %q", ok, until, rl, reason)
	}
	if ok, _, _ := r.Health().Available(cands[1]); !ok {
		t.Error("the other credential rests")
	}
	var skipped []string
	got, ok, _ := r.Health().PickObserved(cands, routing.StrategyPriority, map[string]bool{}, "", "", func(int) int { return 0 }, nil,
		func(c Candidate, why string) { skipped = append(skipped, c.Label()+":"+why) })
	if !ok || got.Label() != "b" || len(skipped) != 1 || skipped[0] != "a:credential_spend_cap" {
		t.Errorf("pick %v %v %v", got.Label(), ok, skipped)
	}
	// Only the sum that first finds it capped alerts; a sum agrees with
	// what was added.
	f.spent["p/a"] = 5 * toll.Dollar
	caps.Round(t.Context())
	caps.Round(t.Context())
	if len(alerts) != 1 || alerts[0] != "p/a 5.00 2026-12-20T00:00:00Z" {
		t.Errorf("alerts %v", alerts)
	}
	// The window renews.
	now = tomorrow.Add(time.Minute)
	if ok, _, _ := r.Health().Available(cands[0]); !ok {
		t.Error("still capped in a new window")
	}
	f.spent["p/a"] = 0
	caps.Round(t.Context())
	if spent, until, ok := r.SpendStatus(capped); !ok || spent != 0 || !until.IsZero() {
		t.Errorf("renewed %v %v %v", spent, until, ok)
	}
	// A cap removed is forgotten.
	p.Credentials[0].SpendCap = nil
	r.Apply(&State{upstreams: map[string]*Upstream{"p": {Provider: p, Pool: p.Credentials}}})
	caps.Round(t.Context())
	if len(r.health.spends.m) != 0 {
		t.Error("kept the spending of an uncapped credential")
	}
}

// lagSpend answers what the usage log holds, which lags what the
// instance served, and runs during, before it answers.
type lagSpend struct {
	spent  toll.Amount
	during func()
}

func (f *lagSpend) CredentialSpend(_ context.Context, _, _ string, _ time.Time, _ time.Duration, n int) ([]toll.Amount, error) {
	if f.during != nil {
		f.during()
	}
	out := make([]toll.Amount, n)
	out[n-1] = f.spent
	return out, nil
}

func TestSpendCapKeepsLocalSpend(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 30, 0, time.UTC)
	capped := upstream.Credential{ID: uuid.NewV7(), Label: "a", SpendCap: &upstream.SpendCap{Amount: "5", Window: "1h"}}
	p := upstream.Provider{Name: "p", Credentials: []upstream.Credential{capped}}
	st := &State{upstreams: map[string]*Upstream{"p": {Provider: p, Pool: p.Credentials}}}
	r, err := NewRouter(st, RouterOptions{Now: func() time.Time { return now }, Outlier: resil.OutlierConfig[string]{}})
	if err != nil {
		t.Fatal(err)
	}
	f := &lagSpend{spent: toll.Dollar}
	caps := r.NewSpendCaps(SpendCapOptions{Reader: f})
	caps.Round(t.Context())
	// Spent here, not yet written to the usage log.
	r.AddSpend("p", "a", now, 3*toll.Dollar)
	// Spent while the next sum runs.
	f.during = func() { r.AddSpend("p", "a", now, toll.Dollar) }
	caps.Round(t.Context())
	if spent, _, _ := r.SpendStatus(capped); spent != 5*toll.Dollar {
		t.Fatalf("spent %v after a lagging sum, want 5.00", spent)
	}
	// Once the log has more than was counted here, the log wins; a rolling
	// window that moved on keeps the buckets it still covers.
	f.during = nil
	f.spent = 6 * toll.Dollar
	caps.Round(t.Context())
	if spent, _, _ := r.SpendStatus(capped); spent != 6*toll.Dollar {
		t.Fatalf("spent %v, want the log's 6.00", spent)
	}
	now = now.Add(5 * time.Minute)
	f.spent = 0
	caps.Round(t.Context())
	if spent, _, _ := r.SpendStatus(capped); spent != 6*toll.Dollar {
		t.Fatalf("spent %v after the window moved one bucket, want 6.00", spent)
	}
}
