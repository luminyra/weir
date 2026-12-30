package meter_test

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"strings"

	till "github.com/luminyra/till/sdk/go"
	"github.com/luminyra/till/sdk/go/usage"
	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
	"github.com/luminyra/weir/sdk/go/meter"
)

func Example() {
	var (
		db      *sql.DB          // your database, with usage.Schema applied
		machine weir.TokenSource // ward.NewMachineTokens, of a machine with the role weir.usage.read
	)
	credit, err := till.Dial(till.ClientConfig{Address: "till.internal:9090", Key: "till_sk_..."})
	if err != nil {
		log.Print(err)
		return
	}
	costs, err := weir.New(weir.ClientConfig{URL: "https://models.example.com", Tokens: machine})
	if err != nil {
		log.Print(err)
		return
	}
	var cfg usage.Config // the defaults
	m, err := meter.New(costs, meter.Config{Price: meter.RoundUp(toll.Cent)}, cfg)
	if err != nil {
		log.Print(err)
		return
	}
	charges, err := usage.New(credit.Credits, m, usage.NewPostgres(db), cfg)
	if err != nil {
		log.Print(err)
		return
	}
	ctx := context.Background()
	go charges.Run(ctx) // for as long as the app runs
	models := &http.Client{Transport: &weir.Transport{}}

	// For each request of a customer:
	trace := weir.NewTrace()
	c, err := charges.Hold(ctx, usage.Request{ID: "user-42:req-7", Customer: "user-42", Currency: "USD", Max: 50, Ref: trace.ID()})
	if err != nil {
		log.Print(err) // usage.ErrNoCredit: top up first
		return
	}
	defer func() {
		c.Ref = trace.ID() // as weir recorded it
		charges.Done(ctx, c)
	}()
	calling, cancel := context.WithDeadline(weir.WithTrace(ctx, trace), c.EndsAt)
	defer cancel()
	r, _ := http.NewRequestWithContext(calling, "POST", "https://models.example.com/v1/chat/completions", strings.NewReader(`{}`))
	resp, err := models.Do(r) // or through a vendor's SDK that has models as its HTTP client
	if err != nil {
		log.Print(err)
		return
	}
	defer resp.Body.Close()
}
