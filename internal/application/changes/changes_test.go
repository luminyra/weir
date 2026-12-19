package changes

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

type memory struct {
	entries  []audit.Entry
	notified int
	txs      int
	fail     error
}

func (m *memory) Audit(_ context.Context, e audit.Entry) error {
	m.entries = append(m.entries, e)
	return m.fail
}

func (m *memory) Notify(context.Context) error {
	m.notified++
	return m.fail
}

func (m *memory) Tx(ctx context.Context, fn func(context.Context) error) error {
	m.txs++
	return fn(ctx)
}

func TestRecord(t *testing.T) {
	m := &memory{}
	reloads := 0
	s := &Service{Store: m, Reload: func(context.Context) error { reloads++; return nil }}
	actor := access.Actor{Member: uuid.NewV7(), Key: "k1"}
	s.Record(t.Context(), actor, "create", "member", "id", map[string]any{"name": "alice"})
	if len(m.entries) != 1 || m.notified != 1 || reloads != 1 {
		t.Fatalf("entries %d, notified %d, reloads %d", len(m.entries), m.notified, reloads)
	}
	e := m.entries[0]
	if e.ActorKeyID != "k1" || *e.ActorMemberID != actor.Member || e.Action != "create" || e.Resource != "member" || e.ResourceID != "id" {
		t.Errorf("entry %+v", e)
	}

	// Failures are logged; the reload still runs.
	m.fail = errors.New("down")
	s.Reload = func(context.Context) error { reloads++; return errors.New("bad") }
	s.Record(t.Context(), actor, "delete", "member", "id", nil)
	if reloads != 2 {
		t.Errorf("reloads %d", reloads)
	}
	if err := s.Spread(t.Context()); err == nil || reloads != 3 {
		t.Errorf("spread %v, reloads %d", err, reloads)
	}
	s.Reload = nil
	if err := s.Spread(t.Context()); err != nil {
		t.Error(err)
	}
}

type rename struct {
	Actor
	Name string
}

func (r rename) Validate() error { return domain.ValidateName("name", r.Name) }

func TestCommit(t *testing.T) {
	m := &memory{}
	reloads := 0
	s := &Service{Store: m, Reload: func(context.Context) error { reloads++; return nil }}
	var fail error
	h := writ.Func[rename, string](func(ctx context.Context, in rename) (string, error) {
		if fail != nil {
			return "", fail
		}
		Raise(ctx, in.By, "update", "project", "p1", map[string]any{"name": in.Name})
		return in.Name, nil
	})
	cmd := writ.NewCommand("test.Rename", h, Refusals(), AdminOnly(), writ.Validate(), s.Commit())
	ctx := t.Context()
	admin := access.Actor{Member: uuid.NewV7(), Key: "k1", Admin: true}

	if _, err := cmd.Handle(ctx, rename{Actor: Actor{By: access.Actor{}}, Name: "x"}); !errors.Is(err, writ.ErrForbidden) {
		t.Errorf("not an admin %v", err)
	}
	_, err := cmd.Handle(ctx, rename{Actor: Actor{By: admin}})
	var fe *domain.FieldError
	if !errors.As(err, &fe) || err.Error() != "name: must not be empty" || m.txs != 0 {
		t.Errorf("invalid %v, txs %d", err, m.txs)
	}
	if st, ok := err.(interface{ HTTPStatus() int }); !ok || st.HTTPStatus() != 400 {
		t.Errorf("refusal status %v", err)
	}

	if got, err := cmd.Handle(ctx, rename{Actor: Actor{By: admin}, Name: "web"}); err != nil || got != "web" {
		t.Fatalf("rename %q %v", got, err)
	}
	if len(m.entries) != 1 || m.entries[0].ResourceID != "p1" || m.entries[0].ActorKeyID != "k1" || m.notified != 1 || reloads != 1 {
		t.Errorf("entries %+v, notified %d, reloads %d", m.entries, m.notified, reloads)
	}

	// A failed audit entry fails the command, which spreads nothing.
	m.fail = errors.New("down")
	if _, err := cmd.Handle(ctx, rename{Actor: Actor{By: admin}, Name: "web"}); err != m.fail || m.notified != 1 {
		t.Errorf("audit failure %v, notified %d", err, m.notified)
	}
	m.fail = nil
	// A failed handler audits nothing.
	fail = domain.ErrNotFound
	_, err = cmd.Handle(ctx, rename{Actor: Actor{By: admin}, Name: "web"})
	if !errors.Is(err, domain.ErrNotFound) || len(m.entries) != 2 {
		t.Errorf("handler failure %v, entries %d", err, len(m.entries))
	}
	fail = domain.ErrConflict
	if _, err := cmd.Handle(ctx, rename{Actor: Actor{By: admin}, Name: "web"}); !errors.Is(err, domain.ErrConflict) {
		t.Error(err)
	}
	fail = errors.New("boom")
	if _, err := cmd.Handle(ctx, rename{Actor: Actor{By: admin}, Name: "web"}); err != fail {
		t.Error(err)
	}
}
