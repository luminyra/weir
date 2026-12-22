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

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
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
	Recover func(ctx context.Context, p upstream.Provider) (bool, error)
	// RecoverCredential turns on a credential that weir turned off, for
	// every instance, and reports whether it changed it; nil only forgets
	// that this instance turned it off.
	RecoverCredential func(ctx context.Context, p upstream.Provider, c upstream.Credential) (bool, error)
	// Clear ends a target's cooldown for every instance; nil ends it in
	// this instance only.
	Clear func(ctx context.Context, target string) error
	// Lease takes or renews, for ttl, the lease that lets one instance
	// at a time probe, and reports whether this instance has it; nil
	// probes in every instance.
	Lease func(ctx context.Context, ttl time.Duration) (bool, error)
	// Release lets the lease go when the prober stops.
	Release func(ctx context.Context) error
}

// Prober tests the credentials and providers weir turned off when the
// upstream refused them, and the targets and credentials cooling down for
// a reason the upstream did not time, and brings back those that work
// again. Rate limit cooldowns end when the upstream said they would and
// are not probed. What an admin turned off, providers marked no_probe and
// providers whose pool proxy is down are left alone.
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

// Run probes each interval until ctx ends, while this instance holds
// the lease.
func (p *Prober) Run(ctx context.Context) error {
	t := time.NewTicker(p.o.Interval)
	defer t.Stop()
	held := false
	defer func() {
		if held && p.o.Release != nil {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := p.o.Release(ctx); err != nil {
				p.g.o.Logger.WarnContext(ctx, "cannot release the probe lease", slog.Any("error", err))
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			held = p.tick(ctx, held)
		}
	}
}

// tick claims the lease and, holding it, probes what is due, in a trace
// of its own.
func (p *Prober) tick(ctx context.Context, held bool) bool {
	ctx, span := p.g.tracer.Start(ctx, "probe", trace.WithNewRoot())
	defer span.End()
	held = p.lead(ctx, held)
	span.SetAttributes(attribute.Bool("weir.lease_held", held))
	if held {
		p.Round(ctx)
	}
	return held
}

// lead reports whether this instance holds the probe lease, taking or
// renewing it for three intervals. An instance that loses it forgets its
// backoffs, which the new holder keeps.
func (p *Prober) lead(ctx context.Context, held bool) bool {
	if p.o.Lease == nil {
		return true
	}
	ok, err := p.o.Lease(ctx, 3*p.o.Interval)
	if err != nil {
		p.g.o.Logger.WarnContext(ctx, "cannot claim the probe lease", slog.Any("error", err))
		ok = false
	}
	if ok != held {
		p.g.o.Logger.InfoContext(ctx, "probe lease changed", slog.Bool("held", ok))
	}
	if !ok {
		p.mu.Lock()
		clear(p.waits)
		p.mu.Unlock()
	}
	return ok
}

// Round probes what is due once.
func (p *Prober) Round(ctx context.Context) {
	st := p.g.State()
	now := p.g.o.now()
	live := map[string]bool{}
	ups := st.SortedUpstreams()
	for _, up := range ups {
		auto := up.Disabled && up.DisabledBy == upstream.DisabledAuto
		if up.NoProbe || up.ProxyDown || !auto && (up.Disabled || !p.g.health.IsOff(up.Name)) {
			continue
		}
		key := "provider|" + strings.ToLower(up.Name)
		live[key] = true
		if !p.due(key, now) {
			continue
		}
		cred, _ := chooseCredential(up.Pool, "")
		err := p.probeProvider(ctx, st, up, cred)
		p.g.o.Metrics.probe(ctx, up.Name, "provider", err == nil)
		if err != nil {
			p.failed(key, now)
			p.g.o.Logger.InfoContext(ctx, "provider probe failed", slog.String("provider", up.Name), slog.Any("error", err))
			continue
		}
		p.forget(key)
		p.g.health.Enable(up.Name)
		p.g.o.Logger.InfoContext(ctx, "provider probe succeeded; turning it on", slog.String("provider", up.Name))
		if p.o.Recover != nil {
			if _, err := p.o.Recover(ctx, up.Provider); err != nil {
				p.g.o.Logger.ErrorContext(ctx, "cannot turn a provider on", slog.String("provider", up.Name), slog.Any("error", err))
			}
		}
	}
	for _, up := range ups {
		if up.NoProbe || up.Disabled || up.ProxyDown {
			continue
		}
		for i := range up.Pool {
			cred := &up.Pool[i]
			auto := cred.Disabled && cred.DisabledBy == upstream.DisabledAuto
			if !auto && (cred.Disabled || !p.g.health.IsCredOff(cred.ID)) {
				continue
			}
			key := "credential|" + cred.ID.String()
			live[key] = true
			if !p.due(key, now) {
				continue
			}
			err := p.probeProvider(ctx, st, up, cred)
			p.g.o.Metrics.probe(ctx, up.Name, "credential", err == nil)
			if err != nil {
				p.failed(key, now)
				p.g.o.Logger.InfoContext(ctx, "credential probe failed", slog.String("provider", up.Name),
					slog.String("credential", cred.Label), slog.Any("error", err))
				continue
			}
			p.forget(key)
			p.g.health.EnableCred(cred.ID)
			p.g.o.Logger.InfoContext(ctx, "credential probe succeeded; turning it on", slog.String("provider", up.Name),
				slog.String("credential", cred.Label))
			if p.o.RecoverCredential != nil {
				if _, err := p.o.RecoverCredential(ctx, up.Provider, *cred); err != nil {
					p.g.o.Logger.ErrorContext(ctx, "cannot turn a credential on", slog.String("provider", up.Name),
						slog.String("credential", cred.Label), slog.Any("error", err))
				}
			}
		}
	}
	cooling := p.g.health.Cooling()
	ids := make([]string, 0, len(cooling))
	for id := range cooling {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		name, model, credID, one := inference.SplitID(id)
		up, ok := st.Upstream(name)
		if !ok || up.NoProbe || up.Disabled || up.ProxyDown {
			continue
		}
		ref := ""
		if one {
			ref = credID.String()
		}
		cred, err := chooseCredential(up.Pool, ref)
		if err != nil || cred != nil && cred.Disabled {
			continue
		}
		key := "target|" + id
		live[key] = true
		if !p.due(key, now) {
			continue
		}
		err = p.probeTarget(ctx, up, model, st.KindOf(up.Name, model), cred)
		p.g.o.Metrics.probe(ctx, up.Name, "target", err == nil)
		if err != nil {
			p.failed(key, now)
			p.g.o.Logger.InfoContext(ctx, "target probe failed", slog.String("target", name+"|"+model),
				slog.String("credential", labelOf(cred)), slog.Any("error", err))
			continue
		}
		p.forget(key)
		p.g.health.Clear(id)
		p.g.o.Logger.InfoContext(ctx, "target probe succeeded; ending its cooldown", slog.String("target", name+"|"+model),
			slog.String("credential", labelOf(cred)))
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

func labelOf(c *upstream.Credential) string {
	if c == nil {
		return ""
	}
	return c.Label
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

// probeProvider tests one of a provider's credentials, or the provider
// when it has none: with its models list, which costs nothing, where an
// endpoint has one, else with a minimal request for a model a route sends
// it.
func (p *Prober) probeProvider(ctx context.Context, st *inference.State, up *inference.Upstream, cred *upstream.Credential) error {
	ctx, cancel := context.WithTimeout(ctx, p.o.Timeout)
	defer cancel()
	dialects := make([]string, 0, len(up.Endpoints))
	for d := range up.Endpoints {
		dialects = append(dialects, d)
	}
	slices.Sort(dialects)
	for _, d := range dialects {
		ep := up.Endpoints[d]
		if p.g.o.Wire.URL(ep, upstream.OpModels, "", false) == "" {
			continue
		}
		status, err := p.g.listModels(ctx, up, ep, cred)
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
			return p.probeTarget(ctx, up, t.Model, rt.Kind, cred)
		}
	}
	return fmt.Errorf("no route sends the provider a model to probe with")
}

// probeTarget sends a minimal request of a route kind for model with a
// credential.
func (p *Prober) probeTarget(ctx context.Context, up *inference.Upstream, model, kind string, cred *upstream.Credential) error {
	ctx, cancel := context.WithTimeout(ctx, p.o.Timeout)
	defer cancel()
	var ep upstream.Endpoint
	ok := false
	switch kind {
	case routing.KindEmbedding, routing.KindTranscription, routing.KindSpeech, routing.KindImage:
		ep, ok = up.Endpoints[upstream.DialectOpenAI]
	case routing.KindRerank:
		ep, ok = up.Endpoints[rerankAPI.endpoint]
	default:
		ep, ok = upstream.Choose(up.Endpoints, upstream.DialectOpenAI, model, false)
		if !ok {
			// A provider that only decides is tested with a decision.
			ep, ok = up.Endpoints[upstream.EndpointDecisions]
		}
	}
	if !ok {
		return fmt.Errorf("no endpoint serves model %s", model)
	}
	res := p.g.probeEndpoint(ctx, up.Client, &up.Provider, cred, ep, model, kind)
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

// listModels asks an endpoint for its models with a credential and
// returns the status.
func (g *Gateway) listModels(ctx context.Context, up *inference.Upstream, ep upstream.Endpoint, cred *upstream.Credential) (int, error) {
	status, _, err := g.getModels(ctx, up, ep, cred, g.o.Wire.URL(ep, upstream.OpModels, "", false), 0)
	return status, err
}

// getModels sends a models list request to a URL with a credential and
// returns the status and up to limit bytes of the body.
func (g *Gateway) getModels(ctx context.Context, up *inference.Upstream, ep upstream.Endpoint, cred *upstream.Credential, u string, limit int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, err
	}
	c := inference.Candidate{Up: up, Endpoint: ep, Cred: cred}
	g.headers(req, &http.Request{Header: http.Header{}}, c, false)
	req.Header.Del("Content-Type")
	if err := g.authorize(ctx, req, c, nil); err != nil {
		return 0, nil, err
	}
	resp, err := up.Client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if cred != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		// A refused token is read from the store again next time.
		g.shared.forget(cred.ID)
	}
	var body []byte
	if limit > 0 {
		body, err = io.ReadAll(io.LimitReader(resp.Body, limit))
		if err != nil {
			return resp.StatusCode, nil, err
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
	return resp.StatusCode, body, nil
}
