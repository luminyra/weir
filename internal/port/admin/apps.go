package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/app"
)

func (a *API) applications(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	ctx, ref := r.Context(), r.PathValue("id")
	actor := actorOf(p)
	switch r.Method {
	case http.MethodGet:
		if ref != "" {
			item, err := a.svc.AppQueries.Get(ctx, ref)
			if err != nil {
				return fail(err)
			}
			return reply(w, http.StatusOK, item)
		}
		params, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return badRequest("invalid query parameters")
		}
		if params.Has("ward_issuer") || params.Has("ward_app_id") {
			return a.linkedApplication(w, r, params)
		}
		q, err := pageQuery(r)
		if err != nil {
			return err
		}
		items, next, err := a.svc.AppQueries.List(ctx, q.Limit, q.After)
		if err != nil {
			return fail(err)
		}
		return replyPage(w, "apps", page.Page[app.Application]{Items: items, Next: next})
	case http.MethodDelete:
		if err := a.svc.AppCommands.Delete(ctx, actor, ref); err != nil {
			return fail(err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	default:
		var req apps.Change
		if err := decode(r, &req); err != nil {
			return err
		}
		item, err := a.svc.AppCommands.Save(ctx, actor, ref, req)
		if err != nil {
			return fail(err)
		}
		if ref == "" {
			return reply(w, http.StatusCreated, item)
		}
		return reply(w, http.StatusOK, item)
	}
}

func (a *API) linkedApplication(w http.ResponseWriter, r *http.Request, q url.Values) error {
	issuer, id := q.Get("ward_issuer"), q.Get("ward_app_id")
	if len(q) != 2 || len(q["ward_issuer"]) != 1 || len(q["ward_app_id"]) != 1 || issuer == "" || id == "" {
		return badRequest("supply one ward_issuer and one ward_app_id without pagination or other parameters")
	}
	if !utf8.ValidString(id) || !utf8.ValidString(issuer) || strings.TrimSpace(id) != id || domain.ValidateName("ward_app_id", id) != nil {
		return badRequest("invalid Ward registration")
	}
	if err := app.ValidateWardLink(issuer, id); err != nil {
		return fail(err)
	}
	item, err := a.svc.Reports.LinkedApplication(r.Context(), issuer, id)
	items := []app.Application{}
	switch {
	case err == nil:
		items = append(items, item)
	case !errors.Is(err, domain.ErrNotFound):
		return fail(err)
	}
	return replyPage(w, "apps", page.Page[app.Application]{Items: items})
}
