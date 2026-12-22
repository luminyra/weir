package admin

import (
	"maps"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	appmcp "github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// mcpServerView is a server without its secrets.
type mcpServerView struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description,omitempty"`
	URL          string    `json:"url"`
	Enabled      bool      `json:"enabled"`
	HasToken     bool      `json:"has_token"`
	HeaderNames  []string  `json:"header_names,omitempty"`
	Timeout      int       `json:"timeout_ms"`
	MaxResult    int64     `json:"max_result_bytes"`
	RPM          int       `json:"rpm"`
	LogArguments bool      `json:"log_arguments"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func viewMCPServer(s mcp.Server) mcpServerView {
	return mcpServerView{ID: s.ID, Name: s.Name, Description: s.Description, URL: s.URL, Enabled: s.Enabled, HasToken: s.Token != "",
		HeaderNames: slices.Sorted(maps.Keys(s.Headers)), Timeout: s.TimeoutMillis, MaxResult: s.MaxResult, RPM: s.RPM,
		LogArguments: s.LogArguments, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
}

func (a *API) listMCPServers(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.MCP.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	views := make([]mcpServerView, len(list.Items))
	for i, s := range list.Items {
		views[i] = viewMCPServer(s)
	}
	body := map[string]any{"servers": views}
	if list.Next != "" {
		body["next"] = list.Next
	}
	return reply(w, http.StatusOK, body)
}

func (a *API) createMCPServer(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var in struct {
		Name         string            `json:"name"`
		Description  string            `json:"description"`
		URL          string            `json:"url"`
		Enabled      bool              `json:"enabled"`
		Token        string            `json:"token"`
		Headers      map[string]string `json:"headers"`
		Timeout      int               `json:"timeout_ms"`
		MaxResult    int64             `json:"max_result_bytes"`
		RPM          int               `json:"rpm"`
		LogArguments bool              `json:"log_arguments"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := a.svc.MCP.Create(r.Context(), actorOf(p), mcp.Server{Name: in.Name, Description: in.Description, URL: in.URL, Enabled: in.Enabled,
		Token: in.Token, Headers: in.Headers, TimeoutMillis: in.Timeout, MaxResult: in.MaxResult, RPM: in.RPM, LogArguments: in.LogArguments})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, viewMCPServer(out))
}

func (a *API) getMCPServer(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	out, err := a.svc.MCP.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, viewMCPServer(out))
}

func (a *API) updateMCPServer(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	out, err := a.svc.MCP.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, viewMCPServer(out))
}

func (a *API) deleteMCPServer(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.MCP.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type mcpToolView struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Input       map[string]any  `json:"input_schema"`
	Annotations mcp.Annotations `json:"annotations"`
}

// mcpTools shows the tools a server offers: with GET as this instance
// last read them, with POST as it reads them now.
func (a *API) mcpTools(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	_, st, err := a.svc.MCP.Tools(r.Context(), r.PathValue("id"), r.Method == http.MethodPost)
	if err != nil {
		return fail(err)
	}
	tools := make([]mcpToolView, len(st.Tools))
	for i, t := range st.Tools {
		tools[i] = mcpToolView{t.Name, t.Title, t.Description, t.Input, t.Annotations}
	}
	body := map[string]any{"tools": tools}
	if len(st.Skipped) > 0 {
		body["skipped"] = st.Skipped
	}
	if st.Version != "" {
		body["protocol_version"] = st.Version
	}
	if !st.ReadAt.IsZero() {
		body["read_at"] = st.ReadAt
	}
	if st.Err != "" {
		body["error"] = st.Err
	}
	return reply(w, http.StatusOK, body)
}

func (a *API) listMCPGrants(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.MCP.Grants(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"grants": append([]mcp.Grant{}, list...)})
}

func (a *API) putMCPGrant(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var in struct {
		Tools []string `json:"tools"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := a.svc.MCP.Grant(r.Context(), actorOf(p), r.PathValue("id"), r.PathValue("app"), in.Tools)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, out)
}

func (a *API) deleteMCPGrant(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.MCP.Revoke(r.Context(), actorOf(p), r.PathValue("id"), r.PathValue("app")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) listMCPCalls(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	v := r.URL.Query()
	list, err := a.svc.MCP.Calls(r.Context(), appmcp.CallRequest{Application: v.Get("application"), Member: v.Get("member"),
		Server: v.Get("server"), Outcome: v.Get("outcome")}, q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "calls", list)
}
