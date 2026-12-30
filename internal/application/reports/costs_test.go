package reports_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/usage"
)

// What weir answers is what weir/sdk, a module that does not see this one,
// reads in its own tests.
func TestCostsAsTheSDKReadsThem(t *testing.T) {
	id := uuid.MustParse("0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f")
	at := time.Date(2026, 12, 24, 3, 4, 5, 123456000, time.UTC)
	costs := reports.Costs{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Status: usage.CostEstimated, Settled: true, Cost: 8_100_019, WithheldCost: 19, CostMayBeLow: true, RequestCount: 2,
		Requests: []reports.RequestCost{
			{ID: id, CreatedAt: at, RequestID: "req-1", Route: "sonnet", Status: 499, ErrorKind: "canceled", CostStatus: usage.CostEstimated, Cost: 8_100_000, CostMayBeLow: true,
				InputTokens: 700, CacheReadTokens: 1, CacheWrite: 2, OutputTokens: 400, DurationMillis: 1830, ProjectID: &id, MemberID: &id, KeyID: "key-1", Session: "s-1"},
			{ID: id, CreatedAt: at, RequestID: "req-2", Route: "sonnet", Status: 503, ErrorKind: "usage_unavailable", CostStatus: usage.CostExact, Cost: 19},
		}}
	got, err := json.Marshal(costs, jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	const file = "../../../sdk/go/testdata/costs.json"
	if want, err := os.ReadFile(file); err != nil || string(got)+"\n" != string(want) {
		t.Errorf("%s is not what weir answers, %v:\n%s", file, err, got)
	}
}
