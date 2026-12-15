package changes

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

type memory struct {
	entries  []audit.Entry
	notified int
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
