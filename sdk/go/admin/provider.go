package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	weir "github.com/luminyra/weir/sdk/go"
)

func (c *Client) ListProviders(ctx context.Context, q PageQuery) (Page[Provider], error) {
	return page[Provider](ctx, c, http.MethodGet, query(path("providers"), q, nil), "providers", nil)
}

func (c *Client) GetProvider(ctx context.Context, id string) (Provider, error) {
	return get[Provider](ctx, c, path("providers", id))
}

func (c *Client) CreateProvider(ctx context.Context, in CreateProviderRequest) (Provider, error) {
	return request[Provider](ctx, c, http.MethodPost, path("providers"), in, http.StatusCreated)
}

func (c *Client) UpdateProvider(ctx context.Context, id string, in ProviderPatch) (Provider, error) {
	return request[Provider](ctx, c, http.MethodPatch, path("providers", id), in, http.StatusOK)
}

func (c *Client) DeleteProvider(ctx context.Context, id string) error {
	return c.remove(ctx, path("providers", id))
}

func (c *Client) ListProxies(ctx context.Context) ([]Proxy, error) {
	return list[Proxy](ctx, c, http.MethodGet, path("proxies"), "proxies", nil)
}

func (c *Client) GetProxy(ctx context.Context, id string) (Proxy, error) {
	return get[Proxy](ctx, c, path("proxies", id))
}

func (c *Client) CreateProxy(ctx context.Context, in CreateProxyRequest) (Proxy, error) {
	return request[Proxy](ctx, c, http.MethodPost, path("proxies"), in, http.StatusCreated)
}

func (c *Client) UpdateProxy(ctx context.Context, id string, in ProxyPatch) (Proxy, error) {
	return request[Proxy](ctx, c, http.MethodPatch, path("proxies", id), in, http.StatusOK)
}

func (c *Client) DeleteProxy(ctx context.Context, id string) error {
	return c.remove(ctx, path("proxies", id))
}

func (c *Client) ListCredentials(ctx context.Context, provider string) ([]Credential, error) {
	return list[Credential](ctx, c, http.MethodGet, path("providers", provider, "credentials"), "credentials", nil)
}

func (c *Client) GetCredential(ctx context.Context, provider string, id string) (Credential, error) {
	return get[Credential](ctx, c, path("providers", provider, "credentials", id))
}

func (c *Client) CreateCredential(ctx context.Context, provider string, in CredentialChange) (Credential, error) {
	return request[Credential](ctx, c, http.MethodPost, path("providers", provider, "credentials"), in, http.StatusCreated)
}

func (c *Client) UpdateCredential(ctx context.Context, provider string, id string, in CredentialChange) (Credential, error) {
	return request[Credential](ctx, c, http.MethodPatch, path("providers", provider, "credentials", id), in, http.StatusOK)
}

func (c *Client) DeleteCredential(ctx context.Context, provider string, id string) error {
	return c.remove(ctx, path("providers", provider, "credentials", id))
}

func (c *Client) TestProvider(ctx context.Context, id string, in ProviderTest) ([]ProbeResult, error) {
	return list[ProbeResult](ctx, c, http.MethodPost, path("providers", id, "test"), "results", in)
}

func (c *Client) UpstreamModels(ctx context.Context, id string, credential string) ([]UpstreamModel, error) {
	return list[UpstreamModel](ctx, c, http.MethodGet, query(path("providers", id, "models", "upstream"), PageQuery{}, url.Values{"credential": {credential}}), "models", nil)
}

func (c *Client) ProviderQuota(ctx context.Context, id string) ([]QuotaStatus, error) {
	return list[QuotaStatus](ctx, c, http.MethodGet, path("providers", id, "quota"), "quotas", nil)
}

func (c *Client) RefreshQuota(ctx context.Context, id string) ([]QuotaStatus, error) {
	return list[QuotaStatus](ctx, c, http.MethodPost, path("providers", id, "quota", "refresh"), "quotas", nil)
}

func (c *Client) AllQuotas(ctx context.Context) ([]QuotaStatus, error) {
	return list[QuotaStatus](ctx, c, http.MethodGet, path("quota"), "quotas", nil)
}

func (c *Client) TestNewProxy(ctx context.Context, in CreateProxyRequest) (ProxyCheck, error) {
	return request[ProxyCheck](ctx, c, http.MethodPost, path("proxies", "test"), in, http.StatusOK)
}

func (c *Client) TestProxy(ctx context.Context, id string) (ProxyCheck, error) {
	return request[ProxyCheck](ctx, c, http.MethodPost, path("proxies", id, "test"), nil, http.StatusOK)
}

func (c *Client) StartOAuth(ctx context.Context, id string, in OAuthStart) (OAuthAuthorization, error) {
	return request[OAuthAuthorization](ctx, c, http.MethodPost, path("providers", id, "oauth", "start"), in, http.StatusOK)
}

// CompleteOAuth makes one attempt. For device flows, respect Interval before polling again.
func (c *Client) CompleteOAuth(ctx context.Context, id string, in OAuthComplete) (OAuthResult, error) {
	type response struct {
		Credential
		Status string `json:"status"`
	}
	reply, err := c.send(ctx, http.MethodPost, path("providers", id, "oauth", "complete"), in, http.StatusCreated, http.StatusAccepted)
	if err != nil {
		return OAuthResult{}, err
	}
	r, err := decode[response](reply.Body)
	if err != nil {
		return OAuthResult{}, err
	}
	if reply.Status == http.StatusAccepted && r.Status == "pending" && r.ID == "" {
		return OAuthResult{Pending: true}, nil
	}
	if reply.Status != http.StatusCreated || r.Status != "" || r.ID == "" {
		return OAuthResult{}, fmt.Errorf("%w: invalid OAuth result", weir.ErrUnexpected)
	}
	return OAuthResult{Credential: &r.Credential}, nil
}

func (c *Client) ListPresets(ctx context.Context) ([]Preset, error) {
	return list[Preset](ctx, c, http.MethodGet, path("presets"), "presets", nil)
}

func (c *Client) PresetModels(ctx context.Context, preset string) ([]PresetModel, error) {
	return list[PresetModel](ctx, c, http.MethodGet, query(path("presets", "models"), PageQuery{}, url.Values{"preset": {preset}}), "models", nil)
}

func (c *Client) ApplyPresets(ctx context.Context, in ApplyPresetsRequest) (AppliedPresets, error) {
	return request[AppliedPresets](ctx, c, http.MethodPost, path("presets", "routes"), in, http.StatusOK, http.StatusCreated)
}
