package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/spend"

	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/port/gateway"
)

// budgetView is a budget with the spending in each window.
type budgetView struct {
	Subject   string      `json:"subject"`
	Name      string      `json:"name,omitempty"`
	Limits    []limitView `json:"limits"`
	UpdatedAt time.Time   `json:"updated_at,omitzero"`
}

type limitView struct {
	spend.Limit
	// Spent and Reserved are present when budgets are on.
	Spent    *toll.Amount `json:"spent,omitempty"`
	Reserved *toll.Amount `json:"reserved,omitempty"`
}

// subject resolves a subject reference: "kind:<id or name>".
func (a *API) subject(r *http.Request, ref string) (string, string, error) {
	kind, id, ok := strings.Cut(ref, ":")
	if !ok || id == "" {
		return "", "", domain.Invalid("subject", `must be "key:<id>", "member:<id or name>" "application:<id or name>" or "project:<id or name>"`)
	}
	switch kind {
	case spend.SubjectApplication:
		item, err := a.appQueries.Get(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, item.ID.String()), item.Name, nil
	case spend.SubjectKey:
		k, err := a.store.Key(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, k.ID), k.Name, nil
	case spend.SubjectMember:
		m, err := a.members.Member(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, m.ID.String()), m.Name, nil
	case spend.SubjectProject:
		p, err := a.members.Project(r.Context(), id)
		if err != nil {
			return "", "", err
		}
		return spend.Subject(kind, p.ID.String()), p.Name, nil
	}
	return "", "", domain.Invalid("subject", "unknown kind "+kind)
}

// budgetView reads a subject's limits and spending; no budget gives no
// limits.
func (a *API) budgetView(r *http.Request, subject string) (budgetView, error) {
	v := budgetView{Subject: subject, Limits: []limitView{}}
	b, err := a.store.Budget(r.Context(), subject)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return v, nil
	case err != nil:
		return v, err
	}
	v.UpdatedAt = b.UpdatedAt
	for _, l := range b.Limits {
		lv := limitView{Limit: l}
		if a.tracker != nil {
			if w, err := l.BudgetWindow(); err == nil {
				if s, err := a.tracker.Spent(r.Context(), subject, w); err == nil {
					lv.Spent, lv.Reserved = &s.Spent, &s.Reserved
				}
			}
		}
		v.Limits = append(v.Limits, lv)
	}
	return v, nil
}

func (a *API) listBudgets(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.BudgetsPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	out := page.Page[budgetView]{Items: make([]budgetView, 0, len(list.Items)), Next: list.Next}
	for _, b := range list.Items {
		v, err := a.budgetView(r, b.Subject)
		if err != nil {
			return err
		}
		v.Name = a.subjectName(r, b.Subject)
		out.Items = append(out.Items, v)
	}
	return replyPage(w, "budgets", out)
}

// subjectName names a stored subject for display, empty when unknown.
func (a *API) subjectName(r *http.Request, subject string) string {
	_, name, err := a.subject(r, subject)
	if err != nil {
		return ""
	}
	return name
}

func (a *API) getBudget(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	subject, name, err := a.subject(r, r.PathValue("subject"))
	if err != nil {
		return fail(err)
	}
	v, err := a.budgetView(r, subject)
	if err != nil {
		return err
	}
	v.Name = name
	return reply(w, http.StatusOK, v)
}

func (a *API) putBudget(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	subject, name, err := a.subject(r, r.PathValue("subject"))
	if err != nil {
		return fail(err)
	}
	var body struct {
		Limits []spend.Limit `json:"limits"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	b := spend.Budget{Subject: subject, Limits: body.Limits}
	if err := b.Validate(); err != nil {
		return fail(err)
	}
	if len(b.Limits) == 0 {
		return badRequest("limits must not be empty; delete the budget to remove it")
	}
	if err := a.store.PutBudget(r.Context(), &b); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "put", "budget", subject, map[string]any{"limits": b.Limits})
	v, err := a.budgetView(r, subject)
	if err != nil {
		return err
	}
	v.Name = name
	return reply(w, http.StatusOK, v)
}

func (a *API) deleteBudget(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	subject, _, err := a.subject(r, r.PathValue("subject"))
	if err != nil {
		return fail(err)
	}
	if err := a.store.DeleteBudget(r.Context(), subject); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "delete", "budget", subject, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
