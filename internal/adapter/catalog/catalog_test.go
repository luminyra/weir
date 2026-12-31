package catalog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/routes"
)

const modelsDev = `{
  "anthropic": {"id": "anthropic", "models": {
    "claude-x": {"id": "claude-x", "name": "Claude X", "reasoning": true, "tool_call": true,
      "modalities": {"input": ["text", "image"], "output": ["text"]}, "limit": {"context": 200000, "output": 64000}}}},
  "amazon-bedrock": {"id": "amazon-bedrock", "models": {
    "claude-x": {"id": "claude-x", "name": "Claude X on Bedrock", "limit": {"context": 100000}}}},
  "openai": {"id": "openai", "models": {"GPT-Y": {"name": "GPT Y", "limit": {"context": 400000, "output": 128000}}}}
}`

const litellm = `{
  "sample_spec": {"input_cost_per_token": 0},
  "claude-x": {"input_cost_per_token": 0.000003, "output_cost_per_token": 0.000015, "litellm_provider": "anthropic", "mode": "chat"},
  "gpt-y": {"input_cost_per_token": 0.00000125, "output_cost_per_token": 0.00001, "litellm_provider": "openai", "mode": "chat"}
}`

func TestParseModelsDev(t *testing.T) {
	info, err := ParseModelsDev([]byte(modelsDev))
	if err != nil {
		t.Fatal(err)
	}
	c := info["claude-x"]
	// amazon-bedrock sorts first, so its metadata wins, but the model reasons
	// when any provider says so.
	if c.Name != "Claude X on Bedrock" || c.Context != 100000 || strings.Join(c.Providers, ",") != "amazon-bedrock,anthropic" || !c.Reasoning {
		t.Errorf("claude-x %+v", c)
	}
	if g := info["gpt-y"]; g.Context != 400000 || g.Output != 128000 || g.Providers[0] != "openai" {
		t.Errorf("gpt-y %+v", g)
	}
	for _, bad := range []string{`[1]`, `{}`, `{"p":{"models":{}}}`} {
		if _, err := ParseModelsDev([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestParseLiteLLM(t *testing.T) {
	entries, err := ParseLiteLLM([]byte(litellm))
	if err != nil || len(entries) != 2 {
		t.Fatalf("%v %v", entries, err)
	}
	for _, bad := range []string{`nope`, `{"sample_spec": {}}`} {
		if _, err := ParseLiteLLM([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// memStore keeps sources in memory.
type memStore struct {
	mu      sync.Mutex
	sources map[string]Source
	claim   bool
	fail    error
}

func (m *memStore) ClaimCatalogSync(_ context.Context, source string, _ time.Duration, force bool) (bool, error) {
	if m.fail != nil {
		return false, m.fail
	}
	return m.claim || force, nil
}

func (m *memStore) CatalogSource(_ context.Context, source string) (Source, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sources[source]; ok {
		return s, nil
	}
	return Source{Name: source}, nil
}

func (m *memStore) SaveCatalogSource(_ context.Context, s Source) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.SyncedAt, s.Error = time.Now(), ""
	m.sources[s.Name] = s
	return nil
}

func (m *memStore) FailCatalogSync(_ context.Context, source, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sources[source]
	s.Name, s.Error = source, reason
	m.sources[source] = s
	return nil
}

// docs serves the two documents, which a test can change.
type docs struct {
	mu        sync.Mutex
	modelsDev string
	litellm   string
	status    int
}

func (d *docs) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.status != 0 {
			w.WriteHeader(d.status)
			return
		}
		if r.URL.Path == "/api.json" {
			_, _ = w.Write([]byte(d.modelsDev))
			return
		}
		_, _ = w.Write([]byte(d.litellm))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (d *docs) set(f func(*docs)) {
	d.mu.Lock()
	f(d)
	d.mu.Unlock()
}

func TestSync(t *testing.T) {
	d := &docs{modelsDev: modelsDev, litellm: litellm}
	srv := d.serve(t)
	st := &memStore{sources: map[string]Source{}, claim: true}
	s := NewSyncer(Config{ModelsDevURL: srv.URL + "/api.json", LiteLLMURL: srv.URL + "/prices.json", Interval: time.Hour}, st)

	reports, err := s.Sync(t.Context(), false)
	if err != nil || len(reports) != 2 {
		t.Fatalf("%+v %v", reports, err)
	}
	for _, r := range reports {
		if !r.First || !r.Changed() || r.Models != 2 || r.Error != "" {
			t.Errorf("first sync %+v", r)
		}
	}
	if routes.Summary(reports) != "" {
		t.Errorf("first sync summarized: %q", routes.Summary(reports))
	}
	info, err := DecodeInfo(st.sources[ModelsDev].Data)
	if err != nil || info["claude-x"].Context != 100000 {
		t.Errorf("stored info %v %v", info, err)
	}
	entries, err := DecodeEntries(st.sources[LiteLLM].Data)
	if err != nil || len(entries) != 2 {
		t.Errorf("stored entries %v %v", entries, err)
	}

	// The next sync reports what changed.
	d.set(func(d *docs) {
		d.litellm = strings.Replace(litellm, `"gpt-y": {"input_cost_per_token": 0.00000125`, `"gpt-z": {"input_cost_per_token": 0.000001`, 1)
		d.litellm = strings.Replace(d.litellm, "0.000015", "0.00002", 1)
	})
	reports, _ = s.Sync(t.Context(), false)
	lr := reports[1]
	if lr.First || strings.Join(lr.Added, ",") != "gpt-z" || strings.Join(lr.Removed, ",") != "gpt-y" || strings.Join(lr.Repriced, ",") != "claude-x" {
		t.Errorf("changes %+v", lr)
	}
	if reports[0].Changed() {
		t.Errorf("models.dev changed: %+v", reports[0])
	}
	if got := routes.Summary(reports); got != "litellm: 1 new (gpt-z), 1 removed (gpt-y), 1 repriced (claude-x)" {
		t.Errorf("summary %q", got)
	}

	// A failed fetch keeps the last good copy.
	before := st.sources[LiteLLM].Data
	d.set(func(d *docs) { d.status = http.StatusBadGateway })
	reports, err = s.Sync(t.Context(), false)
	if err != nil || reports[1].Error == "" || reports[1].Changed() {
		t.Errorf("failed sync %+v %v", reports, err)
	}
	if string(st.sources[LiteLLM].Data) != string(before) || st.sources[LiteLLM].Error == "" {
		t.Errorf("failed sync replaced the copy: %+v", st.sources[LiteLLM])
	}
	d.set(func(d *docs) { d.status, d.litellm = 0, `{"broken": ` })
	if reports, _ = s.Sync(t.Context(), false); reports[1].Error == "" {
		t.Errorf("unreadable document accepted: %+v", reports[1])
	}

	// Another instance holds the claim.
	st.claim = false
	if reports, _ = s.Sync(t.Context(), false); !reports[0].Skipped || !reports[1].Skipped {
		t.Errorf("not skipped %+v", reports)
	}
	st.fail = errors.New("db down")
	if _, err := s.Sync(t.Context(), true); err == nil {
		t.Error("store failure hidden")
	}
}

func TestSyncLimits(t *testing.T) {
	d := &docs{modelsDev: modelsDev}
	srv := d.serve(t)
	st := &memStore{sources: map[string]Source{}, claim: true}
	s := NewSyncer(Config{ModelsDevURL: srv.URL + "/api.json", MaxBytes: 100}, st)
	reports, _ := s.Sync(t.Context(), true)
	if len(reports) != 1 || !strings.Contains(reports[0].Error, "larger than") {
		t.Errorf("%+v", reports)
	}
	s = NewSyncer(Config{ModelsDevURL: "http://127.0.0.1:1/api.json"}, st)
	if reports, _ := s.Sync(t.Context(), true); reports[0].Error == "" {
		t.Errorf("unreachable %+v", reports)
	}
	s = NewSyncer(Config{ModelsDevURL: "://bad"}, st)
	if reports, _ := s.Sync(t.Context(), true); reports[0].Error == "" {
		t.Errorf("bad URL %+v", reports)
	}
}

func TestSummaryTruncates(t *testing.T) {
	r := Report{Source: LiteLLM, Added: []string{"a", "b", "c", "d", "e", "f", "g"}}
	if got := routes.Summary([]Report{r}); got != "litellm: 7 new (a, b, c, d, e and 2 more)" {
		t.Errorf("%q", got)
	}
}

func TestDecode(t *testing.T) {
	if info, err := DecodeInfo(nil); err != nil || len(info) != 0 {
		t.Error(info, err)
	}
	if entries, err := DecodeEntries(nil); err != nil || entries != nil {
		t.Error(entries, err)
	}
	if _, err := DecodeEntries([]byte(`{`)); err == nil {
		t.Error("bad entries accepted")
	}
	entries := []toll.Entry{{Model: "m"}}
	if idx := priceIndex(entries); len(idx) != 1 {
		t.Error(idx)
	}
}

func TestCatalog(t *testing.T) {
	var c Catalog
	if _, ok := c.Lookup("x"); ok || c.Len() != 0 {
		t.Error("empty catalog found a model")
	}
	c.Set(map[string]Info{"gpt-y": {Context: 1}})
	if i, ok := c.Lookup("GPT-Y"); !ok || i.Context != 1 {
		t.Error(i, ok)
	}
	if _, ok := c.Lookup("openai/gpt-y"); !ok {
		t.Error("provider prefix not stripped")
	}
	if _, ok := c.Lookup("openai/none"); ok || c.Len() != 1 {
		t.Error("unknown model found")
	}
	// The presets fill in what the synced metadata lacks.
	c.SetPresets(map[string]Info{"gpt-y": {Context: 9}, "zhipu/glm-x": {Context: 3}, "glm-x": {Context: 2}})
	if i, _ := c.Lookup("gpt-y"); i.Context != 1 {
		t.Error("a preset beat the synced metadata")
	}
	if i, ok := c.Lookup("zhipu/glm-x"); !ok || i.Context != 3 {
		t.Error("preset by vendor", i, ok)
	}
	if i, ok := c.Lookup("other/glm-x"); !ok || i.Context != 2 {
		t.Error("preset by bare name", i, ok)
	}
	if c.Len() != 2 {
		t.Errorf("len %d", c.Len())
	}
}
