package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/port/gateway"
)

func (a *API) listBudgets(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.budgets.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "budgets", list)
}

func (a *API) getBudget(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	v, err := a.budgets.Get(r.Context(), r.PathValue("subject"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) putBudget(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var body struct {
		Limits []spend.Limit `json:"limits"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	v, err := a.budgets.Put(r.Context(), actorOf(p), r.PathValue("subject"), body.Limits)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) deleteBudget(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.budgets.Delete(r.Context(), actorOf(p), r.PathValue("subject")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) myBudgets(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	list, err := a.budgets.OfKey(r.Context(), *p.Key)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"budgets": list})
}
