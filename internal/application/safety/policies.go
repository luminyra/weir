package safety

import (
	"context"
	"sync"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/safety"
)

// Repository keeps content policies. *persistence.Store implements it.
type Repository interface {
	SafetyPolicy(ctx context.Context, id uuid.UUID) (safety.Policy, error)
	SafetyPolicyByName(ctx context.Context, name string) (safety.Policy, error)
	SafetyPoliciesPage(ctx context.Context, q page.Query) (page.Page[safety.Policy], error)
	CreateSafetyPolicy(ctx context.Context, p *safety.Policy) error
	UpdateSafetyPolicy(ctx context.Context, p *safety.Policy) error
	// DeleteSafetyPolicy refuses a policy that an application or a route
	// uses.
	DeleteSafetyPolicy(ctx context.Context, id uuid.UUID) error
}

// Changes commits changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
}

// Patch is a partial change from a request.
type Patch interface {
	// Fields reports the top-level fields the change sets.
	Fields() (map[string]bool, error)
	// Apply sets those fields on v.
	Apply(v any) error
}

// Policies runs the content policy use cases. Each change is a writ
// command in a file of its own (create_policy.go, ...), built once in the
// layers that package changes describes.
type Policies struct {
	Repo Repository
	// Moderation says that the configuration has a moderation endpoint;
	// without one no policy may ask for it.
	Moderation bool
	Changes    Changes
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  struct {
		create writ.Command[CreatePolicy, safety.Policy]
		update writ.Command[UpdatePolicy, safety.Policy]
		delete writ.Command[DeletePolicy, struct{}]
	}
}

func (s *Policies) commands() *Policies {
	s.once.Do(func() {
		layers := changes.Layers(s.Layers, s.Changes.Commit(), true)
		s.cmd.create = writ.NewCommand("safety.CreatePolicy", createPolicy{s}, layers...)
		s.cmd.update = writ.NewCommand("safety.UpdatePolicy", updatePolicy{s}, layers...)
		s.cmd.delete = writ.NewCommand("safety.DeletePolicy", deletePolicy{s}, layers...)
	})
	return s
}

// List lists policies by name.
func (s *Policies) List(ctx context.Context, q page.Query) (page.Page[safety.Policy], error) {
	return s.Repo.SafetyPoliciesPage(ctx, q)
}

// Get returns a policy by ID or name.
func (s *Policies) Get(ctx context.Context, ref string) (safety.Policy, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.SafetyPolicy(ctx, id)
	}
	return s.Repo.SafetyPolicyByName(ctx, ref)
}

// Create adds a policy.
func (s *Policies) Create(ctx context.Context, actor access.Actor, p safety.Policy) (safety.Policy, error) {
	return s.commands().cmd.create.Handle(ctx, CreatePolicy{By: actor, Policy: p})
}

// Update changes the policy ref names: word lists and detectors the patch
// sets are replaced.
func (s *Policies) Update(ctx context.Context, actor access.Actor, ref string, patch Patch) (safety.Policy, error) {
	return s.commands().cmd.update.Handle(ctx, UpdatePolicy{By: actor, Ref: ref, Patch: patch})
}

// Delete deletes the policy ref names, unless an application or a route
// uses it.
func (s *Policies) Delete(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().cmd.delete.Handle(ctx, DeletePolicy{By: actor, Ref: ref})
	return err
}

// TestResult is what a policy does with a text.
type TestResult struct {
	Blocked bool `json:"blocked"`
	// Text is the text as it would pass on, empty when it is blocked.
	Text     string           `json:"text"`
	Findings []safety.Finding `json:"findings"`
}

// Test runs the word lists and detectors of the policy ref names on a
// text, whether or not the policy is disabled. It neither calls the
// moderation endpoint nor records anything.
func (s *Policies) Test(ctx context.Context, ref, text string) (TestResult, error) {
	p, err := s.Get(ctx, ref)
	if err != nil {
		return TestResult{}, err
	}
	p.Disabled, p.CheckRequest = false, true
	e, err := Compile(p)
	if err != nil {
		return TestResult{}, err
	}
	g := NewGuard(safety.StageRequest, []*Engine{e})
	out, err := g.Text(text)
	res := TestResult{Blocked: err != nil, Text: out, Findings: g.Findings()}
	if res.Findings == nil {
		res.Findings = []safety.Finding{}
	}
	return res, nil
}

// check validates a policy as the gateway will use it.
func (s *Policies) check(p *safety.Policy) error {
	if p.Moderation != "" && !s.Moderation {
		return domain.Invalid("moderation", "is off: set safety.moderation in the configuration")
	}
	_, err := Compile(*p)
	return err
}

// detail is what the audit log keeps of a policy: no words.
func detail(p safety.Policy) map[string]any {
	lists := map[string]any{}
	for _, l := range p.WordLists {
		lists[l.Name] = map[string]any{"action": l.Action, "words": len(l.Words), "allow": len(l.Allow)}
	}
	return map[string]any{"name": p.Name, "disabled": p.Disabled, "check_request": p.CheckRequest, "check_response": p.CheckResponse,
		"word_lists": lists, "detectors": p.Detectors, "moderation": p.Moderation}
}
