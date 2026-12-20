package apps

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
)

type memory struct {
	Reader
	current app.Application
	commits int
}

func (m *memory) Application(context.Context, string) (app.Application, error) { return m.current, nil }
func (m *memory) WriteApplication(_ context.Context, _ string, a *app.Application) error {
	m.commits++
	a.Revision = int64(m.commits)
	m.current = *a
	return nil
}

// audits keeps the audit entries of the commands, and counts their
// transactions and notifications.
type audits struct {
	entries  []audit.Entry
	txs      int
	notified int
	fail     error
}

func (a *audits) Audit(_ context.Context, e audit.Entry) error {
	if a.fail != nil {
		return a.fail
	}
	a.entries = append(a.entries, e)
	return nil
}

func (a *audits) Notify(context.Context) error {
	a.notified++
	return nil
}

func (a *audits) Tx(ctx context.Context, fn func(context.Context) error) error {
	a.txs++
	return fn(ctx)
}

func TestGrantsAndLink(t *testing.T) {
	r := &memory{}
	c := &Commands{Repository: r, Changes: &changes.Service{Store: &audits{}}}
	actor := access.Actor{Application: uuid.NewV7(), Admin: true}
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
	c.Wards = wards(func(i, s string) error {
		if i != issuer || s != "tool" {
			return domain.ErrInvalid
		}
		return nil
	})
	other := "other"
	if _, err := c.Save(t.Context(), actor, name, Change{WardIssuer: &issuer, WardAppID: &other}); !errors.Is(err, domain.ErrInvalid) || r.commits != 1 {
		t.Fatal("refused link committed", err)
	}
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

type wards func(issuer, id string) error

func (w wards) VerifyApp(_ context.Context, issuer, id string) error { return w(issuer, id) }

func TestApplicationCommands(t *testing.T) {
	r, log := &memory{}, &audits{}
	c := &Commands{Repository: r, Changes: &changes.Service{Store: log}}
	ctx := t.Context()
	name := "tool"
	if _, err := c.Save(ctx, access.Actor{}, "", Change{Name: &name}); !errors.Is(err, writ.ErrForbidden) || log.txs != 0 {
		t.Fatalf("not an admin %v, txs %d", err, log.txs)
	}
	admin := access.Actor{Member: uuid.NewV7(), Key: "k1", Admin: true}
	if _, err := c.Save(ctx, admin, "", Change{Name: &name, AllowedProviders: []byte(`"x"`)}); !errors.Is(err, domain.ErrInvalid) || log.txs != 0 {
		t.Fatalf("bad grants %v, txs %d", err, log.txs)
	}
	a, err := c.Save(ctx, admin, "", Change{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if len(log.entries) != 1 || log.entries[0].Action != "create" || log.entries[0].Resource != "application" ||
		log.entries[0].ResourceID != a.ID.String() || log.entries[0].ActorKeyID != "k1" || log.entries[0].Detail["revision"] != int64(1) || log.notified != 1 {
		t.Fatalf("audit %+v, notified %d", log.entries, log.notified)
	}
	// A failed audit entry fails the change.
	log.fail = errors.New("down")
	other := "other"
	if _, err := c.Save(ctx, admin, name, Change{Name: &other}); err != log.fail || log.notified != 1 {
		t.Errorf("audit failure %v, notified %d", err, log.notified)
	}
	log.fail = nil

	r.current = app.Application{ID: app.DefaultID, Name: "default", Allowed: []string{}, AllowedProviders: []string{"*"}}
	if err := c.Delete(ctx, admin, "default"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("delete default %v", err)
	}
	r.current = a
	if err := c.Delete(ctx, access.Actor{Admin: true, Application: a.ID}, name); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("delete own %v", err)
	}
	if err := c.Delete(ctx, admin, name); err != nil || log.entries[len(log.entries)-1].Action != "delete" {
		t.Errorf("delete %v %+v", err, log.entries)
	}
}
