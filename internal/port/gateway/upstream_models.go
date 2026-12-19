package gateway

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// maxModelsBody bounds one page of an upstream's models list.
const maxModelsBody = 8 << 20

// maxModelsPages bounds the pages of a models list weir follows.
const maxModelsPages = 20

// listOrder is the order in which an upstream's endpoints are asked for
// its models: the first that has a list answers.
var listOrder = []string{upstream.DialectOpenAI, upstream.DialectResponses, upstream.DialectAnthropic, upstream.DialectGemini}

// ListModels asks p's upstream for the models it offers, with the
// credential of an ID or label, or else the first enabled one, from the
// first endpoint that lists models. client nil uses the provider's
// client in the current snapshot, or the default client. An endpoint
// without a list, such as Vertex AI's or Bedrock's, fails as invalid; an
// upstream that answers anything but 2xx fails with a
// *providers.UpstreamError.
func (g *Gateway) ListModels(ctx context.Context, p upstream.Provider, credential string, client *http.Client) ([]string, error) {
	if p.Preset == upstream.PresetCodex || upstream.BrowserLinked(p.Preset) {
		return nil, domain.Violation("this provider lists no models")
	}
	eps, err := g.o.Wire.Endpoints(&p)
	if err != nil {
		return nil, err
	}
	cred, err := chooseCredential(p.Pool(), credential)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
		if up, ok := g.State().Upstream(p.Name); ok && up.Client != nil {
			client = up.Client
		}
	}
	up := &inference.Upstream{Provider: p, Endpoints: eps, Client: client, Pool: p.Pool()}
	for _, d := range listOrder {
		ep, ok := eps[d]
		if !ok {
			continue
		}
		u := g.o.Wire.URL(ep, upstream.OpModels, "", false)
		if u == "" {
			continue
		}
		return g.pagedModels(ctx, up, ep, cred, u)
	}
	return nil, domain.Violation("this provider lists no models")
}

// modelsPage is one page of a models list in any of the dialects: OpenAI's
// and Anthropic's data, with Anthropic's has_more and last_id, or Gemini's
// models and nextPageToken.
type modelsPage struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
	Models  []struct {
		Name string `json:"name"`
	} `json:"models"`
	NextPageToken string `json:"nextPageToken"`
}

// pagedModels reads an endpoint's models list, following its pages.
func (g *Gateway) pagedModels(ctx context.Context, up *inference.Upstream, ep upstream.Endpoint, cred *upstream.Credential, base string) ([]string, error) {
	var out []string
	next := ""
	for range maxModelsPages {
		u, err := url.Parse(base)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		switch ep.Dialect {
		case upstream.DialectAnthropic:
			q.Set("limit", "1000")
			if next != "" {
				q.Set("after_id", next)
			}
		case upstream.DialectGemini:
			q.Set("pageSize", "1000")
			if next != "" {
				q.Set("pageToken", next)
			}
		}
		u.RawQuery = q.Encode()
		status, body, err := g.getModels(ctx, up, ep, cred, u.String(), maxModelsBody)
		if err != nil {
			return nil, &providers.UpstreamError{Message: "cannot reach the upstream: " + err.Error()}
		}
		if status/100 != 2 {
			return nil, &providers.UpstreamError{Status: status, Message: fmt.Sprintf("the upstream answered %d: %s", status, snippet(body))}
		}
		var page modelsPage
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, &providers.UpstreamError{Status: status, Message: "the upstream's models list does not parse: " + err.Error()}
		}
		for _, m := range page.Data {
			out = append(out, m.ID)
		}
		for _, m := range page.Models {
			out = append(out, strings.TrimPrefix(m.Name, "models/"))
		}
		switch {
		case ep.Dialect == upstream.DialectAnthropic && page.HasMore && page.LastID != "":
			next = page.LastID
		case ep.Dialect == upstream.DialectGemini && page.NextPageToken != "":
			next = page.NextPageToken
		default:
			return out, nil
		}
	}
	return out, nil
}

// snippet is the start of an error body, on one line.
func snippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}
