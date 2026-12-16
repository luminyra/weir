package admin

import (
	"net/http"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
)

func (a *API) capacity(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	rows, err := a.svc.Reports.Operations.Capacity(r.Context())
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"credentials": rows, "as_of": a.now().UTC()})
}

func (a *API) recentRouting(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	since := a.now().UTC().Add(-time.Hour)
	rows, err := a.svc.Reports.Operations.RecentRouting(r.Context(), r.URL.Query().Get("route"), since)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"requests": rows, "since": since})
}
