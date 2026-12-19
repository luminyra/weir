package gateway

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestListModels(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer sk-oa":
			writeBody(w, 200, `{"object":"list","data":[{"id":"b"},{"id":"a"}]}`)
		case r.URL.Path == "/v1/models" && r.URL.Query().Get("after_id") == "":
			writeBody(w, 200, `{"data":[{"id":"c1"}],"has_more":true,"last_id":"c1"}`)
		case r.URL.Path == "/v1/models":
			writeBody(w, 200, `{"data":[{"id":"c2"}],"has_more":false}`)
		default:
			writeBody(w, 401, `{"error":{"message":"bad key"}}`)
		}
	})
	e := newEnv(t, nil, nil)
	p := newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	got, err := e.gw.ListModels(t.Context(), p, "", nil)
	if err != nil || !slices.Equal(got, []string{"b", "a"}) {
		t.Fatalf("openai %v %v", got, err)
	}
	// Anthropic's list comes in pages.
	a := newProvider("an", "anthropic-compatible", map[string]string{"anthropic": up.srv.URL})
	a.Credential = "sk-other"
	got, err = e.gw.ListModels(t.Context(), a, "", http.DefaultClient)
	if err != nil || !slices.Equal(got, []string{"c1", "c2"}) {
		t.Fatalf("anthropic %v %v", got, err)
	}
	// An upstream error names its status.
	bad := newProvider("bad", "openai-compatible", map[string]string{"openai": up.srv.URL + "/nope"})
	_, err = e.gw.ListModels(t.Context(), bad, "", nil)
	var ue *providers.UpstreamError
	if !errors.As(err, &ue) || ue.Status != 401 || !strings.Contains(ue.Message, "401") {
		t.Errorf("upstream error %v", err)
	}
	if _, err := e.gw.ListModels(t.Context(), p, "nobody", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unknown credential %v", err)
	}
	// Bedrock lists no models.
	br := upstream.Provider{Name: "br", Preset: "bedrock", Options: map[string]string{"region": "us-west-2"}, Credential: "AKIA:secret"}
	if _, err := e.gw.ListModels(t.Context(), br, "", nil); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "lists no models") {
		t.Errorf("bedrock %v", err)
	}
}
