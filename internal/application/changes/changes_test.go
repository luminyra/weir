package changes

import (
	"context"
	"errors"
	"log/slog"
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
	// A request that went away still spreads its committed change.
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	s.Reload = func(ctx context.Context) error { return ctx.Err() }
	if err := s.Spread(gone); err != nil {
		t.Errorf("spread after the caller left: %v", err)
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
	cmd := writ.NewCommand("test.Rename", h, AdminOnly(), writ.Validate(), s.Commit())
	ctx := t.Context()
	admin := access.Actor{Member: uuid.NewV7(), Key: "k1", Admin: true}

	if _, err := cmd.Handle(ctx, rename{By: access.Actor{}, Name: "x"}); !errors.Is(err, writ.ErrForbidden) {
		t.Errorf("not an admin %v", err)
	}
	_, err := cmd.Handle(ctx, rename{By: admin})
	var fe *domain.FieldError
	if !errors.As(err, &fe) || err.Error() != "name: must not be empty" || m.txs != 0 {
		t.Errorf("invalid %v, txs %d", err, m.txs)
	}
	if !Refused(err) {
		t.Errorf("not refused %v", err)
	}

	if got, err := cmd.Handle(ctx, rename{By: admin, Name: "web"}); err != nil || got != "web" {
		t.Fatalf("rename %q %v", got, err)
	}
	if len(m.entries) != 1 || m.entries[0].ResourceID != "p1" || m.entries[0].ActorKeyID != "k1" || m.notified != 1 || reloads != 1 {
		t.Errorf("entries %+v, notified %d, reloads %d", m.entries, m.notified, reloads)
	}

	// A failed audit entry fails the command, which spreads nothing.
	m.fail = errors.New("down")
	if _, err := cmd.Handle(ctx, rename{By: admin, Name: "web"}); err != m.fail || m.notified != 1 {
		t.Errorf("audit failure %v, notified %d", err, m.notified)
	}
	m.fail = nil
	// A failed handler audits nothing.
	fail = domain.ErrNotFound
	_, err = cmd.Handle(ctx, rename{By: admin, Name: "web"})
	if !errors.Is(err, domain.ErrNotFound) || len(m.entries) != 2 {
		t.Errorf("handler failure %v, entries %d", err, len(m.entries))
	}
	fail = domain.ErrConflict
	if _, err := cmd.Handle(ctx, rename{By: admin, Name: "web"}); !errors.Is(err, domain.ErrConflict) {
		t.Error(err)
	}
	fail = errors.New("boom")
	if _, err := cmd.Handle(ctx, rename{By: admin, Name: "web"}); err != fail {
		t.Error(err)
	}
}

func TestLayers(t *testing.T) {
	m := &memory{}
	s := &Service{Store: m}
	var order []string
	outer := writ.Middleware(func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		order = append(order, "outer")
		return next(ctx)
	})
	after := writ.After(func(context.Context, writ.Call) { order = append(order, "after") })
	h := writ.Func[rename, string](func(ctx context.Context, in rename) (string, error) {
		order = append(order, "handler")
		Raise(ctx, in.By, "update", "project", "p1", nil)
		return in.Name, nil
	})
	admin := writ.NewCommand("test.Admin", h, Layers([]writ.Layer{outer}, s.Commit(), true, after)...)
	open := writ.NewCommand("test.Open", h, Layers(nil, s.Commit(), false)...)
	ctx := t.Context()

	if _, err := admin.Handle(ctx, rename{Name: "x"}); !errors.Is(err, writ.ErrForbidden) || len(order) != 1 {
		t.Errorf("not an admin %v, order %v", err, order)
	}
	if _, err := open.Handle(ctx, rename{}); !errors.Is(err, domain.ErrInvalid) || m.txs != 0 {
		t.Errorf("invalid %v, txs %d", err, m.txs)
	}
	order = nil
	if _, err := admin.Handle(ctx, rename{By: access.Actor{Admin: true}, Name: "x"}); err != nil {
		t.Fatal(err)
	}
	// After runs once the change committed and spread.
	if len(order) != 3 || order[0] != "outer" || order[1] != "handler" || order[2] != "after" || m.notified != 1 {
		t.Errorf("order %v, notified %d", order, m.notified)
	}
	if _, err := open.Handle(ctx, rename{Name: "y"}); err != nil || len(m.entries) != 2 {
		t.Errorf("open %v, entries %d", err, len(m.entries))
	}
	// A failed change skips After.
	m.fail = errors.New("down")
	order = nil
	if _, err := admin.Handle(ctx, rename{By: access.Actor{Admin: true}, Name: "x"}); err != m.fail || len(order) != 2 {
		t.Errorf("failed %v, order %v", err, order)
	}
}

func TestRefused(t *testing.T) {
	for _, err := range []error{domain.ErrNotFound, domain.ErrConflict, domain.Invalid("name", "bad"), domain.Violation("no")} {
		if !Refused(err) {
			t.Errorf("%v is not refused", err)
		}
	}
	if Refused(errors.New("down")) || Refused(nil) {
		t.Error("a failure is refused")
	}
	// writ.Log logs refusals at info level and failures at error level.
	var levels []slog.Level
	logger := slog.New(levelRecorder{&levels})
	h := writ.Func[rename, string](func(_ context.Context, in rename) (string, error) {
		if in.Name == "gone" {
			return "", domain.ErrNotFound
		}
		return "", errors.New("down")
	})
	cmd := writ.NewCommand("test.Log", h, writ.Log(logger, writ.RefusedWhen(Refused)))
	_, _ = cmd.Handle(t.Context(), rename{Name: "gone"})
	_, _ = cmd.Handle(t.Context(), rename{Name: "x"})
	if len(levels) != 2 || levels[0] != slog.LevelInfo || levels[1] != slog.LevelError {
		t.Errorf("levels %v", levels)
	}
}

// levelRecorder is a slog handler that keeps the level of each record.
type levelRecorder struct{ levels *[]slog.Level }

func (r levelRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r levelRecorder) Handle(_ context.Context, rec slog.Record) error {
	*r.levels = append(*r.levels, rec.Level)
	return nil
}
func (r levelRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r levelRecorder) WithGroup(string) slog.Handler      { return r }
