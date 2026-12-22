package signin

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"
	"uuid"
)

func TestPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p Pending
		owner, other, provider := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
		add := func(state string, owner uuid.UUID) {
			t.Helper()
			if !p.Add(state, Attempt{Owner: owner, Provider: provider, Verifier: "v-" + state, Expires: time.Now().Add(time.Minute)}) {
				t.Fatalf("%s refused", state)
			}
		}
		add("a", owner)
		add("b", other)

		// Neither someone else nor another provider's page takes an attempt,
		// and trying leaves it in place.
		if _, ok := p.Take("a", other, provider); ok {
			t.Error("another owner took the attempt")
		}
		if _, ok := p.Take("a", owner, other); ok {
			t.Error("another provider took the attempt")
		}
		if a, ok := p.Take("a", owner, provider); !ok || a.Verifier != "v-a" {
			t.Errorf("own attempt %+v %v", a, ok)
		}
		if _, ok := p.Take("a", owner, provider); ok {
			t.Error("an attempt was taken twice")
		}

		// A second attempt replaces the first of the same owner only.
		add("c", owner)
		add("d", owner)
		if _, ok := p.Take("c", owner, provider); ok {
			t.Error("a replaced attempt is still taken")
		}
		if _, ok := p.Take("b", other, provider); !ok {
			t.Error("another owner's attempt was replaced")
		}

		time.Sleep(time.Minute)
		if _, ok := p.Take("d", owner, provider); ok {
			t.Error("an expired attempt was taken")
		}
	})
}

func TestPendingIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p Pending
		add := func(i int) bool {
			return p.Add(strconv.Itoa(i), Attempt{Owner: uuid.NewV7(), Expires: time.Now().Add(time.Minute)})
		}
		for i := range maxPending {
			if !add(i) {
				t.Fatalf("attempt %d refused", i)
			}
		}
		if add(maxPending) {
			t.Error("no bound")
		}
		time.Sleep(time.Minute)
		if !add(maxPending) {
			t.Error("expired attempts still count")
		}
	})
}
