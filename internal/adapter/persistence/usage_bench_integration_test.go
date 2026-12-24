//go:build integration

package persistence_test

import (
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
)

// BenchmarkInsertUsage writes full batches of the usage writer, the
// statement that bounds how many requests a second weir can log.
func BenchmarkInsertUsage(b *testing.B) {
	const batch = 500 // the default usage.batch
	member, application := uuid.NewV7(), uuid.NewV7()
	for name, fill := range map[string]func(*persistence.Usage, int){
		"plain": func(*persistence.Usage, int) {},
		"end users": func(u *persistence.Usage, n int) {
			u.EndUser = fmt.Sprintf("0193f2c4-7a10-7c3e-9d55-%012d", n*7919%20000)
		},
	} {
		b.Run(name, func(b *testing.B) {
			_, st := dbtest.Store(b)
			rows := make([]persistence.Usage, batch)
			n := 0
			for b.Loop() {
				for i := range rows {
					rows[i] = persistence.Usage{ID: uuid.NewV7(), CreatedAt: time.Now(), RequestID: "request", ApplicationID: &application, MemberID: &member,
						KeyID: "key", Session: fmt.Sprint("session-", n%5000), Route: "chat", Provider: "provider", Credential: "default", UpstreamModel: "model",
						Status: 200, Attempts: 1, InputTokens: 1200, OutputTokens: 300, Cost: 5_000_000, DurationMillis: 1500}
					fill(&rows[i], n)
					n++
				}
				if err := st.InsertUsage(b.Context(), rows); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(n)/b.Elapsed().Seconds(), "records/s")
		})
	}
}
