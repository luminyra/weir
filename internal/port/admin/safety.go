package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/safety"
)

func (a *API) listPolicies(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Safety.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "policies", list)
}

func (a *API) createPolicy(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	in := safety.Policy{CheckRequest: true, CheckResponse: true}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := a.svc.Safety.Create(r.Context(), actorOf(p), in)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, out)
}

func (a *API) getPolicy(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	out, err := a.svc.Safety.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, out)
}

func (a *API) updatePolicy(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	out, err := a.svc.Safety.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, out)
}

func (a *API) deletePolicy(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Safety.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testPolicy runs a policy on a text and says what it would do.
func (a *API) testPolicy(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := a.svc.Safety.Test(r.Context(), r.PathValue("id"), in.Text)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, out)
}
