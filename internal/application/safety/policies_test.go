package safety

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/safety"
)

// world keeps policies and the audit log in memory.
type world struct {
	policies map[uuid.UUID]safety.Policy
	audit    []audit.Entry
	fail     error
}

func (w *world) SafetyPolicy(_ context.Context, id uuid.UUID) (safety.Policy, error) {
	if p, ok := w.policies[id]; ok {
		return p, nil
	}
	return safety.Policy{}, domain.ErrNotFound
}

func (w *world) SafetyPolicyByName(_ context.Context, name string) (safety.Policy, error) {
	for _, p := range w.policies {
		if p.Name == name {
			return p, nil
		}
	}
	return safety.Policy{}, domain.ErrNotFound
}

func (w *world) SafetyPoliciesPage(context.Context, page.Query) (page.Page[safety.Policy], error) {
	var out page.Page[safety.Policy]
	for _, p := range w.policies {
		out.Items = append(out.Items, p)
	}
	return out, nil
}

func (w *world) CreateSafetyPolicy(_ context.Context, p *safety.Policy) error {
	p.ID = uuid.NewV7()
	w.policies[p.ID] = *p
	return w.fail
}

func (w *world) UpdateSafetyPolicy(_ context.Context, p *safety.Policy) error {
	w.policies[p.ID] = *p
	return w.fail
}

func (w *world) DeleteSafetyPolicy(_ context.Context, id uuid.UUID) error {
	if w.fail != nil {
		return w.fail
	}
	delete(w.policies, id)
	return nil
}

func (w *world) Audit(_ context.Context, e audit.Entry) error {
	w.audit = append(w.audit, e)
	return nil
}
func (w *world) Notify(context.Context) error                                 { return nil }
func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

type patch string

func (p patch) Fields() (map[string]bool, error) {
	var m map[string]any
	err := json.Unmarshal([]byte(p), &m)
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out, err
}
func (p patch) Apply(v any) error { return json.Unmarshal([]byte(p), v) }

func TestPolicies(t *testing.T) {
	w := &world{policies: map[uuid.UUID]safety.Policy{}}
	s := &Policies{Repo: w, Changes: &changes.Service{Store: w}}
	ctx, by := t.Context(), access.Actor{Member: uuid.NewV7(), Admin: true}
	in := safety.Policy{Name: "p", CheckRequest: true, Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionMask},
		WordLists: []safety.WordList{{Name: "l", Action: safety.ActionBlock, Words: []string{"heron", "crane"}}}}
	p, err := s.Create(ctx, by, in)
	if err != nil {
		t.Fatal(err)
	}
	bad := in
	bad.Moderation = safety.ActionBlock
	if _, err := s.Create(ctx, by, bad); err == nil {
		t.Error("moderation without an endpoint")
	}
	if _, err := s.Create(ctx, by, safety.Policy{}); err == nil {
		t.Error("policy without a name")
	}
	if _, err := s.Update(ctx, by, "p", nil); err == nil {
		t.Error("no patch")
	}
	for _, body := range []patch{`{"moderation":"log"}`, `{"name":7}`, `{`, `{"detectors":{"iris":"log"}}`} {
		if _, err := s.Update(ctx, by, "p", body); err == nil {
			t.Errorf("%s accepted", body)
		}
	}
	// A patch replaces the lists it sets and keeps the identity.
	got, err := s.Update(ctx, by, p.ID.String(), patch(fmt.Sprintf(`{"id":%q,"word_lists":[{"name":"m","action":"log","words":["owl"]}],"detectors":{"phone":"log"},"disabled":true}`, uuid.NewV7())))
	if err != nil || got.ID != p.ID || len(got.WordLists) != 1 || got.WordLists[0].Name != "m" || len(got.Detectors) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	// A disabled policy can be tried.
	res, err := s.Test(ctx, "p", "an owl, +86 138 0013 8000")
	if err != nil || res.Blocked || len(res.Findings) != 2 || res.Text != "an owl, +86 138 0013 8000" {
		t.Errorf("%+v %v", res, err)
	}
	if res, _ := s.Test(ctx, "p", "nothing"); res.Findings == nil {
		t.Error("findings are null")
	}
	if _, err := s.Test(ctx, "q", "x"); err == nil {
		t.Error("unknown policy tried")
	}
	if list, err := s.List(ctx, page.Query{}); err != nil || len(list.Items) != 1 {
		t.Errorf("%v %v", list, err)
	}
	w.fail = domain.ErrConflict
	if _, err := s.Create(ctx, by, in); err == nil {
		t.Error("failed create")
	}
	if _, err := s.Update(ctx, by, "p", patch(`{}`)); err == nil {
		t.Error("failed update")
	}
	if err := s.Delete(ctx, by, "p"); err == nil {
		t.Error("failed delete")
	}
	w.fail = nil
	if err := s.Delete(ctx, by, "nope"); err == nil {
		t.Error("deleted nothing")
	}
	if err := s.Delete(ctx, by, p.ID.String()); err != nil {
		t.Error(err)
	}
	if len(w.audit) != 3 {
		t.Errorf("audited %d changes", len(w.audit))
	}
	for _, e := range w.audit {
		if text := fmt.Sprintf("%+v", e); strings.Contains(text, "heron") || strings.Contains(text, "owl") {
			t.Errorf("words in the audit log: %s", text)
		}
	}
}
