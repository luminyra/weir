package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/spend"
)

func (a *API) listBudgets(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Budgets.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "budgets", list)
}

func (a *API) getBudget(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	v, err := a.svc.Budgets.Get(r.Context(), r.PathValue("subject"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) putBudget(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var body struct {
		Limits []spend.Limit `json:"limits"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	v, err := a.svc.Budgets.Put(r.Context(), actorOf(p), r.PathValue("subject"), body.Limits)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) deleteBudget(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Budgets.Delete(r.Context(), actorOf(p), r.PathValue("subject")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) myBudgets(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	list, err := a.svc.Budgets.OfKey(r.Context(), *p.Key)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"budgets": list})
}
