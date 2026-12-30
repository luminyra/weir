package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	weir "github.com/luminyra/weir/sdk/go"
)

func (c *Client) ListApplications(ctx context.Context, q PageQuery) (Page[Application], error) {
	return page[Application](ctx, c, http.MethodGet, query(path("apps"), q, nil), "apps", nil)
}

func (c *Client) GetApplication(ctx context.Context, id string) (Application, error) {
	return get[Application](ctx, c, path("apps", id))
}

func (c *Client) CreateApplication(ctx context.Context, in ApplicationChange) (Application, error) {
	return request[Application](ctx, c, http.MethodPost, path("apps"), in, http.StatusCreated)
}

func (c *Client) UpdateApplication(ctx context.Context, id string, in ApplicationChange) (Application, error) {
	return request[Application](ctx, c, http.MethodPatch, path("apps", id), in, http.StatusOK)
}

func (c *Client) DeleteApplication(ctx context.Context, id string) error {
	return c.remove(ctx, path("apps", id))
}

func (c *Client) ListProjects(ctx context.Context, q PageQuery) (Page[Project], error) {
	return page[Project](ctx, c, http.MethodGet, query(path("projects"), q, nil), "projects", nil)
}

func (c *Client) GetProject(ctx context.Context, id string) (Project, error) {
	return get[Project](ctx, c, path("projects", id))
}

func (c *Client) CreateProject(ctx context.Context, in CreateProjectRequest) (Project, error) {
	return request[Project](ctx, c, http.MethodPost, path("projects"), in, http.StatusCreated)
}

func (c *Client) UpdateProject(ctx context.Context, id string, in ProjectPatch) (Project, error) {
	return request[Project](ctx, c, http.MethodPatch, path("projects", id), in, http.StatusOK)
}

func (c *Client) DeleteProject(ctx context.Context, id string) error {
	return c.remove(ctx, path("projects", id))
}

func (c *Client) ListKeys(ctx context.Context, q KeyQuery) (Page[weir.Key], error) {
	return page[weir.Key](ctx, c, http.MethodGet, query(path("keys"), q.PageQuery, url.Values{"member": {q.Member}, "application": {q.Application}}), "keys", nil)
}

func (c *Client) GetKey(ctx context.Context, id string) (weir.Key, error) {
	return get[weir.Key](ctx, c, path("keys", id))
}

// CreateKey returns the secret once. Check existing keys after a lost reply.
func (c *Client) CreateKey(ctx context.Context, in CreateKeyRequest) (weir.IssuedKey, error) {
	out, err := request[weir.IssuedKey](ctx, c, http.MethodPost, path("keys"), in, http.StatusCreated)
	if err == nil && (out.Key == "" || out.Record.ID == "") {
		return weir.IssuedKey{}, fmt.Errorf("%w: incomplete key issuance", weir.ErrUnexpected)
	}
	return out, err
}

func (c *Client) UpdateKey(ctx context.Context, id string, in KeyPatch) (weir.Key, error) {
	return request[weir.Key](ctx, c, http.MethodPatch, path("keys", id), in, http.StatusOK)
}

func (c *Client) DeleteKey(ctx context.Context, id string) error {
	return c.remove(ctx, path("keys", id))
}

func (c *Client) ListMembers(ctx context.Context, q PageQuery) (Page[Member], error) {
	return page[Member](ctx, c, http.MethodGet, query(path("members"), q, nil), "members", nil)
}

func (c *Client) GetMember(ctx context.Context, id string) (Member, error) {
	return get[Member](ctx, c, path("members", id))
}

func (c *Client) CreateMember(ctx context.Context, in CreateMemberRequest) (weir.Member, error) {
	return request[weir.Member](ctx, c, http.MethodPost, path("members"), in, http.StatusCreated)
}

func (c *Client) UpdateMember(ctx context.Context, id string, in MemberPatch) (weir.Member, error) {
	return request[weir.Member](ctx, c, http.MethodPatch, path("members", id), in, http.StatusOK)
}

func (c *Client) DeleteMember(ctx context.Context, id string) error {
	return c.remove(ctx, path("members", id))
}

// LinkedApplication resolves a Ward registration. A nil result and nil error
// mean the registration is not linked. Both filters are mandatory.
func (c *Client) LinkedApplication(ctx context.Context, issuer, appID string) (*Application, error) {
	if issuer == "" || appID == "" {
		return nil, fmt.Errorf("%w: missing Ward registration", weir.ErrArgument)
	}
	p := query(path("apps"), PageQuery{}, url.Values{"ward_issuer": {issuer}, "ward_app_id": {appID}})
	matches, err := page[Application](ctx, c, http.MethodGet, p, "apps", nil)
	if err != nil {
		return nil, err
	}
	if len(matches.Items) == 0 && matches.Next == "" {
		return nil, nil
	}
	if len(matches.Items) != 1 || matches.Next != "" || matches.Items[0].ID == "" || matches.Items[0].WardIssuer != issuer || matches.Items[0].WardAppID != appID {
		return nil, fmt.Errorf("%w: inconsistent Ward link", weir.ErrUnexpected)
	}
	return &matches.Items[0], nil
}

// ReadmitMember explicitly confirms re-admission after Ward deletion.
func (c *Client) ReadmitMember(ctx context.Context, id string) (weir.Member, error) {
	return request[weir.Member](ctx, c, http.MethodPost, path("members", id, "readmit"), struct {
		Confirm bool `json:"confirm"`
	}{true}, http.StatusOK)
}

func (c *Client) ListBudgets(ctx context.Context, q PageQuery) (Page[weir.Budget], error) {
	return page[weir.Budget](ctx, c, http.MethodGet, query(path("budgets"), q, nil), "budgets", nil)
}

func (c *Client) GetBudget(ctx context.Context, subject string) (weir.Budget, error) {
	return get[weir.Budget](ctx, c, path("budgets", subject))
}

func (c *Client) PutBudget(ctx context.Context, subject string, in BudgetRequest) (weir.Budget, error) {
	return request[weir.Budget](ctx, c, http.MethodPut, path("budgets", subject), in, http.StatusOK)
}

func (c *Client) DeleteBudget(ctx context.Context, subject string) error {
	return c.remove(ctx, path("budgets", subject))
}
