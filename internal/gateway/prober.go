package gateway

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/provider"
)

// ProberOptions configure active probing.
type ProberOptions struct {
	// Interval is how often the prober looks for work. Zero means 30s.
	Interval time.Duration
	// MinBackoff is how long after a provider or target went out it is
	// first probed, and the first wait after a failed probe. Zero means 1m.
	MinBackoff time.Duration
	// MaxBackoff caps the wait between probes, which doubles after each
	// failure. Zero means 30m.
	MaxBackoff time.Duration
	// Timeout bounds one probe. Zero means 30s.
	Timeout time.Duration
	// Recover turns on a provider that weir turned off, for every
	// instance, and reports whether it changed it; nil only forgets that
	// this instance turned it off.
	Recover func(ctx context.Context, p core.Provider) (bool, error)
	// Clear ends a target's cooldown for every instance; nil ends it in
	// this instance only.
	Clear func(ctx context.Context, target string) error
}

// Prober tests the providers weir turned off for a refused credential and
// the targets cooling down for a reason the upstream did not time, and
// brings back those that work again. Rate limit cooldowns end when the
// upstream said they would and are not probed. Providers an admin turned
// off or marked no_probe are left alone.
type Prober struct {
	g  *Gateway
	o  ProberOptions
	mu sync.Mutex
	// waits holds the backoff of each provider and target out of service.
	waits map[string]*wait
}

type wait struct {
	next time.Time
	d    time.Duration
}

// NewProber returns a prober for the gateway.
func (g *Gateway) NewProber(o ProberOptions) *Prober {
	o.Interval = cmp.Or(o.Interval, 30*time.Second)
	o.MinBackoff = cmp.Or(o.MinBackoff, time.Minute)
	o.MaxBackoff = max(cmp.Or(o.MaxBackoff, 30*time.Minute), o.MinBackoff)
	o.Timeout = cmp.Or(o.Timeout, 30*time.Second)
	return &Prober{g: g, o: o, waits: map[string]*wait{}}
}

// Run probes each interval until ctx ends.
func (p *Prober) Run(ctx context.Context) error {
	t := time.NewTicker(p.o.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			p.Round(ctx)
		}
	}
}

// Round probes what is due once.
func (p *Prober) Round(ctx context.Context) {
	st := p.g.State()
	now := p.g.o.now()
	live := map[string]bool{}
	names := make([]string, 0, len(st.upstreams))
	for name := range st.upstreams {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		up := st.upstreams[name]
		auto := up.Disabled && up.DisabledBy == core.DisabledAuto
		if up.NoProbe || !auto && (up.Disabled || !p.g.health.isOff(up.Name)) {
			continue
		}
		key := "provider|" + name
		live[key] = true
		if !p.due(key, now) {
			continue
		}
		err := p.probeProvider(ctx, st, up)
		p.g.o.Metrics.probe(ctx, up.Name, "provider", err == nil)
		if err != nil {
			p.failed(key, now)
			p.g.o.Logger.InfoContext(ctx, "provider probe failed", slog.String("provider", up.Name), slog.Any("error", err))
			continue
		}
		p.forget(key)
		p.g.health.enable(up.Name)
		p.g.o.Logger.InfoContext(ctx, "provider probe succeeded; turning it on", slog.String("provider", up.Name))
		if p.o.Recover != nil {
			if _, err := p.o.Recover(ctx, up.Provider); err != nil {
				p.g.o.Logger.ErrorContext(ctx, "cannot turn a provider on", slog.String("provider", up.Name), slog.Any("error", err))
			}
		}
	}
	cooling := p.g.health.cooling()
	ids := make([]string, 0, len(cooling))
	for id := range cooling {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		name, model, _ := strings.Cut(id, "|")
		up, ok := st.Upstream(name)
		if !ok || up.NoProbe || up.Disabled {
			continue
		}
		key := "target|" + id
		live[key] = true
		if !p.due(key, now) {
			continue
		}
		err := p.probeTarget(ctx, up, model)
		p.g.o.Metrics.probe(ctx, up.Name, "target", err == nil)
		if err != nil {
			p.failed(key, now)
			p.g.o.Logger.InfoContext(ctx, "target probe failed", slog.String("target", id), slog.Any("error", err))
			continue
		}
		p.forget(key)
		p.g.health.clear(id)
		p.g.o.Logger.InfoContext(ctx, "target probe succeeded; ending its cooldown", slog.String("target", id))
		if p.o.Clear != nil {
			if err := p.o.Clear(ctx, id); err != nil {
				p.g.o.Logger.WarnContext(ctx, "cannot share the end of a cooldown", slog.String("target", id), slog.Any("error", err))
			}
		}
	}
	p.mu.Lock()
	for k := range p.waits {
		if !live[k] {
			delete(p.waits, k)
		}
	}
	p.mu.Unlock()
}

