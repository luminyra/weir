package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/safety"
)

type safetyPolicyPO struct {
	ID            uuid.UUID                           `db:"id,pk"`
	Name          string                              `db:"name"`
	Description   string                              `db:"description"`
	Disabled      bool                                `db:"disabled"`
	CheckRequest  bool                                `db:"check_request"`
	CheckResponse bool                                `db:"check_response"`
	WordLists     cask.JSON[[]safety.WordList]        `db:"word_lists"`
	Detectors     cask.JSON[map[string]safety.Action] `db:"detectors"`
	Moderation    string                              `db:"moderation"`
	CreatedAt     time.Time                           `db:"created_at"`
	UpdatedAt     time.Time                           `db:"updated_at"`
}

func (po safetyPolicyPO) domain() safety.Policy {
	return safety.Policy{ID: po.ID, Name: po.Name, Description: po.Description, Disabled: po.Disabled, CheckRequest: po.CheckRequest,
		CheckResponse: po.CheckResponse, WordLists: po.WordLists.V, Detectors: po.Detectors.V, Moderation: safety.Action(po.Moderation),
		CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

func safetyPolicyRow(p *safety.Policy) safetyPolicyPO {
	if p.WordLists == nil {
		p.WordLists = []safety.WordList{}
	}
	if p.Detectors == nil {
		p.Detectors = map[string]safety.Action{}
	}
	return safetyPolicyPO{ID: p.ID, Name: p.Name, Description: p.Description, Disabled: p.Disabled, CheckRequest: p.CheckRequest,
		CheckResponse: p.CheckResponse, WordLists: cask.JSON[[]safety.WordList]{V: p.WordLists}, Detectors: cask.JSON[map[string]safety.Action]{V: p.Detectors},
		Moderation: string(p.Moderation), CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

// SafetyPolicies lists the content policies by name.
func (s *Store) SafetyPolicies(ctx context.Context) ([]safety.Policy, error) {
	rows, err := s.db.List[safetyPolicyPO](ctx, "SELECT * FROM safety_policies ORDER BY lower(name)")
	return mapRows(rows, safetyPolicyPO.domain), err
}

// SafetyPoliciesPage lists content policies by name.
func (s *Store) SafetyPoliciesPage(ctx context.Context, q page.Query) (page.Page[safety.Policy], error) {
	return findPage(ctx, s.safety, nil, "name", q, plain(safetyPolicyPO.domain))
}

// SafetyPolicy returns a content policy by ID.
func (s *Store) SafetyPolicy(ctx context.Context, id uuid.UUID) (safety.Policy, error) {
	po, err := s.safety.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// SafetyPolicyByName returns a content policy by name, ignoring case.
func (s *Store) SafetyPolicyByName(ctx context.Context, name string) (safety.Policy, error) {
	po, err := s.db.Get[safetyPolicyPO](ctx, "SELECT * FROM safety_policies WHERE lower(name) = lower(@name)", cask.Args{"name": name})
	return po.domain(), mapErr(err)
}

// CreateSafetyPolicy inserts p, setting its ID and times.
func (s *Store) CreateSafetyPolicy(ctx context.Context, p *safety.Policy) error {
	p.ID = uuid.NewV7()
	p.CreatedAt = s.stamp()
	p.UpdatedAt = p.CreatedAt
	po := safetyPolicyRow(p)
	return mapErr(s.safety.Insert(ctx, &po))
}

// UpdateSafetyPolicy writes p.
func (s *Store) UpdateSafetyPolicy(ctx context.Context, p *safety.Policy) error {
	p.UpdatedAt = s.stamp()
	po := safetyPolicyRow(p)
	return mapErr(s.safety.Update(ctx, &po, &po.Name, &po.Description, &po.Disabled, &po.CheckRequest, &po.CheckResponse,
		&po.WordLists, &po.Detectors, &po.Moderation, &po.UpdatedAt))
}

// DeleteSafetyPolicy deletes a content policy that nothing uses.
func (s *Store) DeleteSafetyPolicy(ctx context.Context, id uuid.UUID) error {
	err := s.safety.Delete(ctx, id)
	if isForeignKey(err) {
		return domain.Violation("applications or routes use the policy; take it off them first")
	}
	return mapErr(err)
}

// policyErr names the policy of an application or a route that does not
// exist.
func policyErr(err error) error {
	if isForeignKey(err) {
		return domain.Invalid("safety_policy", "no content policy has this ID")
	}
	return mapErr(err)
}
