package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func (a *API) startChatGPT(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, err := a.svc.Providers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if a.chatGPT == nil || v.Preset != upstream.PresetChatGPT {
		return badRequest("browser authorization is unavailable for this provider")
	}
	link, err := a.chatGPT.Begin(p.Member.ID, v.ID)
	if err != nil {
		return fail(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusOK, map[string]string{"authorization_url": link})
}

func (a *API) completeChatGPT(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, err := a.svc.Providers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if a.chatGPT == nil || v.Preset != upstream.PresetChatGPT {
		return badRequest("browser authorization is unavailable for this provider")
	}
	var body struct {
		Callback string `json:"callback"`
		Label    string `json:"label"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	c := upstream.Credential{Label: body.Label, Secret: "placeholder"}
	if err := c.Validate(); err != nil {
		return fail(err)
	}
	grant, err := a.chatGPT.Complete(r.Context(), p.Member.ID, v.ID, body.Callback)
	if err != nil {
		return fail(err)
	}
	c, err = a.svc.Providers.LinkChatGPT(r.Context(), actorOf(p), v.ID, body.Label, grant)
	if err != nil {
		return fail(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusCreated, c)
}
