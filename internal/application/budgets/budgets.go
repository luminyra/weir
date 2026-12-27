// Package budgets manages spending limits: the budgets of keys, members,
// applications and projects, and what each has spent against them.
//
// Setting and deleting a budget are writ commands in files of their own
// (put_budget.go, delete_budget.go), built once in the layers that
// package changes describes, so that a budget and its audit entry commit
// in one transaction. Queries read the repository directly.
package budgets

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/spend"
)

// Service runs the budget use cases.
type Service struct {
	Repo      Repository
	Directory Directory
	// Tracker reads spending; nil when budgets are off.
	Tracker Tracker
	Changes Changes
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  struct {
		put    writ.Command[PutBudget, View]
		delete writ.Command[DeleteBudget, struct{}]
	}
}

func (s *Service) commands() *Service {
	s.once.Do(func() {
		layers := changes.Layers(s.Layers, s.Changes.Commit(), true)
		s.cmd.put = writ.NewCommand("budgets.PutBudget", putBudget{s}, layers...)
		s.cmd.delete = writ.NewCommand("budgets.DeleteBudget", deleteBudget{s}, layers...)
	})
	return s
}

// View is a budget with the spending in each window.
type View struct {
	Subject   string      `json:"subject"`
	Name      string      `json:"name,omitempty"`
	Limits    []LimitView `json:"limits"`
	UpdatedAt time.Time   `json:"updated_at,omitzero"`
}

// LimitView is a limit with its spending.
type LimitView struct {
	spend.Limit
	// Spent and Reserved are present when budgets are on.
	Spent    *toll.Amount `json:"spent,omitempty"`
	Reserved *toll.Amount `json:"reserved,omitempty"`
}

// Enabled reports whether budgets are enforced.
func (s *Service) Enabled() bool { return s.Tracker != nil }

// Subject resolves a subject reference, "kind:<id or name>", to the
// stored subject and its name.
func (s *Service) Subject(ctx context.Context, ref string) (string, string, error) {
	kind, id, ok := strings.Cut(ref, ":")
	if !ok || id == "" {
		return "", "", domain.Invalid("subject", `must be "key:<id>", "member:<id or name>", "application:<id or name>", "resources:<id or name>" or "project:<id or name>"`)
	}
	switch kind {
	case spend.SubjectApplication, spend.SubjectResources:
		a, err := s.Repo.Application(ctx, id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, a.ID.String()), a.Name, nil
	case spend.SubjectKey:
		k, err := s.Repo.Key(ctx, id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, k.ID), k.Name, nil
	case spend.SubjectMember:
		m, err := s.Directory.Member(ctx, id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, m.ID.String()), m.Name, nil
	case spend.SubjectProject:
		p, err := s.Directory.Project(ctx, id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, p.ID.String()), p.Name, nil
	}
	return "", "", domain.Invalid("subject", "unknown kind "+kind)
}

// view reads a subject's limits and spending; no budget gives no limits.
func (s *Service) view(ctx context.Context, subject string) (View, error) {
	v := View{Subject: subject, Limits: []LimitView{}}
	b, err := s.Repo.Budget(ctx, subject)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return v, nil
	case err != nil:
		return v, err
	}
	v.UpdatedAt = b.UpdatedAt
	for _, l := range b.Limits {
		lv := LimitView{Limit: l}
		if s.Tracker != nil && !spend.IsResource(subject) {
			if w, err := l.BudgetWindow(); err == nil {
				if sp, err := s.Tracker.Spent(ctx, subject, w); err == nil {
					lv.Spent, lv.Reserved = &sp.Spent, &sp.Reserved
				}
			}
		}
		v.Limits = append(v.Limits, lv)
	}
	return v, nil
}

// List lists budgets by subject, each named when its subject is known.
func (s *Service) List(ctx context.Context, q page.Query) (page.Page[View], error) {
	list, err := s.Repo.BudgetsPage(ctx, q)
	if err != nil {
		return page.Page[View]{}, err
	}
	out := page.Page[View]{Items: make([]View, 0, len(list.Items)), Next: list.Next}
	for _, b := range list.Items {
		v, err := s.view(ctx, b.Subject)
		if err != nil {
			return page.Page[View]{}, err
		}
		if _, name, err := s.Subject(ctx, b.Subject); err == nil {
			v.Name = name
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

// Get returns the budget of the subject ref names.
func (s *Service) Get(ctx context.Context, ref string) (View, error) {
	subject, name, err := s.Subject(ctx, ref)
	if err != nil {
		return View{}, err
	}
	v, err := s.view(ctx, subject)
	v.Name = name
	return v, err
}

// Put replaces the limits of the subject ref names.
func (s *Service) Put(ctx context.Context, actor access.Actor, ref string, limits []spend.Limit) (View, error) {
	put, err := s.commands().cmd.put.Handle(ctx, PutBudget{By: actor, Ref: ref, Limits: limits})
	if err != nil {
		return View{}, err
	}
	v, err := s.view(ctx, put.Subject)
	v.Name = put.Name
	return v, err
}

// Delete deletes the budget of the subject ref names.
func (s *Service) Delete(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().cmd.delete.Handle(ctx, DeleteBudget{By: actor, Ref: ref})
	return err
}

// OfKey lists the budgets that limit a key: its own and those of its
// member, application and project that have limits.
func (s *Service) OfKey(ctx context.Context, k access.Key) ([]View, error) {
	subjects := k.Subjects()
	out := make([]View, 0, len(subjects))
	for _, subject := range subjects {
		v, err := s.view(ctx, subject)
		if err != nil {
			return nil, err
		}
		if len(v.Limits) > 0 {
			out = append(out, v)
		}
	}
	return out, nil
}
