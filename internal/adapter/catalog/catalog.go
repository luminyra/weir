// Package catalog keeps public model catalogs in sync: model metadata from
// models.dev and prices from LiteLLM's price list. A sync fetches each
// source, stores what it read in PostgreSQL and reports what changed; a
// source that fails keeps its last good copy.
package catalog

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/routes"
)

// The sources.
const (
	ModelsDev = "models.dev"
	LiteLLM   = "litellm"
)

// Info is what models.dev knows about a model.
type Info = routes.ModelInfo

// ParseModelsDev reads models.dev's api.json: providers by ID, each with
// its models by ID. A model several providers list under one ID takes the
// first provider's metadata, in ID order, and lists them all. It reasons when
// any of them says so.
func ParseModelsDev(data []byte) (map[string]Info, error) {
	var doc map[string]struct {
		Models map[string]struct {
			Name       string `json:"name"`
			Reasoning  bool   `json:"reasoning"`
			ToolCall   bool   `json:"tool_call"`
			Modalities struct {
				Input  []string `json:"input"`
				Output []string `json:"output"`
			} `json:"modalities"`
			Limit struct {
				Context float64 `json:"context"`
				Output  float64 `json:"output"`
			} `json:"limit"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &doc, json.RejectUnknownMembers(false)); err != nil {
		return nil, fmt.Errorf("models.dev: %w", err)
	}
	out := map[string]Info{}
	for _, pid := range slices.Sorted(maps.Keys(doc)) {
		// In order, so that of IDs differing only in case the same one
		// wins every time.
		models := doc[pid].Models
		for _, id := range slices.Sorted(maps.Keys(models)) {
			m := models[id]
			key := strings.ToLower(id)
			if info, ok := out[key]; ok {
				if info.Providers[len(info.Providers)-1] != pid {
					info.Providers = append(info.Providers, pid)
				}
				info.Reasoning = info.Reasoning || m.Reasoning
				out[key] = info
				continue
			}
			out[key] = Info{
				Name: m.Name, Context: int(m.Limit.Context), Output: int(m.Limit.Output),
				Input: m.Modalities.Input, Outputs: m.Modalities.Output,
				Reasoning: m.Reasoning, ToolCall: m.ToolCall, Providers: []string{pid},
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("models.dev: no models")
	}
	return out, nil
}

// ParseLiteLLM reads LiteLLM's model_prices_and_context_window.json into
// toll entries.
func ParseLiteLLM(data []byte) ([]toll.Entry, error) {
	entries, _, err := toll.ImportLiteLLM(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("litellm: no prices")
	}
	if _, err := toll.NewCatalog(entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// Source is a stored copy of one source.
type Source = routes.CatalogSource

// Store keeps the sources.
type Store interface {
	// ClaimCatalogSync reports whether this instance should sync a source
	// now: when no instance checked it within interval, or force is set.
	// It marks the source checked.
	ClaimCatalogSync(ctx context.Context, source string, interval time.Duration, force bool) (bool, error)
	CatalogSource(ctx context.Context, source string) (Source, error)
	// SaveCatalogSource stores a successful sync.
	SaveCatalogSource(ctx context.Context, s Source) error
	// FailCatalogSync records a failed sync and keeps the data.
	FailCatalogSync(ctx context.Context, source, reason string) error
}

// Config configures a Syncer.
type Config struct {
	// ModelsDevURL and LiteLLMURL are where the sources are fetched; an
	// empty one is not synced.
	ModelsDevURL string
	LiteLLMURL   string
	// Interval is how often a source is synced across all instances.
	Interval time.Duration
	// MaxBytes caps a response body. Zero means 64 MiB.
	MaxBytes int64
	// Client fetches the sources; it should time out.
	Client *http.Client
}

// Syncer syncs the sources.
type Syncer struct {
	cfg   Config
	store Store
	mu    sync.Mutex // one sync at a time in this instance
}

// NewSyncer returns a syncer.
func NewSyncer(cfg Config, st Store) *Syncer {
	cfg.MaxBytes = cmp.Or(cfg.MaxBytes, 64<<20)
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: time.Minute}
	}
	return &Syncer{cfg: cfg, store: st}
}

// Report is the outcome of syncing one source.
type Report = routes.SyncReport

// Sync syncs each configured source that is due, or every one when force
// is set. err is set only when the store fails; a source that cannot be
// fetched or read reports it and keeps its last good copy.
func (s *Syncer) Sync(ctx context.Context, force bool) ([]Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Report
	for _, src := range []struct{ name, url string }{{ModelsDev, s.cfg.ModelsDevURL}, {LiteLLM, s.cfg.LiteLLMURL}} {
		if src.url == "" {
			continue
		}
		r, err := s.sync(ctx, src.name, src.url, force)
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Syncer) sync(ctx context.Context, name, url string, force bool) (Report, error) {
	r := Report{Source: name}
	ok, err := s.store.ClaimCatalogSync(ctx, name, s.cfg.Interval, force)
	if err != nil {
		return r, err
	}
	if !ok {
		r.Skipped = true
		return r, nil
	}
	data, err := s.fetch(ctx, url)
	var next map[string]string // model → price, or "" for models.dev
	var doc any
	if err == nil {
		next, doc, err = parse(name, data)
	}
	if err != nil {
		r.Error = err.Error()
		return r, s.store.FailCatalogSync(ctx, name, r.Error)
	}
	prev, err := s.store.CatalogSource(ctx, name)
	if err != nil {
		return r, err
	}
	if prev.SyncedAt.IsZero() {
		r.First = true
	} else if old, err := index(name, prev.Data); err == nil {
		r.Added, r.Removed, r.Repriced = diff(old, next)
	}
	raw, err := json.Marshal(doc, json.Deterministic(true))
	if err != nil {
		return r, err
	}
	r.Models = len(next)
	return r, s.store.SaveCatalogSource(ctx, Source{Name: name, URL: url, Data: raw, Models: r.Models})
}

func (s *Syncer) fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "weir-catalog")
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, s.cfg.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > s.cfg.MaxBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, s.cfg.MaxBytes)
	}
	return data, nil
}

// parse reads a fetched source into its stored form and an index of its
// models.
func parse(name string, data []byte) (map[string]string, any, error) {
	switch name {
	case ModelsDev:
		info, err := ParseModelsDev(data)
		if err != nil {
			return nil, nil, err
		}
		idx := make(map[string]string, len(info))
		for k := range info {
			idx[k] = ""
		}
		return idx, info, nil
	default:
		entries, err := ParseLiteLLM(data)
		if err != nil {
			return nil, nil, err
		}
		return priceIndex(entries), entries, nil
	}
}

// index reads a stored copy's index of models.
func index(name string, data jsontext.Value) (map[string]string, error) {
	if name == ModelsDev {
		info, err := DecodeInfo(data)
		idx := make(map[string]string, len(info))
		for k := range info {
			idx[k] = ""
		}
		return idx, err
	}
	entries, err := DecodeEntries(data)
	return priceIndex(entries), err
}

func priceIndex(entries []toll.Entry) map[string]string {
	idx := make(map[string]string, len(entries))
	for _, e := range entries {
		p, _ := json.Marshal(e.Price, json.Deterministic(true))
		idx[strings.ToLower(e.Model)] = string(p)
	}
	return idx
}

func diff(old, next map[string]string) (added, removed, repriced []string) {
	for k, v := range next {
		o, ok := old[k]
		switch {
		case !ok:
			added = append(added, k)
		case o != v:
			repriced = append(repriced, k)
		}
	}
	for k := range old {
		if _, ok := next[k]; !ok {
			removed = append(removed, k)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	slices.Sort(repriced)
	return added, removed, repriced
}

// DecodeInfo reads a stored models.dev copy.
func DecodeInfo(data jsontext.Value) (map[string]Info, error) {
	out := map[string]Info{}
	if len(data) == 0 {
		return out, nil
	}
	err := json.Unmarshal(data, &out)
	return out, err
}

// DecodeEntries reads a stored LiteLLM copy.
func DecodeEntries(data jsontext.Value) ([]toll.Entry, error) {
	var out []toll.Entry
	if len(data) == 0 {
		return nil, nil
	}
	err := json.Unmarshal(data, &out)
	return out, err
}

// Catalog holds the synced metadata in memory, over the built-in
// presets' metadata. It is safe for concurrent use.
type Catalog struct {
	mu      sync.RWMutex
	info    map[string]Info
	presets map[string]Info
}

// Set replaces the synced metadata.
func (c *Catalog) Set(info map[string]Info) {
	c.mu.Lock()
	c.info = info
	c.mu.Unlock()
}

// SetPresets replaces the built-in presets' metadata, which Lookup
// returns for the models the synced metadata lacks.
func (c *Catalog) SetPresets(info map[string]Info) {
	c.mu.Lock()
	c.presets = info
	c.mu.Unlock()
}

// Lookup returns a model's metadata, trying the name without a
// "provider/" prefix too.
func (c *Catalog) Lookup(model string) (Info, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	key := strings.ToLower(model)
	_, rest, cut := strings.Cut(key, "/")
	for _, m := range []map[string]Info{c.info, c.presets} {
		if i, ok := m[key]; ok {
			return i, true
		}
		if cut {
			if i, ok := m[rest]; ok {
				return i, true
			}
		}
	}
	return Info{}, false
}

// Len returns how many models the catalog knows: the synced ones and
// the presets' others.
func (c *Catalog) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := len(c.info)
	for k := range c.presets {
		if _, ok := c.info[k]; !ok && !strings.Contains(k, "/") {
			n++
		}
	}
	return n
}