// due reports whether key's probe is due, starting its backoff when it is
// new.
func (p *Prober) due(key string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	w, ok := p.waits[key]
	if !ok {
		p.waits[key] = &wait{next: now.Add(p.o.MinBackoff), d: p.o.MinBackoff}
		return false
	}
	return !now.Before(w.next)
}

func (p *Prober) failed(key string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if w, ok := p.waits[key]; ok {
		w.d = min(w.d*2, p.o.MaxBackoff)
		w.next = now.Add(w.d)
	}
}

func (p *Prober) forget(key string) {
	p.mu.Lock()
	delete(p.waits, key)
	p.mu.Unlock()
}

// probeProvider tests a provider's credential: with its models list,
// which costs nothing, where an endpoint has one, else with a minimal
// request for a model a route sends it.
func (p *Prober) probeProvider(ctx context.Context, st *State, up *Upstream) error {
	ctx, cancel := context.WithTimeout(ctx, p.o.Timeout)
	defer cancel()
	dialects := make([]string, 0, len(up.Endpoints))
	for d := range up.Endpoints {
		dialects = append(dialects, d)
	}
	slices.Sort(dialects)
	for _, d := range dialects {
		ep := up.Endpoints[d]
		if ep.URL(provider.OpModels, "", false) == "" {
			continue
		}
		status, err := p.g.listModels(ctx, up, ep)
		if err != nil || status/100 == 2 || status == http.StatusUnauthorized || status == http.StatusForbidden {
			return probeError(status, err)
		}
		// The list is missing or broken; a request settles it.
	}
	for _, rt := range st.Routes() {
		for _, t := range rt.Targets {
			if !strings.EqualFold(t.Provider, up.Name) {
				continue
			}
			return p.probeTarget(ctx, up, t.Model)
		}
	}
	return fmt.Errorf("no route sends the provider a model to probe with")
}

// probeTarget sends a minimal request for model.
func (p *Prober) probeTarget(ctx context.Context, up *Upstream, model string) error {
	ctx, cancel := context.WithTimeout(ctx, p.o.Timeout)
	defer cancel()
	ep, ok := provider.Choose(up.Endpoints, core.DialectOpenAI, model, false)
	if !ok {
		return fmt.Errorf("no endpoint serves model %s", model)
	}
	res := p.g.probeEndpoint(ctx, up.Client, &up.Provider, ep, model)
	if !res.OK {
		return probeError(res.Status, fmt.Errorf("%s", res.Error))
	}
	return nil
}

func probeError(status int, err error) error {
	switch {
	case err != nil:
		return err
	case status/100 != 2:
		return fmt.Errorf("status %d", status)
	}
	return nil
}

// listModels asks an endpoint for its models and returns the status.
func (g *Gateway) listModels(ctx context.Context, up *Upstream, ep provider.Endpoint) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.URL(provider.OpModels, "", false), nil)
	if err != nil {
		return 0, err
	}
	c := candidate{up: up, endpoint: ep}
	g.headers(req, &http.Request{Header: http.Header{}}, c, false)
	req.Header.Del("Content-Type")
	if err := g.authorize(ctx, req, up, ep, nil); err != nil {
		return 0, err
	}
	resp, err := up.Client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
	resp.Body.Close()
	return resp.StatusCode, nil
}
