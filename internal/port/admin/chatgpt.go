package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func (a *API) startOAuth(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, err := a.svc.Providers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if v.Preset == upstream.PresetGrok {
		return a.startGrok(w, r, p, v)
	}
	if !(v.Preset == upstream.PresetClaude && a.claude != nil || v.Preset == upstream.PresetChatGPT && a.chatGPT != nil) {
		return badRequest("browser authorization is unavailable for this provider")
	}
	var link string
	if v.Preset == upstream.PresetClaude {
		var in struct {
			Profile string `json:"profile"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		link, err = a.claude.Begin(r.Context(), p.Member.ID, v.ID, in.Profile)
	} else {
		link, err = a.chatGPT.Begin(p.Member.ID, v.ID)
	}
	if err != nil {
		return fail(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusOK, map[string]string{"authorization_url": link})
}

func (a *API) completeOAuth(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, err := a.svc.Providers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if v.Preset == upstream.PresetGrok {
		return a.completeGrok(w, r, p, v)
	}
	if !(v.Preset == upstream.PresetClaude && a.claude != nil || v.Preset == upstream.PresetChatGPT && a.chatGPT != nil) {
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
	var grant upstream.OAuthGrant
	if v.Preset == upstream.PresetClaude {
		grant, err = a.claude.Complete(r.Context(), p.Member.ID, v.ID, body.Callback)
	} else {
		grant, err = a.chatGPT.Complete(r.Context(), p.Member.ID, v.ID, body.Callback)
	}
	if err != nil {
		return fail(err)
	}
	c, err = a.svc.Providers.LinkOAuth(r.Context(), actorOf(p), v.ID, body.Label, grant)
	if err != nil {
		return fail(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusCreated, c)
}
