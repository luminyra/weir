package apps

import (
	"context"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

type memory struct {
	Reader
	current app.Application
	commits int
}

func (m *memory) Application(context.Context, string) (app.Application, error) { return m.current, nil }
func (m *memory) Commit(_ context.Context, _ access.Actor, _ string, a *app.Application) error {
	m.current = *a
	m.commits++
	return nil
}

func TestGrantsAndLink(t *testing.T) {
	r := &memory{}
	c := Commands{Repository: r}
	actor := access.Actor{Application: uuid.NewV7()}
	name := "tool"
	a, err := c.Save(t.Context(), actor, "", Change{Name: &name})
	if err != nil || a.Allows("chat") {
		t.Fatal(a, err)
	}
	issuer, id := "https://ward.example", "tool"
	change := Change{WardIssuer: &issuer, WardAppID: &id, Allowed: &[]string{"fast", "team/long"}}
	if _, err := c.Save(t.Context(), actor, name, change); err == nil || r.commits != 1 {
		t.Fatal("unverified link committed")
	}
	c.TrustedWard = func(i, s string) bool { return i == issuer && s == id }
	b, err := c.Save(t.Context(), actor, name, change)
	if err != nil || b.ID != a.ID || !b.Allows("FAST") || !b.Allows("team/long") || b.Allows("long") {
		t.Fatal(b, err)
	}
	actor.Application = b.ID
	disabled := true
	if _, err := c.Save(t.Context(), actor, name, Change{Disabled: &disabled}); err == nil {
		t.Fatal("disabled caller")
	}
}
