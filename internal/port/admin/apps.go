package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/port/gateway"
)

func actorOf(p *gateway.Principal) access.Actor {
	return access.Actor{Member: p.Member.ID, Name: p.Member.Name, Key: p.Key.ID, Application: p.Key.ApplicationID, Admin: p.IsAdmin()}
}

func (a *API) applications(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	ctx, ref := r.Context(), r.PathValue("id")
	actor := actorOf(p)
	switch r.Method {
	case http.MethodGet:
		if ref != "" {
			item, err := a.appQueries.Get(ctx, ref)
			if err != nil {
				return fail(err)
			}
			return reply(w, http.StatusOK, item)
		}
		q, err := pageQuery(r)
		if err != nil {
			return err
		}
		items, next, err := a.appQueries.List(ctx, q.Limit, q.After)
		if err != nil {
			return fail(err)
		}
		return replyPage(w, "apps", page.Page[app.Application]{Items: items, Next: next})
	case http.MethodDelete:
		if err := a.appCommands.Delete(ctx, actor, ref); err != nil {
			return fail(err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	default:
		var req apps.Change
		if err := decode(r, &req); err != nil {
			return err
		}
		item, err := a.appCommands.Save(ctx, actor, ref, req)
		if err != nil {
			return fail(err)
		}
		if ref == "" {
			return reply(w, http.StatusCreated, item)
		}
		return reply(w, http.StatusOK, item)
	}
}
